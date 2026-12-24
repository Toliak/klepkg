package loader

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/optional"
)

const (
	VarTypeString = "string"
	VarTypeSecret = "secret"
	VarTypeBool   = "bool"
	VarTypePath   = "path"
	VarTypeEnum   = "enum"
)

var variableValidationRE = regexp.MustCompile(`^(string|secret|bool|path|enum)$`)

func validateArgSpec(path, name string, spec model.ArgSpec) (model.ArgSpec, error) {
	if !ValidName(name) {
		return spec, fmt.Errorf("%s: invalid ARG name %q", path, name)
	}
	if spec.Type == "" {
		spec.Type = VarTypeString
	}
	if !variableValidationRE.MatchString(spec.Type) {
		return spec, fmt.Errorf("%s: arg %q: unsupported type %q", path, name, spec.Type)
	}
	if spec.Type == VarTypeEnum && len(spec.Enum) == 0 {
		return spec, fmt.Errorf("%s: arg %q: type enum requires a non-empty enum list", path, name)
	}
	if spec.Type == VarTypeSecret && spec.Default != "" {
		return spec, fmt.Errorf("%s: arg %q: secret arguments may not declare a default value", path, name)
	}
	seenNames := map[string]bool{}
	for _, choice := range spec.Choices {
		if strings.TrimSpace(choice.Name) == "" {
			return spec, fmt.Errorf("%s: arg %q: choice name must not be empty", path, name)
		}
		if seenNames[choice.Name] {
			return spec, fmt.Errorf("%s: arg %q: duplicate choice name %q", path, name, choice.Name)
		}
		seenNames[choice.Name] = true
	}
	if !spec.AllowCustom.IsPresent() {
		spec.AllowCustom = optional.Some(true)
	}
	if !spec.AllowCustom.Value() && len(spec.Choices) == 0 {
		return spec, fmt.Errorf("%s: arg %q: allow_custom false requires choices", path, name)
	}
	if spec.Validate != "" {
		if _, err := regexp.Compile(spec.Validate); err != nil {
			return spec, fmt.Errorf("%s: arg %q: invalid validation regex: %w", path, name, err)
		}
	}
	return spec, nil
}

// PackageArgs carries the decoded ARG.yaml declarations for one selected
// package.
type PackageArgs struct {
	LocalName  string
	Canonical  string
	SourcePath string
	Args       map[string]model.ArgSpec
}

// LoadVariableDefinitions loads variable definitions from the ARG.yaml files of
// all packages in the composed bundle in deterministic order.
func (b *Bundle) LoadVariableDefinitions() ([]model.Variable, error) {
	if b.Composition == nil {
		return nil, fmt.Errorf("bundle composition is not loaded")
	}
	names := make([]string, 0, len(b.Composition.Packages))
	for name := range b.Composition.Packages {
		names = append(names, name)
	}
	sort.Strings(names)
	packages := make([]PackageArgs, 0, len(names))
	for _, local := range names {
		pkg := b.Composition.Packages[local]
		argFile, err := LoadArgFile(pkg.Dir)
		if err != nil {
			return nil, fmt.Errorf("selected package %q: %w", pkg.Repository+":"+pkg.Package, err)
		}
		args := map[string]model.ArgSpec{}
		if argFile != nil {
			args = argFile.Args
		}
		packages = append(packages, PackageArgs{
			LocalName:  local,
			Canonical:  pkg.Repository + ":" + pkg.Package,
			SourcePath: filepath.Join(pkg.Dir, "ARG.yaml"),
			Args:       args,
		})
	}
	return BuildVariables(packages)
}

// BuildVariables turns package-scoped ARG declarations into ordered variable
// definitions.
func BuildVariables(packages []PackageArgs) ([]model.Variable, error) {
	sorted := append([]PackageArgs(nil), packages...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].LocalName < sorted[j].LocalName })

	definitions := make([]model.Variable, 0)
	seen := map[string]bool{}
	for _, pkg := range sorted {
		names := make([]string, 0, len(pkg.Args))
		for name := range pkg.Args {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			spec := pkg.Args[name]
			def, err := validateArgSpec(pkg.SourcePath, name, spec)
			if err != nil {
				return nil, err
			}
			id := pkg.LocalName + "/" + name
			if !ValidName(pkg.LocalName) {
				return nil, fmt.Errorf("%s: invalid bundle-local package name %q", pkg.SourcePath, pkg.LocalName)
			}
			if seen[id] {
				return nil, fmt.Errorf("%s: duplicate variable %q", pkg.SourcePath, id)
			}
			seen[id] = true
			definitions = append(definitions, model.Variable{
				ID:          id,
				Package:     pkg.LocalName,
				Name:        name,
				Prompt:      def.Prompt,
				Type:        def.Type,
				Default:     def.Default,
				Required:    def.Required,
				Validate:    def.Validate,
				Enum:        append([]string(nil), def.Enum...),
				Choices:     append([]model.Choice(nil), def.Choices...),
				AllowCustom: def.AllowCustom.OrElse(true),
				SourcePath:  pkg.SourcePath,
			})
		}
	}
	return definitions, nil
}

// ResolvedConfiguration holds resolved package and bundle-local values.
type ResolvedConfiguration struct {
	Definitions []model.Variable
	ByID        map[string]model.Variable
	Values      map[string]string
	Secret      map[string]bool
}

// Expand resolves ${NAME} and ${package/ARG} references against resolved
// bundle values. Secret values are rejected.
func (rc *ResolvedConfiguration) Expand(value string) (string, error) {
	return expandTokens(value, func(name string) (string, error) {
		if !ValidVariableRef(name) {
			return "", fmt.Errorf("invalid variable reference %q", name)
		}
		resolved, ok := rc.Values[name]
		if !ok {
			return "", fmt.Errorf("undefined variable %q", name)
		}
		if rc.Secret[name] {
			return "", fmt.Errorf("secret variable %q cannot be expanded", name)
		}
		return resolved, nil
	})
}

// ExpandPackage resolves ${NAME} references against one package's ARG values.
// Only unqualified same-package references are allowed; secret values are
// rejected.
func (rc *ResolvedConfiguration) ExpandPackage(packageLocal, value string) (string, error) {
	return expandTokens(value, func(name string) (string, error) {
		if strings.Contains(name, "/") {
			return "", fmt.Errorf("package metadata may only reference arguments in the same package")
		}
		if !ValidName(name) {
			return "", fmt.Errorf("invalid variable reference %q", name)
		}
		id := packageLocal + "/" + name
		resolved, ok := rc.Values[id]
		if !ok {
			return "", fmt.Errorf("undefined variable %q", name)
		}
		if rc.Secret[id] {
			return "", fmt.Errorf("secret variable %q cannot be expanded", name)
		}
		return resolved, nil
	})
}

// ValidVariableRef reports whether a reference is a bundle-local name or a
// package-scoped package/ARG identifier.
func ValidVariableRef(name string) bool {
	if !strings.Contains(name, "/") {
		return ValidName(name)
	}
	parts := strings.Split(name, "/")
	if len(parts) != 2 {
		return false
	}
	return ValidName(parts[0]) && ValidName(parts[1])
}

func expandTokens(input string, resolve func(string) (string, error)) (string, error) {
	var b strings.Builder
	rest := input
	for {
		i := strings.Index(rest, "${")
		if i < 0 {
			b.WriteString(rest)
			break
		}
		j := strings.IndexByte(rest[i+2:], '}')
		if j < 0 {
			return "", fmt.Errorf("unterminated variable reference")
		}
		name := rest[i+2 : i+2+j]
		if name == "" {
			return "", fmt.Errorf("empty variable reference")
		}
		resolved, err := resolve(name)
		if err != nil {
			return "", err
		}
		b.WriteString(rest[:i])
		b.WriteString(resolved)
		rest = rest[i+2+j+1:]
	}
	return b.String(), nil
}

type rawSource struct {
	value      string
	scope      string // "package", "bundle", or "literal"
	secret     bool
	def        *model.Variable
	sourcePath string
}

// ResolveConfiguration resolves package defaults, bundle-local values, config
// overrides, references, choices, and validation.
func ResolveConfiguration(
	definitions []model.Variable,
	configValues map[string]string,
	secretValues map[string]string,
	configPath string,
	secretsDir string,
) (*ResolvedConfiguration, error) {
	keys := sortedKeys(configValues)
	entries := make([]ConfigEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, ConfigEntry{Key: key, Value: configValues[key], SourcePath: configPath})
	}
	return ResolveConfigurationEntries(definitions, entries, secretValues, configPath, secretsDir)
}

// ResolveConfigurationEntries resolves configuration entries carrying their
// originating file path.
func ResolveConfigurationEntries(
	definitions []model.Variable,
	entries []ConfigEntry,
	secretValues map[string]string,
	configPath string,
	secretsDir string,
) (*ResolvedConfiguration, error) {
	rc := &ResolvedConfiguration{
		Definitions: definitions,
		ByID:        make(map[string]model.Variable, len(definitions)),
		Values:      map[string]string{},
		Secret:      map[string]bool{},
	}
	for _, def := range definitions {
		if _, exists := rc.ByID[def.ID]; exists {
			return nil, fmt.Errorf("%s: duplicate variable %q", def.SourcePath, def.ID)
		}
		rc.ByID[def.ID] = def
	}

	sources := map[string]rawSource{}
	for _, entry := range entries {
		key := entry.Key
		value := entry.Value
		sourcePath := entry.SourcePath
		if sourcePath == "" {
			sourcePath = configPath
		}
		if strings.Contains(key, "/") {
			def, ok := rc.ByID[key]
			if !ok {
				return nil, fmt.Errorf("%s: unknown variable %q", sourcePath, key)
			}
			if def.Type == VarTypeSecret {
				return nil, fmt.Errorf("%s: variable %q is secret and must not be stored in bundle-config.yaml", sourcePath, key)
			}
			copyDef := def
			sources[key] = rawSource{value: value, scope: "bundle", def: &copyDef, sourcePath: sourcePath}
			continue
		}
		if !ValidName(key) {
			return nil, fmt.Errorf("%s: invalid value name %q", sourcePath, key)
		}
		sources[key] = rawSource{value: value, scope: "bundle", sourcePath: sourcePath}
	}

	secretKeys := sortedKeys(secretValues)
	for _, key := range secretKeys {
		value := secretValues[key]
		if !ValidVariableRef(key) || !strings.Contains(key, "/") {
			return nil, fmt.Errorf("%s: unknown secret variable %q", secretsDir, key)
		}
		secretPath := filepath.Join(secretsDir, filepath.FromSlash(key))
		def, ok := rc.ByID[key]
		if !ok {
			return nil, fmt.Errorf("%s: unknown secret variable %q", secretPath, key)
		}
		if def.Type != VarTypeSecret {
			return nil, fmt.Errorf("%s: variable %q is not secret-typed", secretPath, key)
		}
		copyDef := def
		sources[key] = rawSource{value: value, scope: "literal", secret: true, def: &copyDef, sourcePath: secretPath}
	}

	for _, def := range definitions {
		if _, ok := sources[def.ID]; ok {
			continue
		}
		copyDef := def
		if def.Type == VarTypeSecret {
			sources[def.ID] = rawSource{value: "", scope: "literal", secret: true, def: &copyDef, sourcePath: def.SourcePath}
		} else {
			sources[def.ID] = rawSource{value: def.Default, scope: "package", def: &copyDef, sourcePath: def.SourcePath}
		}
	}

	states := map[string]int{}
	stack := []string{}
	values := map[string]string{}
	tainted := map[string]bool{}

	var resolveKey func(string) (string, bool, error)
	resolveKey = func(key string) (string, bool, error) {
		switch states[key] {
		case 2:
			return values[key], tainted[key], nil
		case 1:
			start := 0
			for i, item := range stack {
				if item == key {
					start = i
					break
				}
			}
			chain := append(append([]string(nil), stack[start:]...), key)
			return "", false, fmt.Errorf("%s: variable reference cycle: %s", configPath, strings.Join(chain, " -> "))
		}
		src, ok := sources[key]
		if !ok {
			return "", false, fmt.Errorf("undefined variable %q", key)
		}
		states[key] = 1
		stack = append(stack, key)

		isSecret := src.def != nil && src.def.Type == VarTypeSecret
		value := src.value
		valueTainted := src.secret
		if src.scope != "literal" {
			expanded, err := expandTokens(src.value, func(name string) (string, error) {
				if !ValidVariableRef(name) {
					return "", fmt.Errorf("%s: invalid variable reference %q", src.sourcePath, name)
				}
				targetKey := name
				if src.scope == "package" {
					if strings.Contains(name, "/") {
						return "", fmt.Errorf("%s: variable %q: package defaults may only reference arguments in the same package", src.sourcePath, key)
					}
					targetKey = src.def.Package + "/" + name
				}
				if _, ok := sources[targetKey]; !ok {
					return "", fmt.Errorf("%s: undefined variable %q", src.sourcePath, name)
				}
				referenced, refTainted, err := resolveKey(targetKey)
				if err != nil {
					return "", err
				}
				if refTainted && !isSecret {
					return "", fmt.Errorf("%s: variable %q references secret variable %q", src.sourcePath, key, targetKey)
				}
				if refTainted {
					valueTainted = true
				}
				return referenced, nil
			})
			if err != nil {
				return "", false, err
			}
			value = expanded
		}
		if isSecret {
			valueTainted = true
		}
		if src.def != nil {
			normalized, err := normalizeAndValidate(*src.def, value, src.sourcePath)
			if err != nil {
				return "", false, err
			}
			value = normalized
		}
		values[key] = value
		tainted[key] = valueTainted
		states[key] = 2
		stack = stack[:len(stack)-1]
		return value, valueTainted, nil
	}

	allKeys := make([]string, 0, len(sources))
	for key := range sources {
		allKeys = append(allKeys, key)
	}
	sort.Strings(allKeys)
	for _, key := range allKeys {
		if _, _, err := resolveKey(key); err != nil {
			return nil, err
		}
	}

	rc.Values = values
	rc.Secret = tainted
	return rc, nil
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// NormalizeVariableValue applies choice-name resolution and value validation
// for one variable definition.
func NormalizeVariableValue(def model.Variable, value, label string) (string, error) {
	return normalizeAndValidate(def, value, label)
}

func normalizeAndValidate(def model.Variable, value, label string) (string, error) {
	if value == "" {
		if def.Required {
			return "", fmt.Errorf("%s: variable %q is required but has no value", label, def.ID)
		}
		return "", nil
	}

	if len(def.Choices) > 0 {
		matched := false
		normalized := value
		for _, choice := range def.Choices {
			if choice.Name == value {
				normalized = choice.Value
				matched = true
				break
			}
		}
		if !matched {
			for _, choice := range def.Choices {
				if choice.Value == value {
					matched = true
					break
				}
			}
		}
		if !matched && !def.AllowCustom {
			names := make([]string, 0, len(def.Choices))
			for _, choice := range def.Choices {
				names = append(names, choice.Name)
			}
			if def.Type == VarTypeSecret {
				return "", fmt.Errorf("%s: variable %q: value is not an allowed choice (%s)", label, def.ID, strings.Join(names, ", "))
			}
			return "", fmt.Errorf("%s: variable %q: value %q is not one of %s", label, def.ID, value, strings.Join(names, ", "))
		}
		value = normalized
	}

	switch def.Type {
	case VarTypeBool:
		if _, err := strconv.ParseBool(value); err != nil {
			return "", fmt.Errorf("%s: variable %q: invalid bool value %q", label, def.ID, value)
		}
	case VarTypeEnum:
		allowed := false
		for _, item := range def.Enum {
			if item == value {
				allowed = true
				break
			}
		}
		if !allowed {
			if def.Type == VarTypeSecret {
				return "", fmt.Errorf("%s: variable %q: value is not one of the allowed values", label, def.ID)
			}
			return "", fmt.Errorf("%s: variable %q: value %q is not one of %s", label, def.ID, value, strings.Join(def.Enum, ", "))
		}
	}

	if def.Validate != "" {
		re, err := regexp.Compile(def.Validate)
		if err != nil {
			return "", fmt.Errorf("%s: variable %q: invalid validation regex: %w", label, def.ID, err)
		}
		if !re.MatchString(value) {
			if def.Type == VarTypeSecret {
				return "", fmt.Errorf("%s: variable %q: value does not match the required validation", label, def.ID)
			}
			return "", fmt.Errorf("%s: variable %q: value does not match validation %q", label, def.ID, def.Validate)
		}
	}
	return value, nil
}

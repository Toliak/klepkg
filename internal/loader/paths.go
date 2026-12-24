package loader

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/model"
)

var validNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
var imageNameRE = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|[-]+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|[-]+)[a-z0-9]+)*)*$`)

func validImageName(s string) bool {
	return imageNameRE.MatchString(s)
}

// ValidName reports whether s is a safe repository, package, target, output, or
// variable identifier. It rejects path separators and leading dots so names can
// never escape their intended directories.
func ValidName(s string) bool {
	return validNameRE.MatchString(s)
}

func resolveWithin(root, rel string) (string, error) {
	if rel == "" {
		return "", fmt.Errorf("empty path")
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q must be relative to the bundle root", rel)
	}
	clean := filepath.Clean(rel)
	if clean == "." {
		return "", fmt.Errorf("path %q resolves to the bundle root", rel)
	}
	full := filepath.Join(root, clean)
	r, err := filepath.Rel(root, full)
	if err != nil {
		return "", fmt.Errorf("path %q: %w", rel, err)
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes the bundle root", rel)
	}
	return full, nil
}

type containerfileVariant struct {
	family           string
	artifactPlatform string
	buildPlatform    string
}

type containerfileOwner struct {
	index int
	file  string
}

func validateContainerfileSelectors(pkgDir string, info *model.PackageInfo) error {
	if len(info.Containerfiles) == 0 {
		return fmt.Errorf("package %q: at least one Containerfile selector is required", info.Name)
	}
	seen := map[containerfileVariant]containerfileOwner{}
	for i, selector := range info.Containerfiles {
		if !ValidName(selector.Family) {
			return fmt.Errorf("Containerfile selector %d: invalid family %q", i+1, selector.Family)
		}
		if len(selector.ArtifactPlatforms) == 0 || len(selector.BuildPlatforms) == 0 {
			return fmt.Errorf("Containerfile selector %d: artifact_platforms and build_platforms must not be empty", i+1)
		}
		if _, err := resolveContainerfilePath(pkgDir, info.Name, selector.File); err != nil {
			return fmt.Errorf("Containerfile selector %d: %w", i+1, err)
		}
		for _, artifact := range selector.ArtifactPlatforms {
			if _, err := model.ParsePlatform(artifact); err != nil {
				return fmt.Errorf("Containerfile selector %d: artifact_platforms: %w", i+1, err)
			}
		}
		for _, build := range selector.BuildPlatforms {
			if _, err := model.ParsePlatform(build); err != nil {
				return fmt.Errorf("Containerfile selector %d: build_platforms: %w", i+1, err)
			}
		}
		for _, artifact := range selector.ArtifactPlatforms {
			for _, build := range selector.BuildPlatforms {
				key := containerfileVariant{family: selector.Family, artifactPlatform: artifact, buildPlatform: build}
				if prev, exists := seen[key]; exists {
					return fmt.Errorf(
						"Containerfile selector %d (%q) collides with selector %d (%q) for family %q, artifact platform %q, build platform %q",
						i+1, selector.File, prev.index, prev.file, key.family, key.artifactPlatform, key.buildPlatform,
					)
				}
				seen[key] = containerfileOwner{index: i + 1, file: selector.File}
			}
		}
	}
	return nil
}

// MatchContainerfile returns the selector file for an exact family and platform tuple.
func MatchContainerfile(info *model.PackageInfo, family, artifactPlatform, buildPlatform string) (string, bool) {
	for _, selector := range info.Containerfiles {
		if selector.Family != family {
			continue
		}
		if !containsString(selector.ArtifactPlatforms, artifactPlatform) || !containsString(selector.BuildPlatforms, buildPlatform) {
			continue
		}
		return selector.File, true
	}
	return "", false
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// SelectContainerfile returns the explicit Containerfile for a package variant.
func SelectContainerfile(pkgDir string, info *model.PackageInfo, family, artifactPlatform, buildPlatform string) (string, error) {
	rel, ok := MatchContainerfile(info, family, artifactPlatform, buildPlatform)
	if !ok {
		return "", fmt.Errorf(
			"package %q: no Containerfile configured for family %q, artifact platform %q, build platform %q",
			info.Name, family, artifactPlatform, buildPlatform,
		)
	}
	return resolveContainerfilePath(pkgDir, info.Name, rel)
}

func resolveContainerfilePath(pkgDir, packageName, rel string) (string, error) {
	if rel == "" {
		return "", fmt.Errorf("package %q: Containerfile path must not be empty", packageName)
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("package %q: Containerfile %q must be relative", packageName, rel)
	}
	full := filepath.Join(pkgDir, filepath.Clean(rel))
	r, err := filepath.Rel(pkgDir, full)
	if err != nil {
		return "", fmt.Errorf("package %q: Containerfile %q: %w", packageName, rel, err)
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("package %q: Containerfile %q escapes the package directory", packageName, rel)
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", fmt.Errorf("package %q: Containerfile %q: %w", packageName, rel, err)
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("package %q: Containerfile %q is not a regular file", packageName, rel)
	}
	return full, nil
}

// Expand replaces ${NAME} references using values. Unknown or unterminated
// references are errors. Resolved values are never echoed in error messages.
func Expand(value string, values map[string]string) (string, error) {
	const maxDepth = 32
	for depth := 0; depth < maxDepth; depth++ {
		var b strings.Builder
		rest := value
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
			v, ok := values[name]
			if !ok {
				return "", fmt.Errorf("undefined variable %q", name)
			}
			b.WriteString(rest[:i])
			b.WriteString(v)
			rest = rest[i+2+j+1:]
		}
		value = b.String()
		if !strings.Contains(value, "${") {
			return value, nil
		}
	}
	return "", fmt.Errorf("variable references are nested too deeply")
}

func validateContainerPath(p string) error {
	if p == "" {
		return fmt.Errorf("empty path")
	}
	if !path.IsAbs(p) {
		return fmt.Errorf("path %q must be absolute", p)
	}
	if p == "/" {
		return fmt.Errorf("path %q is the container root", p)
	}
	if path.Clean(p) != p {
		return fmt.Errorf("path %q is not clean", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return fmt.Errorf("path %q must not contain ..", p)
		}
	}
	return nil
}

func validateFilename(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("invalid filename %q", name)
	}
	if strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("filename %q must be a plain basename", name)
	}
	return nil
}

var reservedOutputVariables = map[string]bool{
	"KLEPKG_BUILD_PLATFORM":    true,
	"KLEPKG_BUILD_OS":          true,
	"KLEPKG_BUILD_ARCH":        true,
	"KLEPKG_BUILD_VARIANT":     true,
	"KLEPKG_ARTIFACT_PLATFORM": true,
	"KLEPKG_ARTIFACT_OS":       true,
	"KLEPKG_ARTIFACT_ARCH":     true,
	"KLEPKG_ARTIFACT_VARIANT":  true,
}

var reservedExportVariables = map[string]bool{
	"KLEPKG_BUILD_PLATFORM":    true,
	"KLEPKG_BUILD_OS":          true,
	"KLEPKG_BUILD_ARCH":        true,
	"KLEPKG_BUILD_VARIANT":     true,
	"KLEPKG_ARTIFACT_PLATFORM": true,
	"KLEPKG_ARTIFACT_OS":       true,
	"KLEPKG_ARTIFACT_ARCH":     true,
	"KLEPKG_ARTIFACT_VARIANT":  true,
	"KLEPKG_PACKAGE_VERSION":   true,
}

func substituteOutputTemplate(value string) (string, error) {
	return expandTokens(value, func(name string) (string, error) {
		if !reservedOutputVariables[name] {
			return "", fmt.Errorf("unsupported variable reference %q; only reserved KLEPKG_BUILD_* and KLEPKG_ARTIFACT_* variables are allowed", name)
		}
		return "x", nil
	})
}

func validateOutputPathTemplate(p string) error {
	substituted, err := substituteOutputTemplate(p)
	if err != nil {
		return err
	}
	return validateContainerPath(substituted)
}

func validateFilenameTemplate(name string) error {
	substituted, err := substituteOutputTemplate(name)
	if err != nil {
		return err
	}
	return validateFilename(substituted)
}

func validateExportFilenameTemplate(name string) error {
	substituted, err := expandTokens(name, func(name string) (string, error) {
		if !reservedExportVariables[name] {
			return "", fmt.Errorf("unsupported variable reference %q; only KLEPKG_PACKAGE_VERSION and reserved KLEPKG_BUILD_* and KLEPKG_ARTIFACT_* variables are allowed", name)
		}
		return "x", nil
	})
	if err != nil {
		return err
	}
	return validateFilename(substituted)
}

// ExpandOutputs resolves reserved platform placeholders in a package's declared
// outputs for one build node and validates the resulting paths and filenames.
// Export filenames may additionally reference KLEPKG_PACKAGE_VERSION.
func ExpandOutputs(outputs map[string]model.Output, values map[string]string) (map[string]model.Output, error) {
	names := make([]string, 0, len(outputs))
	for name := range outputs {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make(map[string]model.Output, len(outputs))
	resolve := func(value string) (string, error) {
		return expandTokens(value, func(name string) (string, error) {
			if !reservedOutputVariables[name] {
				return "", fmt.Errorf("unsupported variable reference %q", name)
			}
			v, ok := values[name]
			if !ok {
				return "", fmt.Errorf("missing value for %q", name)
			}
			return v, nil
		})
	}
	resolveExport := func(value string) (string, error) {
		return expandTokens(value, func(name string) (string, error) {
			if !reservedExportVariables[name] {
				return "", fmt.Errorf("unsupported variable reference %q", name)
			}
			v, ok := values[name]
			if !ok {
				return "", fmt.Errorf("missing value for %q", name)
			}
			return v, nil
		})
	}
	for _, name := range names {
		out := outputs[name]
		if out.Mode == model.OutputModeImage {
			if out.ExportFilename != "" {
				exportName, err := resolveExport(out.ExportFilename)
				if err != nil {
					return nil, fmt.Errorf("output %q: export_filename: %w", name, err)
				}
				if err := validateFilename(exportName); err != nil {
					return nil, fmt.Errorf("output %q: export_filename: %w", name, err)
				}
				out.ExportFilename = exportName
			}
			result[name] = out
			continue
		}
		if out.Mode == "" {
			out.Mode = model.OutputModeRaw
		}
		if out.Mode != model.OutputModeRaw {
			return nil, fmt.Errorf("output %q: unsupported mode %q", name, out.Mode)
		}
		if out.Path == "" {
			return nil, fmt.Errorf("output %q: missing path", name)
		}
		expandedPath, err := resolve(out.Path)
		if err != nil {
			return nil, fmt.Errorf("output %q: path: %w", name, err)
		}
		if err := validateContainerPath(expandedPath); err != nil {
			return nil, fmt.Errorf("output %q: %w", name, err)
		}
		filename := out.Filename
		if filename == "" {
			filename = path.Base(expandedPath)
		} else {
			filename, err = resolve(filename)
			if err != nil {
				return nil, fmt.Errorf("output %q: filename: %w", name, err)
			}
		}
		if err := validateFilename(filename); err != nil {
			return nil, fmt.Errorf("output %q: %w", name, err)
		}
		if out.ExportFilename != "" {
			exportName, err := resolveExport(out.ExportFilename)
			if err != nil {
				return nil, fmt.Errorf("output %q: export_filename: %w", name, err)
			}
			if err := validateFilename(exportName); err != nil {
				return nil, fmt.Errorf("output %q: export_filename: %w", name, err)
			}
			out.ExportFilename = exportName
		}
		out.Path = expandedPath
		out.Filename = filename
		out.Implicit = false
		result[name] = out
	}
	return result, nil
}

func validateOutputs(infoPath string, outputs map[string]model.Output, outputType, packageName string) (map[string]model.Output, error) {
	if len(outputs) == 0 {
		if outputType == model.OutputTypeImage {
			if !validImageName(packageName) {
				return nil, fmt.Errorf("%s: invalid default image name %q", infoPath, packageName)
			}
			return map[string]model.Output{
				packageName: {Mode: model.OutputModeImage, Name: packageName, Implicit: true},
			}, nil
		}
		return nil, fmt.Errorf("%s: rootfs packages require at least one output", infoPath)
	}
	if outputType == model.OutputTypeImage && len(outputs) != 1 {
		return nil, fmt.Errorf("%s: image output type requires exactly one output", infoPath)
	}
	result := make(map[string]model.Output, len(outputs))
	for name, out := range outputs {
		if !ValidName(name) {
			return nil, fmt.Errorf("%s: invalid output name %q", infoPath, name)
		}
		mode := out.Mode
		if outputType == model.OutputTypeImage {
			if mode != model.OutputModeImage {
				return nil, fmt.Errorf("%s: output %q: image output type requires mode %q", infoPath, name, model.OutputModeImage)
			}
			if out.Path != "" || out.Filename != "" {
				return nil, fmt.Errorf("%s: output %q: image outputs must not set path or filename", infoPath, name)
			}
			if out.Name == "" {
				return nil, fmt.Errorf("%s: output %q: image outputs require a name", infoPath, name)
			}
			if !validImageName(out.Name) {
				return nil, fmt.Errorf("%s: output %q: invalid image name %q", infoPath, name, out.Name)
			}
			if out.ExportFilename != "" {
				if err := validateExportFilenameTemplate(out.ExportFilename); err != nil {
					return nil, fmt.Errorf("%s: output %q: export_filename: %w", infoPath, name, err)
				}
			}
			out.Mode = mode
			out.Implicit = false
			result[name] = out
			continue
		}
		if out.Name != "" {
			return nil, fmt.Errorf("%s: output %q: name is only valid on image outputs", infoPath, name)
		}
		if mode == "" {
			mode = model.OutputModeRaw
		}
		if mode != model.OutputModeRaw {
			return nil, fmt.Errorf("%s: output %q: unsupported mode %q; rootfs outputs are files created by the Containerfile", infoPath, name, out.Mode)
		}
		if out.Path == "" {
			return nil, fmt.Errorf("%s: output %q: missing path", infoPath, name)
		}
		if err := validateOutputPathTemplate(out.Path); err != nil {
			return nil, fmt.Errorf("%s: output %q: %w", infoPath, name, err)
		}
		if out.Filename != "" {
			if err := validateFilenameTemplate(out.Filename); err != nil {
				return nil, fmt.Errorf("%s: output %q: %w", infoPath, name, err)
			}
		}
		if out.ExportFilename != "" {
			if err := validateExportFilenameTemplate(out.ExportFilename); err != nil {
				return nil, fmt.Errorf("%s: output %q: export_filename: %w", infoPath, name, err)
			}
		}
		out.Mode = mode
		out.Implicit = false
		result[name] = out
	}
	return result, nil
}

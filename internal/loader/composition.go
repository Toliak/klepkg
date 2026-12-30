package loader

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/optional"
	"github.com/toliak/klepkg/internal/repository"
	"github.com/toliak/klepkg/internal/schema"
)

// ConfigEntry is a raw non-secret configuration value with its source file.
type ConfigEntry struct {
	Key        string
	Value      string
	SourcePath string
}

// ComposedPackage is one package selected directly or imported from a child
// bundle, identified by its bundle-local name.
type ComposedPackage struct {
	LocalName           string
	Repository          string
	Package             string
	Dir                 string
	Scoped              bool
	Exported            bool
	AllowedEnvironments []string
	RenameDependencies  map[string]string
}

// ComposedEnvironment is one build environment selected directly or imported
// from a child bundle.
type ComposedEnvironment struct {
	Name          string
	BuildPlatform string
	Family        string
	BaseImage     string
	Base          optional.Optional[model.BaseRef]
	SourcePath    string
}

// Composition is the flattened view of a bundle and its explicitly imported
// child bundles.
type Composition struct {
	Packages          map[string]ComposedPackage
	Environments      map[string]ComposedEnvironment
	ConfigEntries     []ConfigEntry
	InheritedDefaults map[string]string
	SourceFiles       []string
}

type loadedScope struct {
	root          string
	aliases       []string
	configPath    string
	config        model.Bundle
	ownConfig     map[string]string
	ownConfigPath string

	packages      map[string]ComposedPackage
	environments  map[string]ComposedEnvironment
	configEntries map[string]ConfigEntry
}

type scopeLoadState struct {
	topRoot string
	stack   map[string]bool
	files   map[string]bool
}

// LoadComposition loads a bundle root and its composed children using the
// already-loaded lock and root configuration.
func LoadComposition(b *Bundle) (*Composition, error) {
	root := filepath.Clean(b.Root)
	state := &scopeLoadState{topRoot: root, stack: map[string]bool{}, files: map[string]bool{}}
	identity, err := localScopeIdentity(root)
	if err != nil {
		return nil, err
	}
	scope, err := loadScope(root, nil, b.Lock.Repositories, b.Lock.Bundles, identity, state)
	if err != nil {
		return nil, err
	}

	entries := make([]ConfigEntry, 0, len(scope.configEntries))
	keys := make([]string, 0, len(scope.configEntries))
	for key := range scope.configEntries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		entries = append(entries, scope.configEntries[key])
	}

	rootConfigPath := filepath.Join(root, BundleConfigFileName)
	inherited := map[string]string{}
	for _, entry := range entries {
		if filepath.Clean(entry.SourcePath) != filepath.Clean(rootConfigPath) {
			inherited[entry.Key] = entry.Value
		}
	}

	files := make([]string, 0, len(state.files))
	for file := range state.files {
		files = append(files, file)
	}
	sort.Strings(files)
	return &Composition{
		Packages:          scope.packages,
		Environments:      scope.environments,
		ConfigEntries:     entries,
		InheritedDefaults: inherited,
		SourceFiles:       files,
	}, nil
}

func loadScope(root string, aliases []string, lockRepos map[string]model.LockedRepository, lockBundles map[string]model.LockedBundle, identity string, state *scopeLoadState) (*loadedScope, error) {
	if state.stack[identity] {
		return nil, fmt.Errorf("%s: bundle composition cycle detected at bundle %q", filepath.Join(root, BundleFileName), strings.Join(aliases, "/"))
	}
	state.stack[identity] = true
	defer delete(state.stack, identity)

	root = filepath.Clean(root)
	bundlePath := filepath.Join(root, BundleFileName)
	state.files[bundlePath] = true
	var config model.Bundle
	if err := schema.DecodeBundleFile(bundlePath, &config); err != nil {
		return nil, err
	}
	if err := validateRepositoryRefs(config.Repositories, bundlePath); err != nil {
		return nil, err
	}
	if err := validateBundleRefs(config.Bundles, bundlePath); err != nil {
		return nil, err
	}
	if err := validatePackageSelections(config.Repositories, config.Bundles, bundlePath); err != nil {
		return nil, err
	}

	ownConfigPath := filepath.Join(root, BundleConfigFileName)
	ownConfig, err := LoadValuesFile(ownConfigPath)
	if err != nil {
		return nil, err
	}
	if info, statErr := os.Stat(ownConfigPath); statErr == nil && !info.IsDir() {
		state.files[ownConfigPath] = true
	}

	scope := &loadedScope{
		root:          root,
		aliases:       append([]string(nil), aliases...),
		configPath:    bundlePath,
		config:        config,
		ownConfig:     ownConfig,
		ownConfigPath: ownConfigPath,
		packages:      map[string]ComposedPackage{},
		environments:  map[string]ComposedEnvironment{},
		configEntries: map[string]ConfigEntry{},
	}

	if err := scope.loadOwnPackages(lockRepos, state); err != nil {
		return nil, err
	}
	if err := scope.loadOwnEnvironments(); err != nil {
		return nil, err
	}
	if err := scope.loadChildBundles(lockBundles, state); err != nil {
		return nil, err
	}
	// Own configuration overrides inherited child defaults.
	for key, value := range ownConfig {
		scope.configEntries[key] = ConfigEntry{Key: key, Value: value, SourcePath: ownConfigPath}
	}
	return scope, nil
}

func (s *loadedScope) loadOwnPackages(lockRepos map[string]model.LockedRepository, state *scopeLoadState) error {
	repoNames := make([]string, 0, len(s.config.Repositories))
	for name := range s.config.Repositories {
		repoNames = append(repoNames, name)
	}
	sort.Strings(repoNames)
	for _, repoName := range repoNames {
		repo := s.config.Repositories[repoName]
		repoDir, err := s.repositoryDir(repoName, repo, lockRepos, state)
		if err != nil {
			return err
		}
		for _, selection := range repo.Packages {
			local := selection.LocalName
			if local == "" {
				local = selection.Name
			}
			if _, exists := s.packages[local]; exists {
				return fmt.Errorf("%s: local package name %q collides in bundle %q", s.configPath, local, strings.Join(s.aliases, "/"))
			}
			packagePath := selection.Path
			if packagePath == "" {
				packagePath = selection.Name
			}
			pkgDir, err := repository.ResolvePackageDir(repoDir, packagePath)
			if err != nil {
				return fmt.Errorf("%s: repository %q package %q: %w", s.configPath, repoName, selection.Name, err)
			}
			renames := map[string]string{}
			for key, value := range repo.RenameDependencies {
				renames[key] = value
			}
			for key, value := range selection.RenameDependencies {
				renames[key] = value
			}
			var allowed []string
			if selection.Environments != nil {
				allowed = append([]string(nil), selection.Environments...)
			} else if repo.Environments != nil {
				allowed = append([]string(nil), repo.Environments...)
			}
			s.packages[local] = ComposedPackage{
				LocalName:           local,
				Repository:          repoName,
				Package:             selection.Name,
				Dir:                 pkgDir,
				Scoped:              false,
				Exported:            selection.Exported.OrElse(true),
				AllowedEnvironments: allowed,
				RenameDependencies:  renames,
			}
		}
	}
	return nil
}

func (s *loadedScope) repositoryDir(repoName string, repo model.Repository, lockRepos map[string]model.LockedRepository, state *scopeLoadState) (string, error) {
	switch repo.Type {
	case repository.TypeLocal:
		dir, err := repository.ResolveLocalPath(s.root, repo.Path)
		if err != nil {
			return "", fmt.Errorf("%s: repository %q: %w", s.configPath, repoName, err)
		}
		return dir, nil
	case repository.TypeGit:
		var dir string
		var err error
		if len(s.aliases) == 0 {
			dir, err = repository.PackageDir(state.topRoot, repoName)
		} else {
			dir, err = repository.NestedRepoDir(state.topRoot, s.aliases, repoName)
		}
		if err != nil {
			return "", fmt.Errorf("%s: repository %q: %w", s.configPath, repoName, err)
		}
		lock, ok := lockRepos[repoName]
		if !ok {
			return "", fmt.Errorf("%s: git repository %q has no lock entry", filepath.Join(s.root, LockFileName), repoName)
		}
		if strings.TrimSpace(lock.Commit) == "" {
			return "", fmt.Errorf("%s: git repository %q has an empty locked commit", filepath.Join(s.root, LockFileName), repoName)
		}
		info, err := os.Stat(dir)
		if err != nil {
			return "", fmt.Errorf("%s: repository %q directory %s is not available: %w", s.configPath, repoName, dir, err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s: repository %q path %s is not a directory", s.configPath, repoName, dir)
		}
		return dir, nil
	default:
		return "", fmt.Errorf("%s: repository %q has invalid type %q", s.configPath, repoName, repo.Type)
	}
}

func (s *loadedScope) loadOwnEnvironments() error {
	names := make([]string, 0, len(s.config.BuildEnvironments))
	for name := range s.config.BuildEnvironments {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !ValidName(name) {
			return fmt.Errorf("%s: invalid build environment name %q", s.configPath, name)
		}
		env := s.config.BuildEnvironments[name]
		s.environments[name] = ComposedEnvironment{
			Name:          name,
			BuildPlatform: strings.TrimSpace(env.BuildPlatform),
			Family:        strings.TrimSpace(env.Family),
			BaseImage:     env.BaseImage,
			Base:          env.Base,
			SourcePath:    s.configPath,
		}
	}
	return nil
}

func (s *loadedScope) loadChildBundles(lockBundles map[string]model.LockedBundle, state *scopeLoadState) error {
	names := make([]string, 0, len(s.config.Bundles))
	for name := range s.config.Bundles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ref := s.config.Bundles[name]
		childAliases := append(append([]string(nil), s.aliases...), name)
		var childRoot string
		var childIdentity string
		var childLock model.LockedBundle
		if entry, ok := lockBundles[name]; ok {
			childLock = entry
		}
		switch ref.Type {
		case repository.TypeLocal:
			dir, err := repository.ResolveLocal(s.root, ref.Path)
			if err != nil {
				return fmt.Errorf("%s: bundle %q: %w", s.configPath, name, err)
			}
			childRoot = dir
			childIdentity, err = localScopeIdentity(childRoot)
			if err != nil {
				return err
			}
		case repository.TypeGit:
			if childLock.Commit == "" {
				return fmt.Errorf("%s: git bundle %q has no lock entry or has an empty locked commit", filepath.Join(s.root, LockFileName), name)
			}
			dir, err := repository.NestedBundleRoot(state.topRoot, childAliases)
			if err != nil {
				return fmt.Errorf("%s: bundle %q: %w", s.configPath, name, err)
			}
			info, err := os.Stat(dir)
			if err != nil {
				return fmt.Errorf("%s: bundle %q directory %s is not available: %w", s.configPath, name, dir, err)
			}
			if !info.IsDir() {
				return fmt.Errorf("%s: bundle %q path %s is not a directory", s.configPath, name, dir)
			}
			childRoot = dir
			source := childLock.Source
			if source == "" {
				source = ref.URL
			}
			childIdentity = "git:" + source + "@" + strings.ToLower(childLock.Commit)
		default:
			return fmt.Errorf("%s: bundle %q has invalid type %q", s.configPath, name, ref.Type)
		}

		child, err := loadScope(childRoot, childAliases, childLock.Repositories, childLock.Bundles, childIdentity, state)
		if err != nil {
			return err
		}
		if err := s.importChild(name, ref, child); err != nil {
			return fmt.Errorf("%s: bundle %q: %w", s.configPath, name, err)
		}
	}
	return nil
}

func (s *loadedScope) importChild(alias string, ref model.BundleRef, child *loadedScope) error {
	pkgMap := map[string]string{}
	for _, imp := range ref.Packages {
		childPkg, ok := child.packages[imp.Name]
		if !ok {
			return fmt.Errorf("imported package %q is not exported by the child bundle", imp.Name)
		}
		local := imp.LocalName
		if local == "" {
			local = imp.Name
		}
		if !ValidName(local) {
			return fmt.Errorf("invalid imported local package name %q", local)
		}
		if _, exists := s.packages[local]; exists {
			return fmt.Errorf("local package name %q is already selected", local)
		}
		if prev, exists := pkgMap[imp.Name]; exists {
			return fmt.Errorf("duplicate import of package %q as %q and %q", imp.Name, prev, local)
		}
		pkgMap[imp.Name] = local
		_ = childPkg
	}
	envMap := map[string]string{}
	for _, imp := range ref.Environments {
		if _, ok := child.environments[imp.Name]; !ok {
			return fmt.Errorf("imported environment %q is not exported by the child bundle", imp.Name)
		}
		local := imp.LocalName
		if local == "" {
			local = imp.Name
		}
		if !ValidName(local) {
			return fmt.Errorf("invalid imported local environment name %q", local)
		}
		if _, exists := s.environments[local]; exists {
			return fmt.Errorf("local build environment name %q already exists", local)
		}
		if prev, exists := envMap[imp.Name]; exists {
			return fmt.Errorf("duplicate import of environment %q as %q and %q", imp.Name, prev, local)
		}
		envMap[imp.Name] = local
	}

	rw := &importRewriter{child: child, alias: alias, pkgMap: pkgMap, dst: s.configEntries, visiting: map[string]bool{}, done: map[string]bool{}}

	// Import packages. Dependency name identity mappings are seeded before
	// explicit child rename rules override them.
	for _, imp := range ref.Packages {
		childPkg := child.packages[imp.Name]
		local := pkgMap[imp.Name]
		exported := childPkg.Exported
		if imp.Exported.IsPresent() {
			exported = imp.Exported.Value()
		}
		renames := map[string]string{}
		for childVisible, parentLocal := range pkgMap {
			renames[childVisible] = parentLocal
		}
		for key, target := range childPkg.RenameDependencies {
			if target == "" {
				renames[key] = ""
				continue
			}
			if mapped, ok := pkgMap[target]; ok {
				renames[key] = mapped
			} else {
				renames[key] = ""
			}
		}
		var allowed []string
		if childPkg.AllowedEnvironments != nil {
			seen := map[string]bool{}
			for _, childEnv := range childPkg.AllowedEnvironments {
				if mapped, ok := envMap[childEnv]; ok && !seen[mapped] {
					seen[mapped] = true
					allowed = append(allowed, mapped)
				}
			}
			if len(allowed) == 0 {
				return fmt.Errorf("imported package %q has no imported allowed build environment", imp.Name)
			}
			sort.Strings(allowed)
		}
		for _, existing := range s.packages {
			if filepath.Clean(existing.Dir) == filepath.Clean(childPkg.Dir) && existing.Package == childPkg.Package {
				return fmt.Errorf("package %q is already selected as %q", imp.Name, existing.LocalName)
			}
		}
		s.packages[local] = ComposedPackage{
			LocalName:           local,
			Repository:          alias + "." + childPkg.Repository,
			Package:             childPkg.Package,
			Dir:                 childPkg.Dir,
			Scoped:              true,
			Exported:            exported,
			AllowedEnvironments: allowed,
			RenameDependencies:  renames,
		}

		prefix := imp.Name + "/"
		keys := make([]string, 0)
		for key := range child.configEntries {
			if strings.HasPrefix(key, prefix) {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			entry := child.configEntries[key]
			arg := strings.TrimPrefix(key, prefix)
			parentKey := local + "/" + arg
			value, err := rw.rewrite(entry.Value)
			if err != nil {
				return fmt.Errorf("package %q configuration %q: %w", imp.Name, key, err)
			}
			rw.dst[parentKey] = ConfigEntry{Key: parentKey, Value: value, SourcePath: entry.SourcePath}
			rw.done[parentKey] = true
		}
	}

	// Import environments after package names are known.
	for _, imp := range ref.Environments {
		childEnv := child.environments[imp.Name]
		local := envMap[imp.Name]
		baseImage := childEnv.BaseImage
		if strings.Contains(baseImage, "${") {
			rewritten, err := rw.rewrite(baseImage)
			if err != nil {
				return fmt.Errorf("environment %q base_image: %w", imp.Name, err)
			}
			baseImage = rewritten
		}
		base := optional.None[model.BaseRef]()
		if childEnv.Base.IsPresent() {
			b := childEnv.Base.Value()
			packageLocal, ok := pkgMap[b.Package]
			if !ok {
				return fmt.Errorf("environment %q base package %q is not imported", imp.Name, b.Package)
			}
			envLocal, ok := envMap[b.SourceEnvironment]
			if !ok {
				return fmt.Errorf("environment %q base source_environment %q is not imported", imp.Name, b.SourceEnvironment)
			}
			base = optional.Some(model.BaseRef{Package: packageLocal, SourceEnvironment: envLocal})
		}
		s.environments[local] = ComposedEnvironment{
			Name:          local,
			BuildPlatform: childEnv.BuildPlatform,
			Family:        childEnv.Family,
			BaseImage:     baseImage,
			Base:          base,
			SourcePath:    childEnv.SourcePath,
		}
	}
	return nil
}

type importRewriter struct {
	child    *loadedScope
	alias    string
	pkgMap   map[string]string
	dst      map[string]ConfigEntry
	visiting map[string]bool
	done     map[string]bool
}

func (rw *importRewriter) rewrite(value string) (string, error) {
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
		mapped, err := rw.mapRef(name)
		if err != nil {
			return "", err
		}
		if err := rw.inherit(name); err != nil {
			return "", err
		}
		b.WriteString(rest[:i])
		b.WriteString("${")
		b.WriteString(mapped)
		b.WriteString("}")
		rest = rest[i+2+j+1:]
	}
	return b.String(), nil
}

func (rw *importRewriter) mapRef(name string) (string, error) {
	if strings.Contains(name, "/") {
		if !ValidVariableRef(name) {
			return "", fmt.Errorf("invalid variable reference %q", name)
		}
		pkg, arg, _ := strings.Cut(name, "/")
		mapped, ok := rw.pkgMap[pkg]
		if !ok {
			return "", fmt.Errorf("variable reference %q uses package %q, which is not imported", name, pkg)
		}
		return mapped + "/" + arg, nil
	}
	if !ValidName(name) {
		return "", fmt.Errorf("invalid variable reference %q", name)
	}
	return rw.alias + "." + name, nil
}

func (rw *importRewriter) inherit(childKey string) error {
	if rw.visiting[childKey] {
		return nil
	}
	var parentKey string
	if strings.Contains(childKey, "/") {
		pkg, arg, _ := strings.Cut(childKey, "/")
		mapped, ok := rw.pkgMap[pkg]
		if !ok {
			return fmt.Errorf("value %q uses package %q, which is not imported", childKey, pkg)
		}
		parentKey = mapped + "/" + arg
	} else {
		parentKey = rw.alias + "." + childKey
	}
	if rw.done[parentKey] {
		return nil
	}
	entry, ok := rw.child.configEntries[childKey]
	if !ok {
		return nil
	}
	rw.visiting[childKey] = true
	defer delete(rw.visiting, childKey)
	value, err := rw.rewrite(entry.Value)
	if err != nil {
		return err
	}
	rw.dst[parentKey] = ConfigEntry{Key: parentKey, Value: value, SourcePath: entry.SourcePath}
	rw.done[parentKey] = true
	return nil
}

func localScopeIdentity(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve bundle root %s: %w", root, err)
	}
	return "local:" + real, nil
}

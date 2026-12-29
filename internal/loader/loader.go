package loader

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/layout"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/repository"
	"github.com/toliak/klepkg/internal/schema"
)

const (
	BundleFileName       = "bundle.yaml"
	BundleConfigFileName = "bundle-config.yaml"
	LockFileName         = "repositories.lock"
	BundleStateDir       = layout.StateDir
	SecretsDirName       = layout.SecretsDirName
	ExternalReposDir     = layout.StateDir + "/" + layout.ReposDirName
)

// Bundle is the fully decoded bundle-level configuration used by the resolver.
// It intentionally contains no package data; package loading lives in the
// resolve package so check, plan, and build share a single loader.
type Bundle struct {
	Root string

	Config model.Bundle
	Lock   model.LockFile

	// ConfigValues and SecretValues hold raw values from the root
	// bundle-config.yaml and the ignored root secrets directory. Secret values
	// are never included in diagnostics.
	ConfigValues map[string]string
	SecretValues map[string]string

	// Composition holds the flattened result of resolving nested bundles.
	Composition *Composition
}

// LoadDeclarative strictly decodes and validates the human-authored
// bundle.yaml. It does not read repositories.lock or .klepkg state, so it is
// usable before the lock exists (init).
func LoadDeclarative(root string) (*Bundle, error) {
	root = filepath.Clean(root)
	b := &Bundle{Root: root}

	bundlePath := filepath.Join(root, BundleFileName)
	if err := schema.DecodeBundleFile(bundlePath, &b.Config); err != nil {
		return nil, err
	}
	if err := validateBundlePaths(root, &b.Config, bundlePath); err != nil {
		return nil, err
	}

	if err := validateRepositoryRefs(b.Config.Repositories, bundlePath); err != nil {
		return nil, err
	}
	if err := validateBundleRefs(b.Config.Bundles, bundlePath); err != nil {
		return nil, err
	}
	if err := validatePackageSelections(b.Config.Repositories, b.Config.Bundles, bundlePath); err != nil {
		return nil, err
	}
	return b, nil
}

func validateRepositoryRefs(repos map[string]model.Repository, bundlePath string) error {
	repoNames := make([]string, 0, len(repos))
	for name := range repos {
		repoNames = append(repoNames, name)
	}
	sort.Strings(repoNames)
	for _, name := range repoNames {
		repo := repos[name]
		if repo.Type != repository.TypeGit {
			continue
		}
		if err := repository.ValidateURL(repo.URL); err != nil {
			return fmt.Errorf("%s: repository %q: %w", bundlePath, name, err)
		}
		if err := repository.ValidateRef(repository.NormalizeRef(repo.Ref)); err != nil {
			return fmt.Errorf("%s: repository %q: %w", bundlePath, name, err)
		}
	}
	return nil
}

func validatePackageSelections(repos map[string]model.Repository, bundles map[string]model.BundleRef, bundlePath string) error {
	localOwners := map[string]string{}
	repoNames := make([]string, 0, len(repos))
	for name := range repos {
		repoNames = append(repoNames, name)
	}
	sort.Strings(repoNames)
	for _, repoName := range repoNames {
		repo := repos[repoName]
		seen := map[string]bool{}
		for _, pkg := range repo.Packages {
			if seen[pkg.Name] {
				return fmt.Errorf("%s: repository %q: duplicate package %q", bundlePath, repoName, pkg.Name)
			}
			seen[pkg.Name] = true
			local := pkg.LocalName
			if local == "" {
				local = pkg.Name
			}
			source := repoName + ":" + pkg.Name
			if prev, ok := localOwners[local]; ok {
				return fmt.Errorf("%s: local package name %q collides between %q and %q", bundlePath, local, prev, source)
			}
			localOwners[local] = source
		}
	}
	bundleNames := make([]string, 0, len(bundles))
	for name := range bundles {
		bundleNames = append(bundleNames, name)
	}
	sort.Strings(bundleNames)
	for _, bundleName := range bundleNames {
		ref := bundles[bundleName]
		seenPackages := map[string]bool{}
		for _, imp := range ref.Packages {
			if seenPackages[imp.Name] {
				return fmt.Errorf("%s: bundle %q: duplicate package import %q", bundlePath, bundleName, imp.Name)
			}
			seenPackages[imp.Name] = true
			local := imp.LocalName
			if local == "" {
				local = imp.Name
			}
			source := bundleName + ":" + imp.Name
			if prev, ok := localOwners[local]; ok {
				return fmt.Errorf("%s: local package name %q collides between %q and %q", bundlePath, local, prev, source)
			}
			localOwners[local] = source
		}
	}
	for _, repoName := range repoNames {
		repo := repos[repoName]
		if err := validateRenameTargets(bundlePath, fmt.Sprintf("repository %q", repoName), repo.RenameDependencies, localOwners); err != nil {
			return err
		}
		for _, pkg := range repo.Packages {
			if err := validateRenameTargets(bundlePath, fmt.Sprintf("repository %q package %q", repoName, pkg.Name), pkg.RenameDependencies, localOwners); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateBundleRefs(bundles map[string]model.BundleRef, bundlePath string) error {
	names := make([]string, 0, len(bundles))
	for name := range bundles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ref := bundles[name]
		if !ValidName(name) {
			return fmt.Errorf("%s: invalid bundle name %q", bundlePath, name)
		}
		switch ref.Type {
		case repository.TypeLocal:
			if ref.Path == "" {
				return fmt.Errorf("%s: bundle %q is missing path", bundlePath, name)
			}
		case repository.TypeGit:
			if err := repository.ValidateURL(ref.URL); err != nil {
				return fmt.Errorf("%s: bundle %q: %w", bundlePath, name, err)
			}
			if err := repository.ValidateRef(repository.NormalizeRef(ref.Ref)); err != nil {
				return fmt.Errorf("%s: bundle %q: %w", bundlePath, name, err)
			}
		default:
			return fmt.Errorf("%s: bundle %q has invalid type %q", bundlePath, name, ref.Type)
		}
		seenEnvs := map[string]bool{}
		for _, imp := range ref.Environments {
			if seenEnvs[imp.Name] {
				return fmt.Errorf("%s: bundle %q: duplicate environment import %q", bundlePath, name, imp.Name)
			}
			seenEnvs[imp.Name] = true
		}
	}
	return nil
}

func validateRenameTargets(bundlePath, scope string, rules map[string]string, localOwners map[string]string) error {
	for from, to := range rules {
		if _, ok := localOwners[to]; !ok {
			return fmt.Errorf("%s: %s: dependency rename %q targets local package %q, which is not selected", bundlePath, scope, from, to)
		}
	}
	return nil
}

// Load reads and strictly validates the bundle-level files under root.
func Load(root string) (*Bundle, error) {
	return load(root, true)
}

// LoadMetadata reads bundle metadata without reading secret values.
func LoadMetadata(root string) (*Bundle, error) {
	return load(root, false)
}

func load(root string, withSecrets bool) (*Bundle, error) {
	b, err := LoadDeclarative(root)
	if err != nil {
		return nil, err
	}

	lockPath := filepath.Join(root, LockFileName)
	if err := schema.DecodeFile(lockPath, &b.Lock); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(lockPath, b.Lock.Schema, "repositories lock"); err != nil {
		return nil, err
	}

	b.ConfigValues, err = LoadValuesFile(filepath.Join(root, BundleConfigFileName))
	if err != nil {
		return nil, err
	}
	if withSecrets {
		b.SecretValues, err = LoadSecretValues(root)
		if err != nil {
			return nil, err
		}
	}
	composition, err := LoadComposition(b)
	if err != nil {
		return nil, err
	}
	b.Composition = composition
	return b, nil
}

// LoadValuesFile reads a schema-versioned values file. A missing file yields an
// empty map.
func LoadValuesFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return map[string]string{}, nil
	}
	var cf model.ConfigFile
	if err := schema.DecodeBundleConfigFile(path, &cf); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(path, cf.Schema, "config"); err != nil {
		return nil, err
	}
	if cf.Values == nil {
		return map[string]string{}, nil
	}
	return cf.Values, nil
}

// SecretRelativePath returns the bundle-root-relative path for one secret.
func SecretRelativePath(localPackage, arg string) string {
	return layout.SecretRelativePath(localPackage, arg)
}

// SecretFilePath returns the on-disk path for one secret.
func SecretFilePath(root, localPackage, arg string) string {
	return filepath.Join(layout.SecretsDir(root), localPackage, arg)
}

// SecretsDir returns the root of the top-level secret store.
func SecretsDir(root string) string {
	return layout.SecretsDir(root)
}

// LoadSecretValues reads the per-secret files under the bundle root. Files are
// keyed as <local-package>/<ARG>; missing stores yield an empty map. Errors
// include paths but never file contents.
func LoadSecretValues(root string) (map[string]string, error) {
	dir := SecretsDir(root)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	values := map[string]string{}
	for _, localEntry := range entries {
		local := localEntry.Name()
		localPath := filepath.Join(dir, local)
		if !localEntry.IsDir() || localEntry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s: unexpected secret store entry %q", localPath, local)
		}
		if local == layout.GitSecretsDirName {
			continue
		}
		if !ValidName(local) {
			return nil, fmt.Errorf("%s: invalid secret package name %q", localPath, local)
		}
		argEntries, err := os.ReadDir(localPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", localPath, err)
		}
		for _, argEntry := range argEntries {
			arg := argEntry.Name()
			argPath := filepath.Join(localPath, arg)
			if !argEntry.Type().IsRegular() || argEntry.Type()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("%s: unexpected secret store entry %q", argPath, arg)
			}
			if !ValidName(arg) {
				return nil, fmt.Errorf("%s: invalid secret argument name %q", argPath, arg)
			}
			data, err := os.ReadFile(argPath)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", argPath, err)
			}
			values[local+"/"+arg] = string(data)
		}
	}
	return values, nil
}

// RepositoryPath returns the on-disk directory that holds a repository's
// packages. Local repositories are resolved relative to the bundle root and may
// not escape it. Git repositories are read from the initialized workspace and
// must have a lock entry with a non-empty commit.
func (b *Bundle) RepositoryPath(name string) (string, error) {
	bundlePath := filepath.Join(b.Root, BundleFileName)
	if !ValidName(name) {
		return "", fmt.Errorf("%s: invalid repository name %q", bundlePath, name)
	}
	repo, ok := b.Config.Repositories[name]
	if !ok {
		return "", fmt.Errorf("%s: repository %q is not defined", bundlePath, name)
	}
	switch repo.Type {
	case "local":
		if repo.Path == "" {
			return "", fmt.Errorf("%s: repository %q is missing path", bundlePath, name)
		}
		dir, err := resolveWithin(b.Root, repo.Path)
		if err != nil {
			return "", fmt.Errorf("%s: repository %q: %w", bundlePath, name, err)
		}
		return requireDir(dir, fmt.Sprintf("repository %q", name))
	case "git":
		lockPath := filepath.Join(b.Root, LockFileName)
		lock, ok := b.Lock.Repositories[name]
		if !ok {
			return "", fmt.Errorf("%s: git repository %q has no lock entry", lockPath, name)
		}
		if strings.TrimSpace(lock.Commit) == "" {
			return "", fmt.Errorf("%s: git repository %q has an empty locked commit", lockPath, name)
		}
		dir := filepath.Join(b.Root, ExternalReposDir, name)
		return requireDir(dir, fmt.Sprintf("git repository %q", name))
	default:
		return "", fmt.Errorf("%s: repository %q has invalid type %q", bundlePath, name, repo.Type)
	}
}

func requireDir(dir, label string) (string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("%s directory %s is not available: %w", label, dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s path %s is not a directory", label, dir)
	}
	return dir, nil
}

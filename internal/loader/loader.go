package loader

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/repository"
	"github.com/toliak/klepkg/internal/schema"
)

const (
	BundleFileName        = "bundle.yaml"
	LockFileName          = "repositories.lock"
	BundleStateDir        = ".bundle"
	ConfigValuesFileName  = "config.yaml"
	ConfigSecretsFileName = "config.secrets"
	ExternalReposDir      = ".packages"
)

// Bundle is the fully decoded bundle-level configuration used by the resolver.
// It intentionally contains no package data; package loading lives in the
// resolve package so check and generate share a single loader.
type Bundle struct {
	Root string

	Config model.Bundle
	Lock   model.LockFile

	// Values holds resolved non-secret and secret configuration values keyed by
	// variable name. Secret values are never included in error messages.
	Values    map[string]string
	Variables map[string]model.Variable
}

// LoadDeclarative strictly decodes and validates the human-authored
// bundle.yaml. It does not read repositories.lock or .bundle state, so it is
// usable before the lock exists (init) and before configuration is collected
// (configure).
func LoadDeclarative(root string) (*Bundle, error) {
	root = filepath.Clean(root)
	b := &Bundle{Root: root}

	bundlePath := filepath.Join(root, BundleFileName)
	if err := schema.DecodeFile(bundlePath, &b.Config); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(bundlePath, b.Config.Schema, "bundle"); err != nil {
		return nil, err
	}

	if err := validateRepositories(b.Config.Repositories, bundlePath); err != nil {
		return nil, err
	}
	if err := validatePackageSelections(b.Config.Repositories, bundlePath); err != nil {
		return nil, err
	}
	if err := validateTargets(b.Config.Targets, bundlePath); err != nil {
		return nil, err
	}
	for _, variable := range b.Config.Variables {
		if _, err := schema.ValidateVariable(variable, "bundle.yaml"); err != nil {
			return nil, err
		}
	}
	if err := schema.ValidateVariableNames(b.Config.Variables); err != nil {
		return nil, fmt.Errorf("bundle.yaml: %w", err)
	}
	return b, nil
}

func validateRepositories(repos map[string]model.Repository, bundlePath string) error {
	for name, repo := range repos {
		if !ValidName(name) {
			return fmt.Errorf("%s: invalid repository name %q", bundlePath, name)
		}
		switch repo.Type {
		case repository.TypeLocal:
			if strings.TrimSpace(repo.Path) == "" {
				return fmt.Errorf("%s: repository %q is missing path", bundlePath, name)
			}
			if repo.URL != "" || repo.Ref != "" {
				return fmt.Errorf("%s: repository %q: local repository must not set url or ref", bundlePath, name)
			}
		case repository.TypeGit:
			if strings.TrimSpace(repo.URL) == "" {
				return fmt.Errorf("%s: repository %q: git url is required", bundlePath, name)
			}
			if repo.Path != "" {
				return fmt.Errorf("%s: repository %q: git repository must not set path", bundlePath, name)
			}
			if err := repository.ValidateRef(repository.NormalizeRef(repo.Ref)); err != nil {
				return fmt.Errorf("%s: repository %q: %w", bundlePath, name, err)
			}
		default:
			return fmt.Errorf("%s: repository %q: unsupported type %q (want %q or %q)", bundlePath, name, repo.Type, repository.TypeLocal, repository.TypeGit)
		}
	}
	return nil
}

func validatePackageSelections(repos map[string]model.Repository, bundlePath string) error {
	localOwners := map[string]string{}
	repoNames := make([]string, 0, len(repos))
	for name := range repos {
		repoNames = append(repoNames, name)
	}
	sort.Strings(repoNames)
	for _, repoName := range repoNames {
		repo := repos[repoName]
		if err := validateRenameMap(bundlePath, fmt.Sprintf("repository %q", repoName), repo.RenameDependencies); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, pkg := range repo.Packages {
			label := fmt.Sprintf("repository %q package", repoName)
			if !ValidName(pkg.Name) {
				return fmt.Errorf("%s: %s: invalid package name %q", bundlePath, label, pkg.Name)
			}
			if seen[pkg.Name] {
				return fmt.Errorf("%s: repository %q: duplicate package %q", bundlePath, repoName, pkg.Name)
			}
			seen[pkg.Name] = true
			local := pkg.LocalName
			if local == "" {
				local = pkg.Name
			}
			if !ValidName(local) {
				return fmt.Errorf("%s: repository %q package %q: invalid local_name %q", bundlePath, repoName, pkg.Name, pkg.LocalName)
			}
			source := repoName + ":" + pkg.Name
			if prev, ok := localOwners[local]; ok {
				return fmt.Errorf("%s: local package name %q collides between %q and %q", bundlePath, local, prev, source)
			}
			localOwners[local] = source
			if err := validateRenameMap(bundlePath, fmt.Sprintf("repository %q package %q", repoName, pkg.Name), pkg.RenameDependencies); err != nil {
				return err
			}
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

func validateRenameTargets(bundlePath, scope string, rules map[string]string, localOwners map[string]string) error {
	for from, to := range rules {
		if _, ok := localOwners[to]; !ok {
			return fmt.Errorf("%s: %s: dependency rename %q targets local package %q, which is not selected", bundlePath, scope, from, to)
		}
	}
	return nil
}

func validateRenameMap(bundlePath, scope string, rules map[string]string) error {
	for from, to := range rules {
		if !ValidName(from) {
			return fmt.Errorf("%s: %s: invalid rename source %q", bundlePath, scope, from)
		}
		if !ValidName(to) {
			return fmt.Errorf("%s: %s: invalid rename target %q", bundlePath, scope, to)
		}
	}
	return nil
}

func validateTargets(targets map[string]model.Target, bundlePath string) error {
	for name, target := range targets {
		if !ValidName(name) {
			return fmt.Errorf("%s: invalid target name %q", bundlePath, name)
		}
		if strings.TrimSpace(target.Platform) == "" {
			return fmt.Errorf("%s: target %q is missing platform", bundlePath, name)
		}
	}
	return nil
}

// Load reads and strictly validates the bundle-level files under root.
func Load(root string) (*Bundle, error) {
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

	bundlePath := filepath.Join(root, BundleFileName)
	values, err := loadConfigValues(root)
	if err != nil {
		return nil, err
	}
	vars, err := resolveVariables(bundlePath, b.Config.Variables, values)
	if err != nil {
		return nil, err
	}
	b.Values = values
	b.Variables = vars
	return b, nil
}

func loadConfigValues(root string) (map[string]string, error) {
	values := map[string]string{}
	for _, item := range []struct {
		name   string
		secret bool
	}{
		{ConfigValuesFileName, false},
		{ConfigSecretsFileName, true},
	} {
		path := filepath.Join(root, BundleStateDir, item.name)
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		var cf model.ConfigFile
		if err := schema.Decode(path, data, &cf); err != nil {
			if item.secret {
				return nil, fmt.Errorf("parse %s: invalid secrets file", path)
			}
			return nil, err
		}
		if err := schema.RequireVersion(path, cf.Schema, "config"); err != nil {
			return nil, err
		}
		for name, value := range cf.Values {
			values[name] = value
		}
	}
	return values, nil
}

func resolveVariables(bundlePath string, variables []model.Variable, values map[string]string) (map[string]model.Variable, error) {
	vars := make(map[string]model.Variable, len(variables))
	for _, v := range variables {
		if !ValidName(v.Name) {
			return nil, fmt.Errorf("%s: invalid variable name %q", bundlePath, v.Name)
		}
		if _, dup := vars[v.Name]; dup {
			return nil, fmt.Errorf("%s: duplicate variable %q", bundlePath, v.Name)
		}
		vars[v.Name] = v
	}
	for _, v := range variables {
		if _, ok := values[v.Name]; !ok && v.Default != "" {
			values[v.Name] = v.Default
		}
		if v.Required && values[v.Name] == "" {
			return nil, fmt.Errorf("%s: required variable %q has no value", bundlePath, v.Name)
		}
	}
	return vars, nil
}

// ExpansionValues returns the configured values eligible for ${VAR} expansion
// in bundle files. Secret-typed variables are excluded so their values cannot
// flow into generated build files.
func (b *Bundle) ExpansionValues() map[string]string {
	values := make(map[string]string, len(b.Values))
	for name, value := range b.Values {
		if b.Variables[name].Type == "secret" {
			continue
		}
		values[name] = value
	}
	return values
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

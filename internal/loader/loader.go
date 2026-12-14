package loader

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/schema"
)

const (
	BundleFileName        = "bundle.yaml"
	TargetsFileName       = "targets.yaml"
	RepositoriesFileName  = "repositories.yaml"
	LockFileName          = "repositories.lock"
	ConfigureFileName     = "configure.yaml"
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

	Config       model.Bundle
	Targets      model.TargetsFile
	Repositories model.RepositoriesFile
	Lock         model.LockFile
	Configure    model.ConfigureFile

	// Values holds resolved non-secret and secret configuration values keyed by
	// variable name. Secret values are never included in error messages.
	Values    map[string]string
	Variables map[string]model.Variable
}

// Load reads and strictly validates the bundle-level files under root.
func Load(root string) (*Bundle, error) {
	root = filepath.Clean(root)
	b := &Bundle{Root: root}

	bundlePath := filepath.Join(root, BundleFileName)
	if err := schema.DecodeFile(bundlePath, &b.Config); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(bundlePath, b.Config.Schema, "bundle"); err != nil {
		return nil, err
	}

	targetsPath := filepath.Join(root, TargetsFileName)
	if err := schema.DecodeFile(targetsPath, &b.Targets); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(targetsPath, b.Targets.Schema, "targets"); err != nil {
		return nil, err
	}

	reposPath := filepath.Join(root, RepositoriesFileName)
	if err := schema.DecodeFile(reposPath, &b.Repositories); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(reposPath, b.Repositories.Schema, "repositories"); err != nil {
		return nil, err
	}
	for name := range b.Repositories.Repositories {
		if !ValidName(name) {
			return nil, fmt.Errorf("%s: invalid repository name %q", reposPath, name)
		}
	}

	lockPath := filepath.Join(root, LockFileName)
	if err := schema.DecodeFile(lockPath, &b.Lock); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(lockPath, b.Lock.Schema, "repositories lock"); err != nil {
		return nil, err
	}

	configurePath := filepath.Join(root, ConfigureFileName)
	if err := schema.DecodeFile(configurePath, &b.Configure); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(configurePath, b.Configure.Schema, "configure"); err != nil {
		return nil, err
	}

	values, err := loadConfigValues(root)
	if err != nil {
		return nil, err
	}
	vars, err := resolveVariables(configurePath, b.Configure, values)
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

func resolveVariables(configurePath string, cfg model.ConfigureFile, values map[string]string) (map[string]model.Variable, error) {
	vars := make(map[string]model.Variable, len(cfg.Variables))
	for _, v := range cfg.Variables {
		if !ValidName(v.Name) {
			return nil, fmt.Errorf("%s: invalid variable name %q", configurePath, v.Name)
		}
		if _, dup := vars[v.Name]; dup {
			return nil, fmt.Errorf("%s: duplicate variable %q", configurePath, v.Name)
		}
		vars[v.Name] = v
	}
	for _, v := range cfg.Variables {
		if _, ok := values[v.Name]; !ok && v.Default != "" {
			values[v.Name] = v.Default
		}
		if v.Required && values[v.Name] == "" {
			return nil, fmt.Errorf("%s: required variable %q has no value", configurePath, v.Name)
		}
	}
	return vars, nil
}

// RepositoryPath returns the on-disk directory that holds a repository's
// packages. Local repositories are resolved relative to the bundle root and may
// not escape it. Git repositories are read from the initialized workspace and
// must have a lock entry with a non-empty commit.
func (b *Bundle) RepositoryPath(name string) (string, error) {
	reposPath := filepath.Join(b.Root, RepositoriesFileName)
	if !ValidName(name) {
		return "", fmt.Errorf("%s: invalid repository name %q", reposPath, name)
	}
	repo, ok := b.Repositories.Repositories[name]
	if !ok {
		return "", fmt.Errorf("%s: repository %q is not defined", reposPath, name)
	}
	switch repo.Type {
	case "local":
		if repo.Path == "" {
			return "", fmt.Errorf("%s: repository %q is missing path", reposPath, name)
		}
		dir, err := resolveWithin(b.Root, repo.Path)
		if err != nil {
			return "", fmt.Errorf("%s: repository %q: %w", reposPath, name, err)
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
		return "", fmt.Errorf("%s: repository %q has invalid type %q", reposPath, name, repo.Type)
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

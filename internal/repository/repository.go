package repository

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/schema"
)

const (
	TypeLocal = "local"
	TypeGit   = "git"
)

// Load strictly reads and validates <root>/repositories.yaml.
func Load(root string) (model.RepositoriesFile, error) {
	path := filepath.Join(root, "repositories.yaml")
	var file model.RepositoriesFile
	if err := schema.DecodeFile(path, &file); err != nil {
		return model.RepositoriesFile{}, err
	}
	if err := schema.RequireVersion(path, file.Schema, "repositories"); err != nil {
		return model.RepositoriesFile{}, err
	}
	if err := validate(filepath.Base(path), file); err != nil {
		return model.RepositoriesFile{}, err
	}
	return file, nil
}

func validate(path string, file model.RepositoriesFile) error {
	for name, repo := range file.Repositories {
		if err := ValidateName(name); err != nil {
			return fmt.Errorf("%s: repository %q: %w", path, name, err)
		}
		switch repo.Type {
		case TypeLocal:
			if strings.TrimSpace(repo.Path) == "" {
				return fmt.Errorf("%s: repository %q: local path is required", path, name)
			}
			if repo.URL != "" || repo.Ref != "" {
				return fmt.Errorf("%s: repository %q: local repository must not set url or ref", path, name)
			}
		case TypeGit:
			if strings.TrimSpace(repo.URL) == "" {
				return fmt.Errorf("%s: repository %q: git url is required", path, name)
			}
			if repo.Path != "" {
				return fmt.Errorf("%s: repository %q: git repository must not set path", path, name)
			}
			if err := validateRef(normalizeRef(repo.Ref)); err != nil {
				return fmt.Errorf("%s: repository %q: %w", path, name, err)
			}
		default:
			return fmt.Errorf("%s: repository %q: unsupported type %q (want %q or %q)", path, name, repo.Type, TypeLocal, TypeGit)
		}
	}
	return nil
}

// ValidateName ensures a repository name is a single safe path component.
func ValidateName(name string) error {
	if name == "" {
		return errors.New("name is empty")
	}
	if name == "." || name == ".." {
		return fmt.Errorf("name %q is not a valid path component", name)
	}
	if strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("name %q must not contain path separators", name)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("name %q contains control characters", name)
		}
	}
	return nil
}

func normalizeRef(ref string) string {
	if ref == "" {
		return "HEAD"
	}
	return ref
}

func validateRef(ref string) error {
	if ref == "" {
		return errors.New("ref is empty")
	}
	if ref == "HEAD" {
		return nil
	}
	if ref[0] == '-' {
		return fmt.Errorf("ref %q must not start with '-'", ref)
	}
	if strings.Contains(ref, "..") {
		return fmt.Errorf("ref %q must not contain %q", ref, "..")
	}
	if strings.ContainsAny(ref, " ~^:?*[\\{}") {
		return fmt.Errorf("ref %q contains invalid characters", ref)
	}
	if strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") || strings.Contains(ref, "//") {
		return fmt.Errorf("ref %q has an invalid slash placement", ref)
	}
	if strings.HasSuffix(ref, ".") || strings.HasSuffix(ref, ".lock") {
		return fmt.Errorf("ref %q has an invalid suffix", ref)
	}
	for _, r := range ref {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("ref %q contains control characters", ref)
		}
	}
	return nil
}

// PackageDir returns the materialization path for a git repository under
// <root>/.packages/<name>, rejecting names that could escape.
func PackageDir(root, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	base := filepath.Join(root, ".packages")
	dir := filepath.Join(base, name)
	if !within(base, dir) {
		return "", fmt.Errorf("repository %q escapes %s", name, base)
	}
	return dir, nil
}

// ResolveLocal validates a root-relative local repository path and returns the
// absolute location. The path must stay inside root and be an existing
// directory.
func ResolveLocal(root, rel string) (string, error) {
	if rel == "" {
		return "", errors.New("local path is empty")
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("local path %q must be relative to the bundle root", rel)
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("local path %q escapes the bundle root", rel)
	}
	joined := filepath.Join(root, clean)
	if !within(root, joined) {
		return "", fmt.Errorf("local path %q escapes the bundle root", rel)
	}
	info, err := os.Stat(joined)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("local path %q does not exist", rel)
		}
		return "", fmt.Errorf("local path %q: %w", rel, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("local path %q is not a directory", rel)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve root %q: %w", root, err)
	}
	realJoined, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", fmt.Errorf("local path %q: %w", rel, err)
	}
	if !within(realRoot, realJoined) {
		return "", fmt.Errorf("local path %q escapes the bundle root via a symlink", rel)
	}
	return joined, nil
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel))
}

// LoadLock reads <root>/repositories.lock when present. The boolean reports
// whether the file existed.
func LoadLock(root string) (model.LockFile, bool, error) {
	path := filepath.Join(root, "repositories.lock")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return model.LockFile{}, false, nil
		}
		return model.LockFile{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	var lock model.LockFile
	if err := schema.Decode(path, data, &lock); err != nil {
		return model.LockFile{}, false, err
	}
	if err := schema.RequireVersion(path, lock.Schema, "lockfile"); err != nil {
		return model.LockFile{}, false, err
	}
	if lock.Repositories == nil {
		lock.Repositories = map[string]model.LockedRepository{}
	}
	return lock, true, nil
}

// WriteLock atomically writes <root>/repositories.lock.
func WriteLock(root string, lock model.LockFile) error {
	lock.Schema = model.SchemaVersion
	if lock.Repositories == nil {
		lock.Repositories = map[string]model.LockedRepository{}
	}
	data, err := yaml.Marshal(lock)
	if err != nil {
		return fmt.Errorf("encode lock: %w", err)
	}
	path := filepath.Join(root, "repositories.lock")
	if err := writeFileAtomic(path, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

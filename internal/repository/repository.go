package repository

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/toliak/klepkg/internal/layout"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/schema"
)

const (
	TypeLocal = "local"
	TypeGit   = "git"
)

// PackageDir returns the materialization path for a git repository under
// <root>/.klepkg/repos/<name>, rejecting names that could escape.
func PackageDir(root, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}
	base := layout.ReposDir(root)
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
	return resolveDirWithin(root, rel, "local path", "bundle root", false)
}

// ResolvePackageDir validates a repository-relative package directory and
// returns the absolute location. Every path segment must be a safe name; the
// directory must exist inside root and must not escape through a symlink.
func ResolvePackageDir(root, rel string) (string, error) {
	if rel == "" {
		return "", errors.New("package path is empty")
	}
	if strings.Contains(rel, `\`) {
		return "", fmt.Errorf("package path %q must use '/' separators", rel)
	}
	for _, segment := range strings.Split(rel, "/") {
		if err := ValidateName(segment); err != nil {
			return "", fmt.Errorf("package path %q: %w", rel, err)
		}
	}
	return resolveDirWithin(root, rel, "package path", "repository root", true)
}

func resolveDirWithin(root, rel, label, boundary string, allowMissing bool) (string, error) {
	if rel == "" {
		return "", fmt.Errorf("%s is empty", label)
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("%s %q must be relative to the %s", label, rel, boundary)
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("%s %q escapes the %s", label, rel, boundary)
	}
	joined := filepath.Join(root, clean)
	if !within(root, joined) {
		return "", fmt.Errorf("%s %q escapes the %s", label, rel, boundary)
	}
	info, err := os.Stat(joined)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if allowMissing {
				return joined, nil
			}
			return "", fmt.Errorf("%s %q does not exist", label, rel)
		}
		return "", fmt.Errorf("%s %q: %w", label, rel, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s %q is not a directory", label, rel)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve root %q: %w", root, err)
	}
	realJoined, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", fmt.Errorf("%s %q: %w", label, rel, err)
	}
	if !within(realRoot, realJoined) {
		return "", fmt.Errorf("%s %q escapes the %s via a symlink", label, rel, boundary)
	}
	return joined, nil
}

// ResolveLocalPath validates a root-relative local path and returns it. Unlike
// ResolveLocal it tolerates a path that does not exist yet, while still
// rejecting escapes and symlink escapes for existing paths.
func ResolveLocalPath(root, rel string) (string, error) {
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
	if err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("local path %q is not a directory", rel)
		}
		if _, err := ResolveLocal(root, rel); err != nil {
			return "", err
		}
		return joined, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return joined, nil
	}
	return "", fmt.Errorf("local path %q: %w", rel, err)
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel))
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

// ValidateURL rejects repository URLs with embedded credentials. Credentials
// belong in the ignored secret store, never in bundle.yaml or locks.
func ValidateURL(raw string) error {
	if !strings.Contains(raw, "://") {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("invalid repository URL")
	}
	if u.User != nil {
		return errors.New("repository URL must not contain embedded credentials; credentials are stored under .klepkg/secrets")
	}
	return nil
}

// ValidateRef validates a normalized repository ref string.
func ValidateRef(ref string) error { return validateRef(ref) }

// NormalizeRef returns the effective ref string, defaulting to HEAD.
func NormalizeRef(ref string) string { return normalizeRef(ref) }

// LoadLock reads <root>/repositories.lock when present. The boolean reports
// whether the file existed. The returned map is never nil.
func LoadLock(root string) (model.LockFile, bool, error) {
	path := filepath.Join(root, "repositories.lock")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return model.LockFile{Repositories: map[string]model.LockedRepository{}}, false, nil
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

// NestedBundleRoot returns the workspace path for a child bundle at the given
// alias path below the top-level bundle root.
func NestedBundleRoot(root string, aliases []string) (string, error) {
	parts, err := nestedAliasParts(aliases)
	if err != nil {
		return "", err
	}
	base := filepath.Join(layout.ReposDir(root), ".klepkg", "bundles")
	dir := filepath.Join(append([]string{base}, append(parts, "root")...)...)
	if !within(base, dir) {
		return "", fmt.Errorf("bundle path escapes %s", base)
	}
	return dir, nil
}

// NestedRepoDir returns the workspace path for a repository belonging to the
// child bundle at the given alias path.
func NestedRepoDir(root string, aliases []string, name string) (string, error) {
	parts, err := nestedAliasParts(aliases)
	if err != nil {
		return "", err
	}
	if err := ValidateName(name); err != nil {
		return "", err
	}
	base := filepath.Join(layout.ReposDir(root), ".klepkg", "bundles")
	dir := filepath.Join(append([]string{base}, append(parts, "repos", name)...)...)
	if !within(base, dir) {
		return "", fmt.Errorf("repository path escapes %s", base)
	}
	return dir, nil
}

func nestedAliasParts(aliases []string) ([]string, error) {
	if len(aliases) == 0 {
		return nil, fmt.Errorf("nested bundle path is empty")
	}
	parts := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		if alias == "." || alias == ".." {
			return nil, fmt.Errorf("invalid bundle alias %q", alias)
		}
		if err := ValidateName(alias); err != nil {
			return nil, err
		}
		parts = append(parts, alias)
	}
	return parts, nil
}

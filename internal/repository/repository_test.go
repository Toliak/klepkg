package repository

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLoadRejectsUnsupportedSchema(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "repositories.yaml"), "schema: 2\nrepositories: {}\n")
	if _, err := Load(root); err == nil {
		t.Fatal("expected unsupported schema error")
	}
}

func TestLoadRejectsEscapingRepositoryName(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "repositories.yaml"), "schema: 1\nrepositories:\n  ../evil:\n    type: local\n    path: pkgs\n")
	if _, err := Load(root); err == nil {
		t.Fatal("expected escaping repository name error")
	}
}

func TestResolveLocalRejectsPathEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if _, err := ResolveLocal(root, filepath.Join("..", filepath.Base(outside))); err == nil {
		t.Fatal("expected path escape error")
	}
}

func TestResolveLocalRejectsAbsolutePath(t *testing.T) {
	root := t.TempDir()
	if _, err := ResolveLocal(root, root); err == nil {
		t.Fatal("expected absolute path error")
	}
}

func TestResolveLocalRejectsMissingPath(t *testing.T) {
	root := t.TempDir()
	if _, err := ResolveLocal(root, "missing"); err == nil {
		t.Fatal("expected missing path error")
	}
}

func TestResolveLocalRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := ResolveLocal(root, "link"); err == nil {
		t.Fatal("expected symlink escape error")
	}
}

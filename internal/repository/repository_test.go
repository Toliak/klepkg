package repository

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toliak/klepkg/internal/model"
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

func TestValidateRef(t *testing.T) {
	cases := []struct {
		ref  string
		want bool
	}{
		{"HEAD", true},
		{"v1", true},
		{"", false},
		{"-bad", false},
		{"a..b", false},
		{"/bad", false},
		{"bad/", false},
		{"bad.lock", false},
		{"bad.", false},
		{"main", true},
	}
	for _, tc := range cases {
		got := ValidateRef(tc.ref) == nil
		if got != tc.want {
			t.Errorf("ValidateRef(%q) = %v, want %v", tc.ref, got, tc.want)
		}
	}
}

func TestNormalizeRef(t *testing.T) {
	if got := NormalizeRef(""); got != "HEAD" {
		t.Fatalf("NormalizeRef(\"\") = %q, want HEAD", got)
	}
	if got := NormalizeRef("main"); got != "main" {
		t.Fatalf("NormalizeRef(\"main\") = %q, want main", got)
	}
}

func TestValidateName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"demo", true},
		{"", false},
		{".", false},
		{"..", false},
		{"../evil", false},
		{"a/b", false},
	}
	for _, tc := range cases {
		got := ValidateName(tc.name) == nil
		if got != tc.want {
			t.Errorf("ValidateName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLoadLockDefaults(t *testing.T) {
	root := t.TempDir()
	lock, ok, err := LoadLock(root)
	if err != nil {
		t.Fatalf("load lock: %v", err)
	}
	if ok {
		t.Fatal("expected no lock file")
	}
	if lock.Repositories == nil {
		t.Fatal("expected non-nil empty repositories map")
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

func TestResolvePackageDirRejectsUnsafePaths(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "github", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "github", "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		"",
		"/github/app",
		"../outside",
		"github//app",
		"github/../app",
		`github\app`,
		"github/file",
	} {
		if _, err := ResolvePackageDir(root, rel); err == nil {
			t.Errorf("ResolvePackageDir(%q) accepted unsafe path", rel)
		}
	}
}

func TestResolvePackageDirRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "github"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "github", "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := ResolvePackageDir(root, "github/link"); err == nil {
		t.Fatal("expected symlink escape error")
	}
}

func TestRedactCredentialURLInError(t *testing.T) {
	url := "https://user:s3cr3t@example.com/repo.git"
	err := fmt.Errorf("authentication failed for %s", url)
	got := sanitized("fetch repository", url, err).Error()
	if strings.Contains(got, "s3cr3t") || strings.Contains(got, "user:") || strings.Contains(got, url) {
		t.Fatalf("credentials leaked in error: %s", got)
	}
	if !strings.Contains(got, "<redacted>") {
		t.Fatalf("credentials were not redacted: %s", got)
	}
}

func TestMaterializeRedactsCredentialURL(t *testing.T) {
	root := t.TempDir()
	repo := model.Repository{Type: TypeGit, URL: "https://user:s3cr3t@127.0.0.1:1/repo.git"}
	if _, err := Materialize(context.Background(), root, "demo", repo, model.LockedRepository{}, false, nil); err == nil {
		t.Fatal("expected clone failure")
	} else if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("credentials leaked in error: %v", err)
	}
}

func TestValidateURLRejectsEmbeddedCredentials(t *testing.T) {
	for _, raw := range []string{
		"https://alice:s3cr3t@example.com/repo.git",
		"https://tok3n@example.com/repo.git",
		"http://alice:s3cr3t@example.com/repo.git",
	} {
		err := ValidateURL(raw)
		if err == nil {
			t.Errorf("ValidateURL(%q) accepted embedded credentials", raw)
			continue
		}
		if strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "alice") || strings.Contains(err.Error(), "tok3n") {
			t.Errorf("ValidateURL(%q) leaked credentials: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"https://example.com/repo.git",
		"file:///tmp/repo",
		"/tmp/repo",
		"file:///tmp/user/repo",
	} {
		if err := ValidateURL(raw); err != nil {
			t.Errorf("ValidateURL(%q) = %v", raw, err)
		}
	}
}

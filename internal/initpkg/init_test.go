package initpkg

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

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

func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func readLock(t *testing.T, root string) model.LockFile {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "repositories.lock"))
	if err != nil {
		t.Fatalf("read lock: %v", err)
	}
	var lock model.LockFile
	if err := yaml.Unmarshal(data, &lock); err != nil {
		t.Fatalf("parse lock: %v", err)
	}
	return lock
}

func TestRunDoesNotWriteLockOnFailure(t *testing.T) {
	root := t.TempDir()
	existing := "schema: 1\nrepositories:\n  old:\n    source: example\n    ref: v1\n    commit: abcdef0\n"
	writeTestFile(t, filepath.Join(root, "repositories.lock"), existing)
	writeTestFile(t, filepath.Join(root, "repositories.yaml"), "schema: 1\nrepositories:\n  bad:\n    type: git\n    url: /nonexistent/repository\n    ref: HEAD\n")

	if err := Run(root, false, io.Discard); err == nil {
		t.Fatal("expected git materialization failure")
	}
	got, err := os.ReadFile(filepath.Join(root, "repositories.lock"))
	if err != nil {
		t.Fatalf("read lock: %v", err)
	}
	if string(got) != existing {
		t.Fatalf("lock was modified on failure:\n%s", got)
	}
}

func TestRunHonorsLockAndDoesNotFollowMovedRef(t *testing.T) {
	requireGit(t)

	src := t.TempDir()
	git(t, src, "init", "-q", "-b", "main")
	writeTestFile(t, filepath.Join(src, "file.txt"), "one\n")
	git(t, src, "add", "file.txt")
	git(t, src, "commit", "-q", "-m", "one")
	git(t, src, "tag", "v1")
	first := git(t, src, "rev-parse", "HEAD")

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "repositories.yaml"),
		"schema: 1\nrepositories:\n  demo:\n    type: git\n    url: \""+src+"\"\n    ref: v1\n")

	if err := Run(root, false, io.Discard); err != nil {
		t.Fatalf("initial run: %v", err)
	}
	checkout := filepath.Join(root, ".packages", "demo")
	if got := git(t, checkout, "rev-parse", "HEAD"); got != first {
		t.Fatalf("initial checkout = %s, want %s", got, first)
	}
	if got := readLock(t, root).Repositories["demo"].Commit; got != first {
		t.Fatalf("initial lock = %s, want %s", got, first)
	}

	writeTestFile(t, filepath.Join(src, "file.txt"), "two\n")
	git(t, src, "add", "file.txt")
	git(t, src, "commit", "-q", "-m", "two")
	git(t, src, "tag", "-f", "v1")
	second := git(t, src, "rev-parse", "HEAD")
	if second == first {
		t.Fatal("source commit did not advance")
	}

	if err := Run(root, false, io.Discard); err != nil {
		t.Fatalf("locked run: %v", err)
	}
	if got := git(t, checkout, "rev-parse", "HEAD"); got != first {
		t.Fatalf("locked run followed moved ref: HEAD = %s, want %s", got, first)
	}
	if got := readLock(t, root).Repositories["demo"].Commit; got != first {
		t.Fatalf("locked run rewrote commit: %s, want %s", got, first)
	}

	if err := Run(root, true, io.Discard); err != nil {
		t.Fatalf("update run: %v", err)
	}
	if got := git(t, checkout, "rev-parse", "HEAD"); got != second {
		t.Fatalf("update run HEAD = %s, want %s", got, second)
	}
	if got := readLock(t, root).Repositories["demo"].Commit; got != second {
		t.Fatalf("update run lock = %s, want %s", got, second)
	}
}

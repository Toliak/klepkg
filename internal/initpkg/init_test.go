package initpkg

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	formatcfg "github.com/go-git/go-git/v6/plumbing/format/config"
	"github.com/go-git/go-git/v6/plumbing/object"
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

func initRepo(t *testing.T, dir string) *git.Repository {
	t.Helper()
	return initRepoWithFormat(t, dir, formatcfg.SHA1)
}

func initRepoWithFormat(t *testing.T, dir string, objectFormat formatcfg.ObjectFormat) *git.Repository {
	t.Helper()
	r, err := git.PlainInit(dir, false,
		git.WithDefaultBranch(plumbing.NewBranchReferenceName("main")),
		git.WithObjectFormat(objectFormat),
	)
	if err != nil {
		t.Fatalf("init %s: %v", dir, err)
	}
	return r
}

func commitFile(t *testing.T, r *git.Repository, dir, content, message string) plumbing.Hash {
	t.Helper()
	writeTestFile(t, filepath.Join(dir, "file.txt"), content)
	w, err := r.Worktree()
	if err != nil {
		t.Fatalf("worktree: %v", err)
	}
	if _, err := w.Add("file.txt"); err != nil {
		t.Fatalf("add file.txt: %v", err)
	}
	hash, err := w.Commit(message, &git.CommitOptions{
		Author: &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()},
	})
	if err != nil {
		t.Fatalf("commit %s: %v", message, err)
	}
	return hash
}

func moveTag(t *testing.T, r *git.Repository, name string, hash plumbing.Hash) {
	t.Helper()
	if _, err := r.Tag(name); err == nil {
		if err := r.DeleteTag(name); err != nil {
			t.Fatalf("delete tag %s: %v", name, err)
		}
	}
	if _, err := r.CreateTag(name, hash, nil); err != nil {
		t.Fatalf("create tag %s: %v", name, err)
	}
}

func headCommit(t *testing.T, dir string) string {
	t.Helper()
	r, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatalf("open %s: %v", dir, err)
	}
	ref, err := r.Head()
	if err != nil {
		t.Fatalf("head %s: %v", dir, err)
	}
	return strings.ToLower(ref.Hash().String())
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
	writeTestFile(t, filepath.Join(root, "bundle.yaml"), "schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  debian-amd64:\n    build_platform: linux/amd64\n    family: debian\n    base_image: docker.io/library/debian:latest\nrepositories:\n  bad:\n    type: git\n    url: /nonexistent/repository\n    ref: HEAD\n\n")

	if err := Run(root, false, strings.NewReader(""), io.Discard); err == nil {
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
	src := t.TempDir()
	r := initRepo(t, src)
	first := commitFile(t, r, src, "one\n", "one")
	moveTag(t, r, "v1", first)

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bundle.yaml"),
		"schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  debian-amd64:\n    build_platform: linux/amd64\n    family: debian\n    base_image: docker.io/library/debian:latest\nrepositories:\n  demo:\n    type: git\n    url: \""+src+"\"\n    ref: v1\n\n")

	if err := Run(root, false, strings.NewReader(""), io.Discard); err != nil {
		t.Fatalf("initial run: %v", err)
	}
	checkout := filepath.Join(root, ".klepkg", "repos", "demo")
	if got := headCommit(t, checkout); got != first.String() {
		t.Fatalf("initial checkout = %s, want %s", got, first.String())
	}
	if got := readLock(t, root).Repositories["demo"].Commit; got != first.String() {
		t.Fatalf("initial lock = %s, want %s", got, first.String())
	}

	second := commitFile(t, r, src, "two\n", "two")
	moveTag(t, r, "v1", second)
	if second == first {
		t.Fatal("source commit did not advance")
	}

	if err := Run(root, false, strings.NewReader(""), io.Discard); err != nil {
		t.Fatalf("locked run: %v", err)
	}
	if got := headCommit(t, checkout); got != first.String() {
		t.Fatalf("locked run followed moved ref: HEAD = %s, want %s", got, first.String())
	}
	if got := readLock(t, root).Repositories["demo"].Commit; got != first.String() {
		t.Fatalf("locked run rewrote commit: %s, want %s", got, first.String())
	}

	if err := Run(root, true, strings.NewReader(""), io.Discard); err != nil {
		t.Fatalf("update run: %v", err)
	}
	if got := headCommit(t, checkout); got != second.String() {
		t.Fatalf("update run HEAD = %s, want %s", got, second.String())
	}
	if got := readLock(t, root).Repositories["demo"].Commit; got != second.String() {
		t.Fatalf("update run lock = %s, want %s", got, second.String())
	}
}

func TestRunMaterializesSHA256Repository(t *testing.T) {
	for _, scheme := range []string{"path", "file"} {
		t.Run(scheme, func(t *testing.T) {
			src := t.TempDir()
			r := initRepoWithFormat(t, src, formatcfg.SHA256)
			first := commitFile(t, r, src, "one\n", "one")
			moveTag(t, r, "v1", first)
			if len(first.String()) != 64 {
				t.Fatalf("source commit %s is not a SHA-256 hash", first)
			}

			repoURL := src
			if scheme == "file" {
				repoURL = "file://" + src
			}
			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, "bundle.yaml"),
				"schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  debian-amd64:\n    build_platform: linux/amd64\n    family: debian\n    base_image: docker.io/library/debian:latest\nrepositories:\n  demo:\n    type: git\n    url: \""+repoURL+"\"\n    ref: v1\n\n")

			if err := Run(root, false, strings.NewReader(""), io.Discard); err != nil {
				t.Fatalf("initial run: %v", err)
			}
			checkout := filepath.Join(root, ".klepkg", "repos", "demo")
			if got := headCommit(t, checkout); got != first.String() {
				t.Fatalf("initial checkout = %s, want %s", got, first.String())
			}
			if got := readLock(t, root).Repositories["demo"].Commit; got != first.String() {
				t.Fatalf("initial lock = %s, want %s", got, first.String())
			}
			got, err := os.ReadFile(filepath.Join(checkout, "file.txt"))
			if err != nil {
				t.Fatalf("read checkout: %v", err)
			}
			if string(got) != "one\n" {
				t.Fatalf("checkout content = %q, want %q", got, "one\n")
			}

			second := commitFile(t, r, src, "two\n", "two")
			moveTag(t, r, "v1", second)
			if second == first {
				t.Fatal("source commit did not advance")
			}

			if err := Run(root, false, strings.NewReader(""), io.Discard); err != nil {
				t.Fatalf("locked run: %v", err)
			}
			if got := headCommit(t, checkout); got != first.String() {
				t.Fatalf("locked run followed moved ref: HEAD = %s, want %s", got, first.String())
			}
			if got := readLock(t, root).Repositories["demo"].Commit; got != first.String() {
				t.Fatalf("locked run rewrote commit: %s, want %s", got, first.String())
			}

			if err := Run(root, true, strings.NewReader(""), io.Discard); err != nil {
				t.Fatalf("update run: %v", err)
			}
			if got := headCommit(t, checkout); got != second.String() {
				t.Fatalf("update run HEAD = %s, want %s", got, second.String())
			}
			if got := readLock(t, root).Repositories["demo"].Commit; got != second.String() {
				t.Fatalf("update run lock = %s, want %s", got, second.String())
			}
			got, err = os.ReadFile(filepath.Join(checkout, "file.txt"))
			if err != nil {
				t.Fatalf("read updated checkout: %v", err)
			}
			if string(got) != "two\n" {
				t.Fatalf("updated checkout content = %q, want %q", got, "two\n")
			}
		})
	}
}

func TestRunWithoutGitInPath(t *testing.T) {
	empty := t.TempDir()
	t.Setenv("PATH", empty)

	src := t.TempDir()
	r := initRepo(t, src)
	commitFile(t, r, src, "one\n", "one")

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bundle.yaml"),
		"schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  debian-amd64:\n    build_platform: linux/amd64\n    family: debian\n    base_image: docker.io/library/debian:latest\nrepositories:\n  demo:\n    type: git\n    url: \"file://"+src+"\"\n    ref: HEAD\n\n")

	if err := Run(root, false, strings.NewReader(""), io.Discard); err != nil {
		t.Fatalf("run without git on PATH: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "repositories.lock")); err != nil {
		t.Fatalf("repositories.lock was not written: %v", err)
	}
	if got := readLock(t, root).Repositories["demo"].Source; got != "file://"+src {
		t.Fatalf("lock source = %q, want %q", got, "file://"+src)
	}

	checkout, err := git.PlainOpen(filepath.Join(root, ".klepkg", "repos", "demo"))
	if err != nil {
		t.Fatalf("open checkout: %v", err)
	}
	remoteHead, err := checkout.Reference(plumbing.NewRemoteHEADReferenceName("origin"), false)
	if err != nil {
		t.Fatalf("resolve refs/remotes/origin/HEAD: %v", err)
	}
	if want := plumbing.NewRemoteReferenceName("origin", "main"); remoteHead.Type() != plumbing.SymbolicReference || remoteHead.Target() != want {
		t.Fatalf("origin HEAD = %s, want symbolic ref to %s", remoteHead.String(), want)
	}
}

func commitPath(t *testing.T, r *git.Repository, dir, rel, content, message string) plumbing.Hash {
	t.Helper()
	writeTestFile(t, filepath.Join(dir, rel), content)
	w, err := r.Worktree()
	if err != nil {
		t.Fatalf("worktree: %v", err)
	}
	if _, err := w.Add(rel); err != nil {
		t.Fatalf("add %s: %v", rel, err)
	}
	hash, err := w.Commit(message, &git.CommitOptions{
		Author: &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()},
	})
	if err != nil {
		t.Fatalf("commit %s: %v", message, err)
	}
	return hash
}

func TestRunRecursivelyMaterializesComposedBundlesAndRepositories(t *testing.T) {
	pkgSrc := t.TempDir()
	pkgRepo := initRepo(t, pkgSrc)
	pkgFirst := commitPath(t, pkgRepo, pkgSrc, "file.txt", "pkg one\n", "pkg one")

	childSrc := t.TempDir()
	childRepo := initRepo(t, childSrc)
	childBundle := "schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  alpine:\n    build_platform: linux/amd64\n    family: alpine\n    base_image: img\nrepositories:\n  pkgs:\n    type: git\n    url: \"" + pkgSrc + "\"\n    ref: HEAD\n    packages:\n      - name: app\n"
	childFirst := commitPath(t, childRepo, childSrc, "bundle.yaml", childBundle, "child bundle")
	_ = childFirst

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bundle.yaml"),
		"schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  alpine:\n    build_platform: linux/amd64\n    family: alpine\n    base_image: img\nrepositories: {}\nbundles:\n  child:\n    type: git\n    url: \""+childSrc+"\"\n    ref: HEAD\n    packages:\n      - name: app\n        local_name: child-app\n")

	if err := Run(root, false, strings.NewReader(""), io.Discard); err != nil {
		t.Fatalf("initial recursive init: %v", err)
	}
	lock := readLock(t, root)
	childLock, ok := lock.Bundles["child"]
	if !ok || childLock.Commit == "" || childLock.Source != childSrc {
		t.Fatalf("child bundle lock = %#v", childLock)
	}
	if got := childLock.Repositories["pkgs"].Commit; got != pkgFirst.String() {
		t.Fatalf("nested repo lock = %s, want %s", got, pkgFirst.String())
	}
	childCheckout := filepath.Join(root, ".klepkg", "repos", ".klepkg", "bundles", "child", "root")
	if _, err := os.Stat(filepath.Join(childCheckout, "bundle.yaml")); err != nil {
		t.Fatalf("child checkout missing: %v", err)
	}
	nestedRepo := filepath.Join(root, ".klepkg", "repos", ".klepkg", "bundles", "child", "repos", "pkgs")
	got, err := os.ReadFile(filepath.Join(nestedRepo, "file.txt"))
	if err != nil || string(got) != "pkg one\n" {
		t.Fatalf("nested checkout = %q, %v", got, err)
	}

	pkgSecond := commitPath(t, pkgRepo, pkgSrc, "file.txt", "pkg two\n", "pkg two")
	if err := Run(root, false, strings.NewReader(""), io.Discard); err != nil {
		t.Fatalf("locked recursive init: %v", err)
	}
	if got := readLock(t, root).Bundles["child"].Repositories["pkgs"].Commit; got != pkgFirst.String() {
		t.Fatalf("locked init followed moved nested ref: %s", got)
	}
	if err := Run(root, true, strings.NewReader(""), io.Discard); err != nil {
		t.Fatalf("recursive update: %v", err)
	}
	if got := readLock(t, root).Bundles["child"].Repositories["pkgs"].Commit; got != pkgSecond.String() {
		t.Fatalf("update did not refresh nested repo: %s, want %s", got, pkgSecond.String())
	}
	got, err = os.ReadFile(filepath.Join(nestedRepo, "file.txt"))
	if err != nil || string(got) != "pkg two\n" {
		t.Fatalf("updated nested checkout = %q, %v", got, err)
	}
}

func TestRunRejectsComposedBundleCycle(t *testing.T) {
	aSrc := t.TempDir()
	bSrc := t.TempDir()
	aRepo := initRepo(t, aSrc)
	bRepo := initRepo(t, bSrc)
	commitPath(t, aRepo, aSrc, "bundle.yaml", "schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  env:\n    build_platform: linux/amd64\n    family: debian\n    base_image: img\nrepositories: {}\nbundles:\n  b:\n    type: git\n    url: \""+bSrc+"\"\n    ref: HEAD\n    packages:\n      - name: lib\n", "a")
	commitPath(t, bRepo, bSrc, "bundle.yaml", "schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  env:\n    build_platform: linux/amd64\n    family: debian\n    base_image: img\nrepositories: {}\nbundles:\n  a:\n    type: git\n    url: \""+aSrc+"\"\n    ref: HEAD\n    packages:\n      - name: lib\n", "b")

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bundle.yaml"),
		"schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  env:\n    build_platform: linux/amd64\n    family: debian\n    base_image: img\nrepositories: {}\nbundles:\n  a:\n    type: git\n    url: \""+aSrc+"\"\n    ref: HEAD\n    packages:\n      - name: lib\n")
	if err := Run(root, false, strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected composition cycle error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "repositories.lock")); !os.IsNotExist(err) {
		t.Fatalf("cycle failure should not write a lock, stat error = %v", err)
	}
}

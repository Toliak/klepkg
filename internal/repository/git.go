package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/toliak/klepkg/internal/model"
)

var (
	commitPattern = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	credentialURL = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s]+@`)
)

// Materialize makes a git repository available under <root>/.packages/<name>
// and checks out the requested or locked revision. When useLock is set the
// locked commit is authoritative and a moved ref is not followed.
func Materialize(ctx context.Context, root, name string, repo model.Repository, locked model.LockedRepository, useLock bool) (model.LockedRepository, error) {
	dir, err := PackageDir(root, name)
	if err != nil {
		return model.LockedRepository{}, err
	}
	url := repo.URL
	ref := normalizeRef(repo.Ref)
	if err := validateRef(ref); err != nil {
		return model.LockedRepository{}, err
	}

	if err := ensureClone(ctx, dir, url); err != nil {
		return model.LockedRepository{}, err
	}

	if useLock {
		commit := strings.ToLower(strings.TrimSpace(locked.Commit))
		if !commitPattern.MatchString(commit) {
			return model.LockedRepository{}, fmt.Errorf("lock entry has invalid commit %q", locked.Commit)
		}
		if !hasCommit(ctx, dir, url, commit) {
			if err := fetch(ctx, dir, url); err != nil {
				return model.LockedRepository{}, err
			}
			if !hasCommit(ctx, dir, url, commit) {
				if err := fetchCommit(ctx, dir, url, commit); err != nil || !hasCommit(ctx, dir, url, commit) {
					return model.LockedRepository{}, fmt.Errorf("locked commit %s is not available", commit)
				}
			}
		}
		if err := checkout(ctx, dir, url, commit); err != nil {
			return model.LockedRepository{}, err
		}
		entry := locked
		if entry.Source == "" {
			entry.Source = url
		}
		if entry.Ref == "" {
			entry.Ref = ref
		}
		entry.Commit = commit
		return entry, nil
	}

	if err := fetch(ctx, dir, url); err != nil {
		return model.LockedRepository{}, err
	}
	if ref == "HEAD" {
		_ = setOriginHead(ctx, dir, url)
	}
	commit, err := resolveRef(ctx, dir, url, ref)
	if err != nil {
		return model.LockedRepository{}, err
	}
	if err := checkout(ctx, dir, url, commit); err != nil {
		return model.LockedRepository{}, err
	}
	return model.LockedRepository{Source: url, Ref: ref, Commit: commit}, nil
}

func ensureClone(ctx context.Context, dir, url string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(dir), err)
		}
		if _, err := run(ctx, "", url, "clone", "--no-checkout", "--", url, dir); err != nil {
			_ = os.RemoveAll(dir)
			return fmt.Errorf("clone repository: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; refusing to use it as a repository", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s exists but is not a directory", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return fmt.Errorf("%s exists but is not a git repository", dir)
	}

	remote, err := run(ctx, dir, url, "remote", "get-url", "origin")
	if err != nil {
		if _, err := run(ctx, dir, url, "remote", "add", "origin", url); err != nil {
			return fmt.Errorf("add origin: %w", err)
		}
		return nil
	}
	if strings.TrimSpace(remote) != url {
		if _, err := run(ctx, dir, url, "remote", "set-url", "origin", url); err != nil {
			return fmt.Errorf("update origin: %w", err)
		}
	}
	return nil
}

func fetch(ctx context.Context, dir, url string) error {
	if _, err := run(ctx, dir, url, "fetch", "--force", "--prune", "--tags", "origin"); err != nil {
		return fmt.Errorf("fetch repository: %w", err)
	}
	return nil
}

func fetchCommit(ctx context.Context, dir, url, commit string) error {
	_, err := run(ctx, dir, url, "fetch", "origin", commit)
	return err
}

func setOriginHead(ctx context.Context, dir, url string) error {
	_, err := run(ctx, dir, url, "remote", "set-head", "origin", "--auto")
	return err
}

func hasCommit(ctx context.Context, dir, url, commit string) bool {
	_, err := run(ctx, dir, url, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

func headCommit(ctx context.Context, dir, url string) (string, error) {
	out, err := run(ctx, dir, url, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.ToLower(strings.TrimSpace(out)), nil
}

func checkout(ctx context.Context, dir, url, commit string) error {
	head, err := headCommit(ctx, dir, url)
	if err == nil && strings.EqualFold(head, commit) {
		return nil
	}
	if _, err := run(ctx, dir, url, "checkout", "--detach", "--force", commit); err != nil {
		return fmt.Errorf("checkout %s: %w", commit, err)
	}
	head, err = headCommit(ctx, dir, url)
	if err != nil {
		return err
	}
	if !strings.EqualFold(head, commit) {
		return fmt.Errorf("HEAD %q does not match expected commit %q", head, commit)
	}
	return nil
}

func resolveRef(ctx context.Context, dir, url, ref string) (string, error) {
	var candidates []string
	if ref == "HEAD" {
		candidates = []string{
			"refs/remotes/origin/HEAD^{commit}",
			"HEAD^{commit}",
			"FETCH_HEAD^{commit}",
		}
	} else {
		candidates = []string{
			"refs/remotes/origin/" + ref + "^{commit}",
			"refs/tags/" + ref + "^{commit}",
			ref + "^{commit}",
			"FETCH_HEAD^{commit}",
		}
	}
	for _, candidate := range candidates {
		out, err := run(ctx, dir, url, "rev-parse", "--verify", "--quiet", candidate)
		if err != nil {
			continue
		}
		commit := strings.ToLower(strings.TrimSpace(out))
		if commitPattern.MatchString(commit) {
			return commit, nil
		}
	}
	return "", fmt.Errorf("cannot resolve ref %q to a commit", ref)
}

func run(ctx context.Context, dir, secret string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		msg := redact(strings.TrimSpace(stderr.String()), secret)
		if msg == "" {
			return stdout.String(), fmt.Errorf("git %s: %w", gitOp(args), err)
		}
		return stdout.String(), fmt.Errorf("git %s: %w: %s", gitOp(args), err, msg)
	}
	return stdout.String(), nil
}

func gitOp(args []string) string {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			return arg
		}
	}
	return "?"
}

func redact(text, secret string) string {
	if secret != "" {
		text = strings.ReplaceAll(text, secret, "<redacted>")
	}
	return credentialURL.ReplaceAllString(text, "${1}<redacted>@")
}

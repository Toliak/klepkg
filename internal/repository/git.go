package repository

import (
	"context"
	"errors"
	"fmt"
	urlpkg "net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/client"
	transport "github.com/go-git/go-git/v6/plumbing/transport"
	xhttp "github.com/go-git/go-git/v6/plumbing/transport/http"

	"github.com/toliak/klepkg/internal/model"
)

var (
	commitPattern = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	credentialURL = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s]+@`)
)

// Auth holds HTTP basic authentication credentials for a git source.
// Token authentication uses the same basic-auth transport with the token as
// the password.
type Auth struct {
	Username string
	Password string
}

// IsAuthError reports whether err represents an HTTP authentication or
// authorization failure that may be resolved by supplying credentials.
func IsAuthError(err error) bool {
	return errors.Is(err, transport.ErrAuthenticationRequired) || errors.Is(err, transport.ErrAuthorizationFailed)
}

// Materialize makes a git repository available under <root>/.klepkg/repos/<name>
// and checks out the requested or locked revision. When useLock is set the
// locked commit is authoritative and a moved ref is not followed.
func Materialize(ctx context.Context, root, name string, repo model.Repository, locked model.LockedRepository, useLock bool, auth *Auth) (model.LockedRepository, error) {
	dir, err := PackageDir(root, name)
	if err != nil {
		return model.LockedRepository{}, err
	}
	return MaterializeAt(ctx, dir, repo, locked, useLock, auth)
}

// MaterializeAt materializes a git repository at an explicit workspace
// directory and checks out the requested or locked revision.
func MaterializeAt(ctx context.Context, dir string, repo model.Repository, locked model.LockedRepository, useLock bool, auth *Auth) (entry model.LockedRepository, err error) {
	if auth != nil && auth.Password != "" {
		defer func() {
			if err != nil {
				err = redactError(err, auth.Password)
			}
		}()
	}
	url := repo.URL
	if err := ValidateURL(url); err != nil {
		return model.LockedRepository{}, err
	}
	ref := normalizeRef(repo.Ref)
	if err := validateRef(ref); err != nil {
		return model.LockedRepository{}, err
	}

	if err := ensureClone(ctx, dir, url, auth); err != nil {
		return model.LockedRepository{}, err
	}

	if useLock {
		commit := strings.ToLower(strings.TrimSpace(locked.Commit))
		if !commitPattern.MatchString(commit) {
			return model.LockedRepository{}, fmt.Errorf("lock entry has invalid commit %q", locked.Commit)
		}
		if !hasCommit(ctx, dir, url, commit) {
			if err := fetch(ctx, dir, url, auth); err != nil {
				return model.LockedRepository{}, err
			}
			if !hasCommit(ctx, dir, url, commit) {
				if err := fetchCommit(ctx, dir, url, commit, auth); err != nil || !hasCommit(ctx, dir, url, commit) {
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

	if err := fetch(ctx, dir, url, auth); err != nil {
		return model.LockedRepository{}, err
	}
	if ref == "HEAD" {
		_ = setOriginHead(ctx, dir, url, auth)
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

func ensureClone(ctx context.Context, dir, url string, auth *Auth) error {
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(dir), err)
		}
		if _, err := git.PlainCloneContext(contextOf(ctx), dir, &git.CloneOptions{
			URL:           transportURL(url),
			ClientOptions: clientOptions(auth),
			RemoteName:    git.DefaultRemoteName,
			NoCheckout:    true,
			Tags:          git.AllTags,
		}); err != nil {
			_ = os.RemoveAll(dir)
			return sanitized("clone repository", url, err)
		}
	case err != nil:
		return fmt.Errorf("inspect %s: %w", dir, err)
	case info.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("%s is a symlink; refusing to use it as a repository", dir)
	case !info.IsDir():
		return fmt.Errorf("%s exists but is not a directory", dir)
	default:
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			return fmt.Errorf("%s exists but is not a git repository", dir)
		}
	}
	return ensureOrigin(dir, url)
}

func ensureOrigin(dir, url string) error {
	r, err := git.PlainOpen(dir)
	if err != nil {
		return sanitized("add origin", url, err)
	}
	cfg, err := r.Config()
	if err != nil {
		return sanitized("add origin", url, err)
	}
	remote, ok := cfg.Remotes[git.DefaultRemoteName]
	if !ok {
		if _, err := r.CreateRemote(&config.RemoteConfig{
			Name: git.DefaultRemoteName,
			URLs: []string{url},
		}); err != nil {
			return sanitized("add origin", url, err)
		}
		return nil
	}
	if len(remote.URLs) == 0 || remote.URLs[0] != url {
		remote.URLs = []string{url}
		if err := r.SetConfig(cfg); err != nil {
			return sanitized("update origin", url, err)
		}
	}
	return nil
}

func fetch(ctx context.Context, dir, url string, auth *Auth) error {
	r, err := git.PlainOpen(dir)
	if err != nil {
		return sanitized("fetch repository", url, err)
	}
	err = r.FetchContext(contextOf(ctx), &git.FetchOptions{
		RemoteName:    git.DefaultRemoteName,
		ClientOptions: clientOptions(auth),
		Force:         true,
		Prune:         true,
		Tags:          git.AllTags,
	})
	if errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil
	}
	if err != nil {
		return sanitized("fetch repository", url, err)
	}
	return nil
}

func fetchCommit(ctx context.Context, dir, url, commit string, auth *Auth) error {
	r, err := git.PlainOpen(dir)
	if err != nil {
		return sanitized("fetch commit", url, err)
	}
	if len(commit) == 40 || len(commit) == 64 {
		err := r.FetchContext(contextOf(ctx), &git.FetchOptions{
			RemoteName:    git.DefaultRemoteName,
			ClientOptions: clientOptions(auth),
			RefSpecs:      []config.RefSpec{config.RefSpec("+" + commit + ":refs/klepkg/fetch/" + commit)},
			Force:         true,
			Tags:          git.AllTags,
		})
		if err == nil || errors.Is(err, git.NoErrAlreadyUpToDate) {
			return nil
		}
	}
	return fetch(ctx, dir, url, auth)
}

func setOriginHead(ctx context.Context, dir, url string, auth *Auth) error {
	r, err := git.PlainOpen(dir)
	if err != nil {
		return sanitized("set origin HEAD", url, err)
	}
	remote, err := r.Remote(git.DefaultRemoteName)
	if err != nil {
		return sanitized("set origin HEAD", url, err)
	}
	refs, err := remote.ListContext(contextOf(ctx), &git.ListOptions{ClientOptions: clientOptions(auth)})
	if err != nil {
		return sanitized("set origin HEAD", url, err)
	}

	var head plumbing.Hash
	for _, ref := range refs {
		if ref.Name() != plumbing.HEAD {
			continue
		}
		if ref.Type() == plumbing.SymbolicReference {
			for _, candidate := range refs {
				if candidate.Name() == ref.Target() {
					head = candidate.Hash()
					break
				}
			}
		} else {
			head = ref.Hash()
		}
		break
	}
	if head.IsZero() {
		return fmt.Errorf("origin HEAD is not advertised")
	}
	for _, ref := range refs {
		if !ref.Name().IsBranch() || !ref.Hash().Equal(head) {
			continue
		}
		branch := strings.TrimPrefix(string(ref.Name()), "refs/heads/")
		name := plumbing.NewRemoteReferenceName(git.DefaultRemoteName, branch)
		err := r.Storer.SetReference(plumbing.NewSymbolicReference(
			plumbing.NewRemoteHEADReferenceName(git.DefaultRemoteName), name,
		))
		if err != nil {
			return sanitized("set origin HEAD", url, err)
		}
		return nil
	}
	return fmt.Errorf("origin HEAD does not match a branch")
}

func hasCommit(ctx context.Context, dir, url, commit string) bool {
	_, err := resolveCommit(ctx, dir, url, commit)
	return err == nil
}

func resolveCommit(ctx context.Context, dir, url, commit string) (*plumbing.Hash, error) {
	r, err := git.PlainOpen(dir)
	if err != nil {
		return nil, err
	}
	return r.ResolveRevision(plumbing.Revision(commit + "^{commit}"))
}

func headCommit(ctx context.Context, dir, url string) (string, error) {
	r, err := git.PlainOpen(dir)
	if err != nil {
		return "", sanitized("resolve HEAD", url, err)
	}
	ref, err := r.Head()
	if err != nil {
		return "", sanitized("resolve HEAD", url, err)
	}
	return strings.ToLower(ref.Hash().String()), nil
}

func checkout(ctx context.Context, dir, url, commit string) error {
	op := fmt.Sprintf("checkout %s", commit)
	hash, err := resolveCommit(ctx, dir, url, commit)
	if err != nil {
		return sanitized(op, url, err)
	}
	r, err := git.PlainOpen(dir)
	if err != nil {
		return sanitized(op, url, err)
	}
	w, err := r.Worktree()
	if err != nil {
		return sanitized(op, url, err)
	}
	if err := w.Checkout(&git.CheckoutOptions{Hash: *hash, Force: true}); err != nil {
		return sanitized(op, url, err)
	}
	head, err := headCommit(ctx, dir, url)
	if err != nil {
		return err
	}
	if !strings.EqualFold(head, hash.String()) && !strings.EqualFold(head, commit) {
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
	r, err := git.PlainOpen(dir)
	if err != nil {
		return "", sanitized(fmt.Sprintf("cannot resolve ref %q", ref), url, err)
	}
	for _, candidate := range candidates {
		hash, err := r.ResolveRevision(plumbing.Revision(candidate))
		if err != nil {
			continue
		}
		commit := strings.ToLower(hash.String())
		if commitPattern.MatchString(commit) {
			return commit, nil
		}
	}
	return "", fmt.Errorf("cannot resolve ref %q to a commit", ref)
}

func contextOf(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func transportURL(url string) string {
	if !filepath.IsAbs(url) {
		return url
	}
	return (&urlpkg.URL{Scheme: "file", Path: filepath.ToSlash(url)}).String()
}

func clientOptions(auth *Auth) []client.Option {
	if auth == nil {
		return nil
	}
	return []client.Option{
		client.WithHTTPAuth(&xhttp.BasicAuth{Username: auth.Username, Password: auth.Password}),
	}
}

type redactedError struct {
	message string
	cause   error
}

func (e *redactedError) Error() string { return e.message }
func (e *redactedError) Unwrap() error { return e.cause }

func redactError(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	return &redactedError{message: redact(err.Error(), secret), cause: err}
}

func sanitized(op, url string, err error) error {
	return &redactedError{message: fmt.Sprintf("%s: %s", op, redact(err.Error(), url)), cause: err}
}

func redact(text, secret string) string {
	if secret != "" {
		text = strings.ReplaceAll(text, secret, "<redacted>")
	}
	return credentialURL.ReplaceAllString(text, "${1}<redacted>@")
}

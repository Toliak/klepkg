package initpkg

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/repository"
)

// Run materializes the repositories declared in <root>/bundle.yaml, including
// those of composed child bundles, and writes the resulting recursive
// <root>/repositories.lock. When update is false, commits recorded in an
// existing lock are honored and moved refs are not followed.
func Run(root string, update bool, in io.Reader, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	if in == nil {
		in = strings.NewReader("")
	}

	topRoot := filepath.Clean(root)
	decl, err := loader.LoadDeclarative(topRoot)
	if err != nil {
		return err
	}
	lock, haveLock, err := repository.LoadLock(topRoot)
	if err != nil {
		return err
	}

	state := &initState{
		topRoot:  topRoot,
		update:   update,
		reader:   bufio.NewReader(in),
		out:      out,
		ctx:      context.Background(),
		stack:    map[string]bool{},
		haveLock: haveLock && !update,
	}
	var oldRepos map[string]model.LockedRepository
	var oldBundles map[string]model.LockedBundle
	if state.haveLock {
		oldRepos = lock.Repositories
		oldBundles = lock.Bundles
	}
	identity, err := localIdentity(topRoot)
	if err != nil {
		return err
	}
	repos, bundles, err := state.initScope(topRoot, nil, &decl.Config, oldRepos, oldBundles, identity)
	if err != nil {
		return err
	}
	next := model.LockFile{
		Schema:       model.SchemaVersion,
		Repositories: repos,
		Bundles:      bundles,
	}
	if err := repository.WriteLock(topRoot, next); err != nil {
		return err
	}
	fmt.Fprintln(out, "wrote repositories.lock")
	return nil
}

type initState struct {
	topRoot  string
	update   bool
	reader   *bufio.Reader
	out      io.Writer
	ctx      context.Context
	stack    map[string]bool
	haveLock bool
}

func (s *initState) initScope(scopeRoot string, aliases []string, config *model.Bundle, oldRepos map[string]model.LockedRepository, oldBundles map[string]model.LockedBundle, identity string) (map[string]model.LockedRepository, map[string]model.LockedBundle, error) {
	if s.stack[identity] {
		return nil, nil, fmt.Errorf("%s: bundle composition cycle detected at bundle %q", filepath.Join(scopeRoot, loader.BundleFileName), strings.Join(aliases, "/"))
	}
	s.stack[identity] = true
	defer delete(s.stack, identity)

	bundlePath := filepath.Join(scopeRoot, loader.BundleFileName)
	nextRepos := map[string]model.LockedRepository{}
	nextBundles := map[string]model.LockedBundle{}

	repoNames := make([]string, 0, len(config.Repositories))
	for name := range config.Repositories {
		repoNames = append(repoNames, name)
	}
	sort.Strings(repoNames)
	for _, name := range repoNames {
		repo := config.Repositories[name]
		switch repo.Type {
		case repository.TypeLocal:
			if _, err := repository.ResolveLocal(scopeRoot, repo.Path); err != nil {
				return nil, nil, fmt.Errorf("%s: repository %q: %w", bundlePath, name, err)
			}
			fmt.Fprintf(s.out, "repository %s: local %s\n", name, repo.Path)
		case repository.TypeGit:
			var existing model.LockedRepository
			useLock := false
			if s.haveLock {
				if entry, ok := oldRepos[name]; ok {
					existing = entry
					useLock = true
				}
			}
			var dir string
			var err error
			if len(aliases) == 0 {
				dir, err = repository.PackageDir(s.topRoot, name)
			} else {
				dir, err = repository.NestedRepoDir(s.topRoot, aliases, name)
			}
			if err != nil {
				return nil, nil, fmt.Errorf("%s: repository %q: %w", bundlePath, name, err)
			}
			entry, err := s.materializeGit(fmt.Sprintf("repository %q", name), dir, repo, existing, useLock)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: repository %q: %w", bundlePath, name, err)
			}
			nextRepos[name] = entry
			fmt.Fprintf(s.out, "repository %s: git %s\n", name, entry.Commit)
		default:
			return nil, nil, fmt.Errorf("%s: repository %q: unsupported type %q", bundlePath, name, repo.Type)
		}
	}

	bundleNames := make([]string, 0, len(config.Bundles))
	for name := range config.Bundles {
		bundleNames = append(bundleNames, name)
	}
	sort.Strings(bundleNames)
	for _, name := range bundleNames {
		ref := config.Bundles[name]
		childAliases := append(append([]string(nil), aliases...), name)
		childBundlePath := filepath.Join(scopeRoot, loader.BundleFileName)
		var existingEntry model.LockedBundle
		entryExists := false
		if s.haveLock {
			if entry, ok := oldBundles[name]; ok {
				existingEntry = entry
				entryExists = true
			}
		}
		var childRoot string
		var entry model.LockedBundle
		switch ref.Type {
		case repository.TypeLocal:
			dir, err := repository.ResolveLocal(scopeRoot, ref.Path)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: bundle %q: %w", childBundlePath, name, err)
			}
			childRoot = dir
			childIdentity, err := localIdentity(childRoot)
			if err != nil {
				return nil, nil, err
			}
			if s.stack[childIdentity] {
				return nil, nil, fmt.Errorf("%s: bundle %q: bundle composition cycle detected", childBundlePath, name)
			}
			decl, err := loader.LoadDeclarative(childRoot)
			if err != nil {
				return nil, nil, err
			}
			repos, bundles, err := s.initScope(childRoot, childAliases, &decl.Config, existingEntry.Repositories, existingEntry.Bundles, childIdentity)
			if err != nil {
				return nil, nil, err
			}
			entry = model.LockedBundle{Repositories: repos, Bundles: bundles}
			fmt.Fprintf(s.out, "bundle %s: local %s\n", name, ref.Path)
		case repository.TypeGit:
			dir, err := repository.NestedBundleRoot(s.topRoot, childAliases)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: bundle %q: %w", childBundlePath, name, err)
			}
			preIdentity := "git-src:" + ref.URL + "@" + repository.NormalizeRef(ref.Ref)
			if s.stack[preIdentity] {
				return nil, nil, fmt.Errorf("%s: bundle %q: bundle composition cycle detected", childBundlePath, name)
			}
			repo := model.Repository{Type: repository.TypeGit, URL: ref.URL, Ref: ref.Ref}
			locked := model.LockedRepository{Source: existingEntry.Source, Ref: existingEntry.Ref, Commit: existingEntry.Commit}
			materialized, err := s.materializeGit(fmt.Sprintf("bundle %q", name), dir, repo, locked, entryExists)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: bundle %q: %w", childBundlePath, name, err)
			}
			childRoot = dir
			childIdentity := "git:" + materialized.Source + "@" + strings.ToLower(materialized.Commit)
			s.stack[preIdentity] = true
			defer delete(s.stack, preIdentity)
			if s.stack[childIdentity] {
				return nil, nil, fmt.Errorf("%s: bundle %q: bundle composition cycle detected", childBundlePath, name)
			}
			decl, err := loader.LoadDeclarative(childRoot)
			if err != nil {
				return nil, nil, err
			}
			repos, bundles, err := s.initScope(childRoot, childAliases, &decl.Config, existingEntry.Repositories, existingEntry.Bundles, childIdentity)
			if err != nil {
				return nil, nil, err
			}
			entry = model.LockedBundle{
				Source:       materialized.Source,
				Ref:          materialized.Ref,
				Commit:       materialized.Commit,
				Repositories: repos,
				Bundles:      bundles,
			}
			fmt.Fprintf(s.out, "bundle %s: git %s\n", name, materialized.Commit)
		default:
			return nil, nil, fmt.Errorf("%s: bundle %q: unsupported type %q", childBundlePath, name, ref.Type)
		}
		if entry.Source != "" || entry.Commit != "" || len(entry.Repositories) > 0 || len(entry.Bundles) > 0 {
			nextBundles[name] = entry
		}
	}
	return nextRepos, nextBundles, nil
}

func localIdentity(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve bundle root %s: %w", root, err)
	}
	return "local:" + real, nil
}

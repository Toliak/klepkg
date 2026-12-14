package initpkg

import (
	"context"
	"fmt"
	"io"
	"sort"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/repository"
)

// Run materializes the repositories declared in <root>/repositories.yaml and
// writes the resulting <root>/repositories.lock. When update is false, commits
// recorded in an existing lock are honored and moved refs are not followed.
func Run(root string, update bool, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}

	repos, err := repository.Load(root)
	if err != nil {
		return err
	}
	lock, haveLock, err := repository.LoadLock(root)
	if err != nil {
		return err
	}

	names := make([]string, 0, len(repos.Repositories))
	for name := range repos.Repositories {
		names = append(names, name)
	}
	sort.Strings(names)

	ctx := context.Background()
	next := model.LockFile{
		Schema:       model.SchemaVersion,
		Repositories: make(map[string]model.LockedRepository),
	}

	for _, name := range names {
		repo := repos.Repositories[name]
		switch repo.Type {
		case repository.TypeLocal:
			if _, err := repository.ResolveLocal(root, repo.Path); err != nil {
				return fmt.Errorf("repository %q: %w", name, err)
			}
			fmt.Fprintf(out, "repository %s: local %s\n", name, repo.Path)
		case repository.TypeGit:
			locked, useLock := model.LockedRepository{}, false
			if haveLock && !update {
				if entry, ok := lock.Repositories[name]; ok {
					locked, useLock = entry, true
				}
			}
			entry, err := repository.Materialize(ctx, root, name, repo, locked, useLock)
			if err != nil {
				return fmt.Errorf("repository %q: %w", name, err)
			}
			next.Repositories[name] = entry
			fmt.Fprintf(out, "repository %s: git %s\n", name, entry.Commit)
		default:
			return fmt.Errorf("repository %q: unsupported type %q", name, repo.Type)
		}
	}

	if err := repository.WriteLock(root, next); err != nil {
		return err
	}
	fmt.Fprintln(out, "wrote repositories.lock")
	return nil
}

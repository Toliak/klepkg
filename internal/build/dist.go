package build

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/toliak/klepkg/internal/layout"
	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/model"
)

func (e Executor) Dist(plan *model.Plan, opts Options) error {
	prepared, err := preparePlan(plan)
	if err != nil {
		return err
	}
	sel, err := selectDist(prepared, opts)
	if err != nil {
		return err
	}
	jobs := opts.Jobs
	if jobs < 0 {
		return fmt.Errorf("--jobs must not be negative")
	}
	if jobs == 0 {
		jobs = runtime.NumCPU()
	}
	return e.distAfterBuild(prepared, sel, jobs)
}

func (e Executor) distAfterBuild(prepared *preparedPlan, sel *selection, jobs int) error {
	if len(sel.Nodes) > 0 {
		if err := e.runNodes(prepared, sel, jobs); err != nil {
			return err
		}
	}
	dest := resolvePath(prepared.Plan.Root, prepared.Plan.DistDir)
	if err := validateDistDestination(dest); err != nil {
		return err
	}
	old := dest + ".old"
	if _, err := os.Lstat(old); err == nil {
		return fmt.Errorf("stale dist backup exists: %s", old)
	} else if !os.IsNotExist(err) {
		return err
	}
	tmp := dest + ".tmp"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tmp)
			if _, err := os.Stat(old); err == nil {
				if _, pubErr := os.Stat(dest); os.IsNotExist(pubErr) {
					_ = os.Rename(old, dest)
				} else {
					_ = os.RemoveAll(old)
				}
			}
		}
	}()
	for _, nd := range sel.Roots {
		if !nd.Node.Exported {
			continue
		}
		for _, export := range nd.Exports {
			info, statErr := os.Stat(export.Source)
			if statErr != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("missing export artifact: %s", export.Source)
			}
			destPath := filepath.Join(tmp, export.Name)
			if _, statErr := os.Lstat(destPath); statErr == nil {
				return fmt.Errorf("duplicate export filename: %s", export.Name)
			}
			if err := copyFile(export.Source, destPath, info.Mode().Perm()); err != nil {
				return err
			}
		}
	}
	if err := e.exportOCI(sel.Roots); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(dest); err == nil {
		if err := os.Rename(dest, old); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		if _, oldErr := os.Stat(old); oldErr == nil {
			_ = os.Rename(old, dest)
		}
		return err
	}
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func validateDistDestination(dest string) error {
	if dest == "" || dest == "." || dest == ".." || filepath.IsAbs(dest) && dest == string(filepath.Separator) {
		return fmt.Errorf("invalid dist destination: %s", dest)
	}
	return nil
}

func Clean(root string) error {
	if root == "" {
		root = "."
	}
	b, err := loader.LoadDeclarative(root)
	if err != nil {
		return err
	}
	dirs := []string{
		b.Config.Paths.Build,
		b.Config.Paths.Out,
		b.Config.Paths.Dist,
	}
	for i, dir := range dirs {
		if dir == "" {
			switch i {
			case 0:
				dir = layout.DefaultBuildDir
			case 1:
				dir = layout.DefaultOutDir
			case 2:
				dir = layout.DefaultDistDir
			}
		}
		if err := os.RemoveAll(resolvePath(root, dir)); err != nil {
			return fmt.Errorf("clean %s: %w", dir, err)
		}
	}
	if err := os.RemoveAll(layout.GeneratedDir(root)); err != nil {
		return fmt.Errorf("clean generated files: %w", err)
	}
	return nil
}

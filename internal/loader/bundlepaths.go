package loader

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/toliak/klepkg/internal/layout"
	"github.com/toliak/klepkg/internal/model"
)

func applyBundlePathDefaults(paths *model.BundlePaths) {
	if paths.Build == "" {
		paths.Build = layout.DefaultBuildDir
	}
	if paths.Out == "" {
		paths.Out = layout.DefaultOutDir
	}
	if paths.Dist == "" {
		paths.Dist = layout.DefaultDistDir
	}
}

func validateBundlePaths(root string, cfg *model.Bundle, bundlePath string) error {
	applyBundlePathDefaults(&cfg.Paths)
	build := cfg.Paths.Build
	out := cfg.Paths.Out
	dist := cfg.Paths.Dist

	for _, field := range []struct {
		name  string
		value string
	}{
		{"paths.build", build},
		{"paths.out", out},
		{"paths.dist", dist},
	} {
		if err := validateBundlePathValue(root, bundlePath, field.name, field.value); err != nil {
			return err
		}
	}

	pathValues := []struct {
		name  string
		value string
	}{
		{"paths.build", build},
		{"paths.out", out},
		{"paths.dist", dist},
	}
	for i := 0; i < len(pathValues); i++ {
		for j := i + 1; j < len(pathValues); j++ {
			if pathsOverlap(pathValues[i].value, pathValues[j].value) {
				return fmt.Errorf("%s: %s %q and %s %q must be distinct and non-overlapping", bundlePath, pathValues[i].name, pathValues[i].value, pathValues[j].name, pathValues[j].value)
			}
		}
	}

	reserved := []string{
		layout.StateDir,
		BundleFileName,
		BundleConfigFileName,
		LockFileName,
		"klepkgw",
		"klepkgw.conf",
		"packages",
		"bundles",
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{"paths.build", build},
		{"paths.out", out},
		{"paths.dist", dist},
	} {
		for _, name := range reserved {
			if pathConflictsWith(field.value, name) {
				return fmt.Errorf("%s: %s %q conflicts with reserved bundle path %q", bundlePath, field.name, field.value, name)
			}
		}
	}

	inputs := bundleInputPaths(cfg)
	for _, field := range []struct {
		name  string
		value string
	}{
		{"paths.build", build},
		{"paths.out", out},
		{"paths.dist", dist},
	} {
		for _, input := range inputs {
			if pathsOverlap(field.value, input) {
				return fmt.Errorf("%s: %s %q overlaps configured bundle input path %q", bundlePath, field.name, field.value, input)
			}
		}
	}
	return nil
}

func validateBundlePathValue(root, bundlePath, field, rel string) error {
	if rel == "" {
		return fmt.Errorf("%s: %s must not be empty", bundlePath, field)
	}
	if strings.Contains(rel, `\`) {
		return fmt.Errorf("%s: %s %q must use '/' separators", bundlePath, field, rel)
	}
	if strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) {
		return fmt.Errorf("%s: %s %q must be relative to the bundle root", bundlePath, field, rel)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") || strings.HasSuffix(rel, "/..") {
		return fmt.Errorf("%s: %s %q escapes the bundle root", bundlePath, field, rel)
	}
	if strings.Contains(rel, "//") || strings.HasSuffix(rel, "/") {
		return fmt.Errorf("%s: %s %q has invalid slash placement", bundlePath, field, rel)
	}
	for _, segment := range strings.Split(rel, "/") {
		if !ValidName(segment) {
			return fmt.Errorf("%s: %s %q contains unsafe path segment %q", bundlePath, field, rel, segment)
		}
	}

	cur := root
	parts := strings.Split(rel, "/")
	for i, segment := range parts {
		cur = filepath.Join(cur, segment)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %s %q: %w", bundlePath, field, rel, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: %s %q escapes the bundle root via a symlink", bundlePath, field, rel)
		}
		if !info.IsDir() {
			return fmt.Errorf("%s: %s %q conflicts with non-directory path component %q", bundlePath, field, rel, strings.Join(parts[:i+1], "/"))
		}
	}
	return nil
}

func bundleInputPaths(cfg *model.Bundle) []string {
	var inputs []string
	add := func(rel string) {
		if rel == "" || filepath.IsAbs(rel) {
			return
		}
		clean := filepath.ToSlash(filepath.Clean(rel))
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return
		}
		inputs = append(inputs, clean)
	}
	for _, repo := range cfg.Repositories {
		if repo.Type == "local" {
			add(repo.Path)
		}
	}
	for _, ref := range cfg.Bundles {
		if ref.Type == "local" {
			add(ref.Path)
		}
	}
	return inputs
}

func pathsOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func pathConflictsWith(rel, reserved string) bool {
	return rel == reserved || strings.HasPrefix(rel, reserved+"/") || strings.HasPrefix(reserved, rel+"/")
}

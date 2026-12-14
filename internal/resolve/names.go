package resolve

import (
	"fmt"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/loader"
)

type packageRef struct {
	Repository string
	Package    string
}

func (r packageRef) String() string {
	return r.Repository + ":" + r.Package
}

func parsePackageRef(s string) (packageRef, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return packageRef{}, fmt.Errorf("empty package reference")
	}
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return packageRef{}, fmt.Errorf("package reference %q must be repository:package", s)
	}
	repo, pkg := parts[0], parts[1]
	if !loader.ValidName(repo) {
		return packageRef{}, fmt.Errorf("package reference %q has invalid repository name", s)
	}
	if !loader.ValidName(pkg) {
		return packageRef{}, fmt.Errorf("package reference %q has invalid package name", s)
	}
	return packageRef{Repository: repo, Package: pkg}, nil
}

// resolveBareName resolves a bare package name against the selected packages.
// It prefers the referencing repository, then falls back only when exactly one
// selected repository provides the name.
func resolveBareName(name, currentRepo string, selected map[string]map[string]bool) (packageRef, error) {
	if pkgs, ok := selected[currentRepo]; ok && pkgs[name] {
		return packageRef{Repository: currentRepo, Package: name}, nil
	}
	var matches []string
	for repo, pkgs := range selected {
		if pkgs[name] {
			matches = append(matches, repo)
		}
	}
	sort.Strings(matches)
	switch len(matches) {
	case 0:
		return packageRef{}, fmt.Errorf("dependency package %q is not among the selected packages", name)
	case 1:
		return packageRef{Repository: matches[0], Package: name}, nil
	default:
		return packageRef{}, fmt.Errorf("dependency package %q is ambiguous across repositories %s", name, strings.Join(matches, ", "))
	}
}

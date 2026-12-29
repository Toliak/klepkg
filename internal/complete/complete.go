package complete

import (
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/loader"
)

const (
	KindPackage     = "package"
	KindTarget      = "target"
	KindEnvironment = "environment"
)

func Values(root, kind string) []string {
	switch kind {
	case KindPackage:
		return packageNames(root)
	case KindTarget:
		return targetNames(root)
	case KindEnvironment:
		return environmentNames(root)
	default:
		return nil
	}
}

func packageNames(root string) []string {
	bundle, err := loader.LoadMetadata(root)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(bundle.Composition.Packages))
	for name := range bundle.Composition.Packages {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func environmentNames(root string) []string {
	_, environments := targetAndEnvironmentNames(root)
	return environments
}

func targetNames(root string) []string {
	targets, _ := targetAndEnvironmentNames(root)
	return targets
}

func targetAndEnvironmentNames(root string) ([]string, []string) {
	bundle, err := loader.LoadMetadata(root)
	if err != nil {
		return nil, nil
	}
	targetSet := map[string]struct{}{}
	environmentSet := map[string]struct{}{}
	for _, pkg := range bundle.Composition.Packages {
		info, err := loader.LoadPackageInfo(pkg.Dir, pkg.Package)
		if err != nil {
			return nil, nil
		}
		var allowed map[string]bool
		if pkg.AllowedEnvironments != nil {
			allowed = make(map[string]bool, len(pkg.AllowedEnvironments))
			for _, name := range pkg.AllowedEnvironments {
				allowed[name] = true
			}
		}
		for name, environment := range bundle.Composition.Environments {
			if allowed != nil && !allowed[name] {
				continue
			}
			family := strings.TrimSpace(environment.Family)
			buildPlatform := strings.TrimSpace(environment.BuildPlatform)
			for _, selector := range info.Containerfiles {
				if selector.Family != family || !contains(selector.BuildPlatforms, buildPlatform) {
					continue
				}
				environmentSet[name] = struct{}{}
				for _, target := range selector.ArtifactPlatforms {
					targetSet[target] = struct{}{}
				}
			}
		}
	}
	if len(targetSet) > 0 {
		targetSet["all"] = struct{}{}
	}
	return sortedKeys(targetSet), sortedKeys(environmentSet)
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func sortedKeys(values map[string]struct{}) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

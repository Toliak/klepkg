package resolve

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/model"
)

type resolver struct {
	bundle *loader.Bundle

	selected    map[string]map[string]bool
	packageRefs []packageRef
	infos       map[packageRef]*model.PackageInfo
	args        map[packageRef]*model.ArgFile
	dirs        map[packageRef]string
}

// LoadPlan loads a bundle from root and returns a fully resolved build plan.
func LoadPlan(root string) (*model.Plan, error) {
	b, err := loader.Load(root)
	if err != nil {
		return nil, err
	}
	return BuildPlan(b)
}

// BuildPlan resolves a previously loaded bundle into a build plan.
func BuildPlan(b *loader.Bundle) (*model.Plan, error) {
	r := &resolver{bundle: b}
	return r.build()
}

func (r *resolver) build() (*model.Plan, error) {
	if err := r.collectPackages(); err != nil {
		return nil, err
	}
	if err := r.loadPackages(); err != nil {
		return nil, err
	}
	targets, targetOrder, err := r.validateTargets()
	if err != nil {
		return nil, err
	}
	nodes, err := r.buildNodes(targets, targetOrder)
	if err != nil {
		return nil, err
	}
	if err := r.resolveDependencies(nodes, targetOrder); err != nil {
		return nil, err
	}
	order, err := buildOrder(nodes)
	if err != nil {
		return nil, err
	}
	return &model.Plan{
		DefaultTarget: r.bundle.Config.DefaultTarget,
		Nodes:         nodes,
		Order:         order,
	}, nil
}

func (r *resolver) collectPackages() error {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	if len(r.bundle.Config.Packages) == 0 {
		return fmt.Errorf("%s: packages must not be empty", bundlePath)
	}
	r.selected = map[string]map[string]bool{}
	seenRefs := map[string]bool{}
	seenNames := map[string]string{}
	for _, entry := range r.bundle.Config.Packages {
		ref, err := parsePackageRef(entry)
		if err != nil {
			return fmt.Errorf("%s: %w", bundlePath, err)
		}
		key := ref.String()
		if seenRefs[key] {
			return fmt.Errorf("%s: duplicate selected package %q", bundlePath, entry)
		}
		seenRefs[key] = true
		if prev, ok := seenNames[ref.Package]; ok {
			return fmt.Errorf("%s: packages %q and %q share the short name %q", bundlePath, prev, key, ref.Package)
		}
		seenNames[ref.Package] = key
		if r.selected[ref.Repository] == nil {
			r.selected[ref.Repository] = map[string]bool{}
		}
		r.selected[ref.Repository][ref.Package] = true
		r.packageRefs = append(r.packageRefs, ref)
	}
	sort.Slice(r.packageRefs, func(i, j int) bool {
		return r.packageRefs[i].String() < r.packageRefs[j].String()
	})
	return nil
}

func (r *resolver) loadPackages() error {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	r.infos = make(map[packageRef]*model.PackageInfo, len(r.packageRefs))
	r.args = make(map[packageRef]*model.ArgFile, len(r.packageRefs))
	r.dirs = make(map[packageRef]string, len(r.packageRefs))
	for _, ref := range r.packageRefs {
		repoDir, err := r.bundle.RepositoryPath(ref.Repository)
		if err != nil {
			return fmt.Errorf("%s: selected package %q: %w", bundlePath, ref.String(), err)
		}
		pkgDir := filepath.Join(repoDir, ref.Package)
		info, err := loader.LoadPackageInfo(pkgDir, ref.Package)
		if err != nil {
			return fmt.Errorf("%s: selected package %q: %w", bundlePath, ref.String(), err)
		}
		argFile, err := loader.LoadArgFile(pkgDir)
		if err != nil {
			return fmt.Errorf("%s: selected package %q: %w", bundlePath, ref.String(), err)
		}
		r.infos[ref] = info
		r.args[ref] = argFile
		r.dirs[ref] = pkgDir
	}
	return nil
}

func (r *resolver) validateTargets() (map[string]model.Target, []string, error) {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	targetsPath := filepath.Join(r.bundle.Root, loader.TargetsFileName)
	if len(r.bundle.Config.Targets) == 0 {
		return nil, nil, fmt.Errorf("%s: targets must not be empty", bundlePath)
	}
	targets := make(map[string]model.Target, len(r.bundle.Config.Targets))
	order := make([]string, 0, len(r.bundle.Config.Targets))
	seen := map[string]bool{}
	for _, name := range r.bundle.Config.Targets {
		if !loader.ValidName(name) {
			return nil, nil, fmt.Errorf("%s: invalid target name %q", bundlePath, name)
		}
		if seen[name] {
			return nil, nil, fmt.Errorf("%s: duplicate target %q", bundlePath, name)
		}
		seen[name] = true
		t, ok := r.bundle.Targets.Targets[name]
		if !ok {
			return nil, nil, fmt.Errorf("%s: target %q is not defined", targetsPath, name)
		}
		if strings.TrimSpace(t.Platform) == "" {
			return nil, nil, fmt.Errorf("%s: target %q is missing platform", targetsPath, name)
		}
		baseImage, err := loader.Expand(t.BaseImage, r.bundle.Values)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: target %q base_image: %w", targetsPath, name, err)
		}
		baseImage = strings.TrimSpace(baseImage)
		if baseImage == "" {
			return nil, nil, fmt.Errorf("%s: target %q is missing base_image", targetsPath, name)
		}
		t.BaseImage = baseImage
		targets[name] = t
		order = append(order, name)
	}
	defaultTarget := r.bundle.Config.DefaultTarget
	if defaultTarget == "" {
		return nil, nil, fmt.Errorf("%s: default_target is required", bundlePath)
	}
	if !seen[defaultTarget] {
		if _, ok := r.bundle.Targets.Targets[defaultTarget]; !ok {
			return nil, nil, fmt.Errorf("%s: default_target %q is not defined", targetsPath, defaultTarget)
		}
		return nil, nil, fmt.Errorf("%s: default_target %q is not an enabled target", bundlePath, defaultTarget)
	}
	sort.Strings(order)
	return targets, order, nil
}

func (r *resolver) buildNodes(targets map[string]model.Target, targetOrder []string) (map[string]*model.Node, error) {
	nodes := map[string]*model.Node{}
	for _, target := range targetOrder {
		t := targets[target]
		for _, ref := range r.packageRefs {
			info := r.infos[ref]
			containerfile, err := loader.SelectContainerfile(r.dirs[ref], info, target)
			if err != nil {
				return nil, fmt.Errorf("target %q: %w", target, err)
			}
			args := map[string]string{}
			if af := r.args[ref]; af != nil {
				for name, spec := range af.Args {
					args[name] = spec.Default
				}
			}
			args["BASE_IMAGE"] = t.BaseImage
			id := model.NodeID(ref.Repository, ref.Package, target)
			nodes[id] = &model.Node{
				ID:              id,
				Repository:      ref.Repository,
				Package:         ref.Package,
				PackageVersion:  info.Version,
				PackageRevision: info.Revision,
				PackageDir:      r.dirs[ref],
				Target:          target,
				Platform:        t.Platform,
				BaseImage:       t.BaseImage,
				Containerfile:   containerfile,
				Args:            args,
				Outputs:         copyOutputs(info.Outputs),
			}
		}
	}
	return nodes, nil
}

func (r *resolver) resolveDependencies(nodes map[string]*model.Node, targetOrder []string) error {
	for _, target := range targetOrder {
		for _, ref := range r.packageRefs {
			id := model.NodeID(ref.Repository, ref.Package, target)
			node := nodes[id]
			info := r.infos[ref]
			var refs []model.ArtifactRef
			for _, dep := range info.BuildDependencies {
				depRef, err := r.resolveDependency(dep, ref.Repository)
				if err != nil {
					return fmt.Errorf("package %q for target %q: %w", ref.String(), target, err)
				}
				depInfo, ok := r.infos[depRef]
				if !ok {
					return fmt.Errorf("package %q for target %q: missing dependency package %q", ref.String(), target, depRef.String())
				}
				depNodeID := model.NodeID(depRef.Repository, depRef.Package, target)
				if _, ok := nodes[depNodeID]; !ok {
					return fmt.Errorf("package %q for target %q: dependency %q is not built for target %q", ref.String(), target, depRef.String(), target)
				}
				selected, err := selectOutputs(dep.Outputs, depInfo.Outputs)
				if err != nil {
					return fmt.Errorf("package %q for target %q: dependency %q: %w", ref.String(), target, depRef.String(), err)
				}
				for _, outName := range selected {
					out := depInfo.Outputs[outName]
					refs = append(refs, model.ArtifactRef{
						NodeID:     depNodeID,
						Repository: depRef.Repository,
						Package:    depRef.Package,
						Artifact:   outName,
						Mode:       out.Mode,
						Filename:   out.Filename,
					})
				}
			}
			sort.Slice(refs, func(i, j int) bool {
				if refs[i].NodeID != refs[j].NodeID {
					return refs[i].NodeID < refs[j].NodeID
				}
				return refs[i].Artifact < refs[j].Artifact
			})
			node.Dependencies = refs
		}
	}
	return nil
}

func (r *resolver) resolveDependency(dep model.BuildDependency, currentRepo string) (packageRef, error) {
	pkgName := strings.TrimSpace(dep.Package)
	if pkgName == "" {
		return packageRef{}, fmt.Errorf("build dependency is missing package")
	}
	repoName := strings.TrimSpace(dep.Repository)
	if strings.Contains(pkgName, ":") {
		ref, err := parsePackageRef(pkgName)
		if err != nil {
			return packageRef{}, err
		}
		if repoName != "" && repoName != ref.Repository {
			return packageRef{}, fmt.Errorf("build dependency %q: repository %q conflicts with %q", pkgName, repoName, ref.Repository)
		}
		return ref, nil
	}
	if !loader.ValidName(pkgName) {
		return packageRef{}, fmt.Errorf("invalid dependency package name %q", pkgName)
	}
	if repoName != "" {
		if !loader.ValidName(repoName) {
			return packageRef{}, fmt.Errorf("invalid dependency repository name %q", repoName)
		}
		return packageRef{Repository: repoName, Package: pkgName}, nil
	}
	return resolveBareName(pkgName, currentRepo, r.selected)
}

func selectOutputs(requested []string, available map[string]model.Output) ([]string, error) {
	if len(requested) == 0 {
		names := make([]string, 0, len(available))
		for name := range available {
			names = append(names, name)
		}
		sort.Strings(names)
		return names, nil
	}
	seen := map[string]bool{}
	names := make([]string, 0, len(requested))
	for _, name := range requested {
		if _, ok := available[name]; !ok {
			return nil, fmt.Errorf("selected output %q does not exist", name)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func copyOutputs(in map[string]model.Output) map[string]model.Output {
	out := make(map[string]model.Output, len(in))
	for name, value := range in {
		out[name] = value
	}
	return out
}

func buildOrder(nodes map[string]*model.Node) ([]string, error) {
	deps := make(map[string]map[string]bool, len(nodes))
	rdeps := make(map[string]map[string]bool, len(nodes))
	for id, node := range nodes {
		if deps[id] == nil {
			deps[id] = map[string]bool{}
		}
		for _, ref := range node.Dependencies {
			if ref.NodeID == id {
				return nil, fmt.Errorf("package %q depends on itself", id)
			}
			if deps[id][ref.NodeID] {
				continue
			}
			deps[id][ref.NodeID] = true
			if rdeps[ref.NodeID] == nil {
				rdeps[ref.NodeID] = map[string]bool{}
			}
			rdeps[ref.NodeID][id] = true
		}
	}
	indegree := make(map[string]int, len(nodes))
	var ready []string
	for id := range nodes {
		indegree[id] = len(deps[id])
		if indegree[id] == 0 {
			ready = append(ready, id)
		}
	}
	sort.Strings(ready)
	order := make([]string, 0, len(nodes))
	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		order = append(order, id)
		var unlocked []string
		for dependent := range rdeps[id] {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				unlocked = append(unlocked, dependent)
			}
		}
		if len(unlocked) > 0 {
			ready = append(ready, unlocked...)
			sort.Strings(ready)
		}
	}
	if len(order) != len(nodes) {
		var cycle []string
		for id, d := range indegree {
			if d > 0 {
				cycle = append(cycle, id)
			}
		}
		sort.Strings(cycle)
		return nil, fmt.Errorf("dependency cycle detected among: %s", strings.Join(cycle, ", "))
	}
	return order, nil
}

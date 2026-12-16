package resolve

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/optional"
)

type resolver struct {
	bundle *loader.Bundle

	packageRefs []packageRef
	entries     map[packageRef]model.BundlePackage
	localNames  map[packageRef]string
	byLocal     map[string]packageRef
	infos       map[packageRef]*model.PackageInfo
	args        map[packageRef]*model.ArgFile
	dirs        map[packageRef]string
	config      *loader.ResolvedConfiguration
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
	if err := r.loadConfiguration(); err != nil {
		return nil, err
	}
	targets, targetOrder, err := r.validateTargets()
	if err != nil {
		return nil, err
	}
	if err := r.validateBaseTargets(targets, targetOrder); err != nil {
		return nil, err
	}
	nodes, err := r.buildNodes(targets, targetOrder)
	if err != nil {
		return nil, err
	}
	if err := r.resolveDependencies(nodes, targets, targetOrder); err != nil {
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
	repoNames := make([]string, 0, len(r.bundle.Config.Repositories))
	for name := range r.bundle.Config.Repositories {
		repoNames = append(repoNames, name)
	}
	sort.Strings(repoNames)
	r.entries = map[packageRef]model.BundlePackage{}
	r.localNames = map[packageRef]string{}
	r.byLocal = map[string]packageRef{}
	for _, repoName := range repoNames {
		repo := r.bundle.Config.Repositories[repoName]
		for _, entry := range repo.Packages {
			ref := packageRef{Repository: repoName, Package: entry.Name}
			local := entry.LocalName
			if local == "" {
				local = entry.Name
			}
			if prev, ok := r.byLocal[local]; ok {
				return fmt.Errorf("%s: local package name %q collides between %q and %q", bundlePath, local, prev.String(), ref.String())
			}
			r.packageRefs = append(r.packageRefs, ref)
			r.entries[ref] = entry
			r.localNames[ref] = local
			r.byLocal[local] = ref
		}
	}
	if len(r.packageRefs) == 0 {
		return fmt.Errorf("%s: packages must not be empty", bundlePath)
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

func (r *resolver) loadConfiguration() error {
	packages := make([]loader.PackageArgs, 0, len(r.packageRefs))
	for _, ref := range r.packageRefs {
		args := map[string]model.ArgSpec{}
		if af := r.args[ref]; af != nil {
			args = af.Args
		}
		packages = append(packages, loader.PackageArgs{
			LocalName:  r.localNames[ref],
			Canonical:  ref.String(),
			SourcePath: filepath.Join(r.dirs[ref], "ARG.yaml"),
			Args:       args,
		})
	}
	definitions, err := loader.BuildVariables(packages)
	if err != nil {
		return err
	}
	for _, def := range definitions {
		if def.Type == loader.VarTypeSecret {
			return fmt.Errorf("%s: variable %q: secret ARG values cannot be passed to package builds", def.SourcePath, def.ID)
		}
	}
	configPath := filepath.Join(r.bundle.Root, loader.BundleConfigFileName)
	secretsPath := filepath.Join(r.bundle.Root, loader.BundleStateDir, loader.ConfigSecretsFileName)
	rc, err := loader.ResolveConfiguration(definitions, r.bundle.ConfigValues, r.bundle.SecretValues, configPath, secretsPath)
	if err != nil {
		return err
	}
	r.config = rc
	return nil
}

func (r *resolver) validateTargets() (map[string]model.Target, []string, error) {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	targets := make(map[string]model.Target, len(r.bundle.Config.Targets))
	order := make([]string, 0, len(r.bundle.Config.Targets))
	for _, name := range sortedTargetNames(r.bundle.Config.Targets) {
		t := r.bundle.Config.Targets[name]
		if strings.TrimSpace(t.Platform) == "" {
			return nil, nil, fmt.Errorf("%s: target %q is missing platform", bundlePath, name)
		}
		t.Family = strings.TrimSpace(t.Family)
		if t.Family == "" {
			t.Family = name
		}
		if t.Base.IsPresent() {
			if strings.TrimSpace(t.BaseImage) != "" {
				return nil, nil, fmt.Errorf("%s: target %q must set only one of base_image or base", bundlePath, name)
			}
			t.BaseImage = ""
		} else {
			baseImage, err := r.config.Expand(t.BaseImage)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: target %q base_image: %w", bundlePath, name, err)
			}
			baseImage = strings.TrimSpace(baseImage)
			if baseImage == "" {
				return nil, nil, fmt.Errorf("%s: target %q is missing base_image", bundlePath, name)
			}
			t.BaseImage = baseImage
		}
		targets[name] = t
		order = append(order, name)
	}
	defaultTarget := r.bundle.Config.DefaultTarget
	if _, ok := targets[defaultTarget]; !ok {
		return nil, nil, fmt.Errorf("%s: default_target %q is not defined", bundlePath, defaultTarget)
	}
	return targets, order, nil
}

func (r *resolver) validateBaseTargets(targets map[string]model.Target, order []string) error {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	for _, name := range order {
		t := targets[name]
		if !t.Base.IsPresent() {
			continue
		}
		base := t.Base.Value()
		seed, ok := targets[base.Target]
		if !ok {
			return fmt.Errorf("%s: target %q base: target %q is not defined", bundlePath, name, base.Target)
		}
		ref, ok := r.byLocal[base.Package]
		if !ok {
			return fmt.Errorf("%s: target %q base: package %q is not selected", bundlePath, name, base.Package)
		}
		info := r.infos[ref]
		if info.OutputType != model.OutputTypeImage {
			return fmt.Errorf("%s: target %q base: package %q must have output_type %q", bundlePath, name, ref.String(), model.OutputTypeImage)
		}
		out, ok := info.Outputs[base.Output]
		if !ok {
			return fmt.Errorf("%s: target %q base: package %q has no output %q", bundlePath, name, ref.String(), base.Output)
		}
		if out.Mode != model.OutputModeImage {
			return fmt.Errorf("%s: target %q base: package %q output %q must have mode %q", bundlePath, name, ref.String(), base.Output, model.OutputModeImage)
		}
		if !packageCompatible(info, seed) {
			return fmt.Errorf("%s: target %q base: package %q is not compatible with target %q", bundlePath, name, ref.String(), base.Target)
		}
	}
	state := map[string]int{}
	var visit func(string) error
	visit = func(name string) error {
		switch state[name] {
		case 1:
			return fmt.Errorf("%s: target base chain forms a cycle at target %q", bundlePath, name)
		case 2:
			return nil
		}
		state[name] = 1
		if targets[name].Base.IsPresent() {
			if err := visit(targets[name].Base.Value().Target); err != nil {
				return err
			}
		}
		state[name] = 2
		return nil
	}
	for _, name := range order {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

func packageCompatible(info *model.PackageInfo, target model.Target) bool {
	if len(info.Families) > 0 && !containsString(info.Families, target.Family) {
		return false
	}
	if len(info.Platforms) > 0 && !containsString(info.Platforms, target.Platform) {
		return false
	}
	return true
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func sortedTargetNames(targets map[string]model.Target) []string {
	names := make([]string, 0, len(targets))
	for name := range targets {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (r *resolver) buildNodes(targets map[string]model.Target, targetOrder []string) (map[string]*model.Node, error) {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	nodes := map[string]*model.Node{}
	compatible := map[packageRef]bool{}
	for _, target := range targetOrder {
		t := targets[target]
		baseRef := packageRef{}
		baseNodeID := ""
		if t.Base.IsPresent() {
			b := t.Base.Value()
			baseRef = r.byLocal[b.Package]
			baseNodeID = model.NodeID(baseRef.Repository, baseRef.Package, b.Target)
		}
		for _, ref := range r.packageRefs {
			info := r.infos[ref]
			if !packageCompatible(info, t) {
				continue
			}
			compatible[ref] = true
			containerfile, err := loader.SelectContainerfile(r.dirs[ref], info, target, t.Family)
			if err != nil {
				return nil, fmt.Errorf("target %q: %w", target, err)
			}
			args := map[string]string{}
			if af := r.args[ref]; af != nil {
				idPrefix := r.localNames[ref] + "/"
				for name := range af.Args {
					args[name] = r.config.Values[idPrefix+name]
				}
			}
			node := &model.Node{
				ID:              model.NodeID(ref.Repository, ref.Package, target),
				Repository:      ref.Repository,
				Package:         ref.Package,
				LocalName:       r.localNames[ref],
				PackageVersion:  info.Version,
				PackageRevision: info.Revision,
				PackageDir:      r.dirs[ref],
				Target:          target,
				Platform:        t.Platform,
				OutputType:      info.OutputType,
				Containerfile:   containerfile,
				Args:            args,
				Outputs:         copyOutputs(info.Outputs),
			}
			if t.Base.IsPresent() {
				b := t.Base.Value()
				node.BaseImageSource = optional.Some(model.BaseImageSource{
					NodeID:     baseNodeID,
					Repository: baseRef.Repository,
					Package:    baseRef.Package,
					LocalName:  r.localNames[baseRef],
					Artifact:   b.Output,
				})
			} else {
				args["BASE_IMAGE"] = t.BaseImage
				node.BaseImage = t.BaseImage
			}
			nodes[node.ID] = node
		}
	}
	for _, ref := range r.packageRefs {
		if !compatible[ref] {
			return nil, fmt.Errorf("%s: package %q is not compatible with any enabled target", bundlePath, ref.String())
		}
	}
	for _, node := range nodes {
		if node.BaseImageSource.IsPresent() {
			sourceID := node.BaseImageSource.Value().NodeID
			if _, ok := nodes[sourceID]; !ok {
				return nil, fmt.Errorf("%s: target %q base image node %q is not built", bundlePath, node.Target, sourceID)
			}
		}
	}
	return nodes, nil
}

func (r *resolver) resolveDependencies(nodes map[string]*model.Node, targets map[string]model.Target, targetOrder []string) error {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	for _, target := range targetOrder {
		for _, ref := range r.packageRefs {
			id := model.NodeID(ref.Repository, ref.Package, target)
			node := nodes[id]
			if node == nil {
				continue
			}
			info := r.infos[ref]
			var refs []model.ArtifactRef
			for _, dep := range info.BuildDependencies {
				depName := strings.TrimSpace(dep.Package)
				if depName == "" {
					return fmt.Errorf("%s: package %q for target %q: build dependency is missing package", bundlePath, ref.String(), target)
				}
				if !loader.ValidName(depName) {
					return fmt.Errorf("%s: package %q for target %q: invalid dependency package name %q", bundlePath, ref.String(), target, depName)
				}
				depRef, err := r.resolveDependency(ref, depName)
				if err != nil {
					return fmt.Errorf("%s: package %q for target %q: %w", bundlePath, ref.String(), target, err)
				}
				depInfo := r.infos[depRef]
				if !packageCompatible(depInfo, targets[target]) {
					return fmt.Errorf("%s: package %q for target %q: dependency %q is not compatible with target %q", bundlePath, ref.String(), target, depRef.String(), target)
				}
				depNodeID := model.NodeID(depRef.Repository, depRef.Package, target)
				depNode := nodes[depNodeID]
				if depNode == nil {
					return fmt.Errorf("%s: package %q for target %q: dependency %q is not built for target %q", bundlePath, ref.String(), target, depRef.String(), target)
				}
				selected, err := selectOutputs(dep.Outputs, depInfo.Outputs)
				if err != nil {
					return fmt.Errorf("%s: package %q for target %q: dependency %q: %w", bundlePath, ref.String(), target, depRef.String(), err)
				}
				for _, outName := range selected {
					out := depInfo.Outputs[outName]
					if out.Mode == model.OutputModeImage {
						return fmt.Errorf("%s: package %q for target %q: dependency %q output %q has mode %q and cannot be used as a build dependency", bundlePath, ref.String(), target, depRef.String(), outName, out.Mode)
					}
					refs = append(refs, model.ArtifactRef{
						NodeID:         depNodeID,
						DependencyName: depName,
						Repository:     depRef.Repository,
						Package:        depRef.Package,
						LocalName:      depNode.LocalName,
						Artifact:       outName,
						Mode:           out.Mode,
						Filename:       out.Filename,
					})
				}
			}
			sort.Slice(refs, func(i, j int) bool {
				if refs[i].DependencyName != refs[j].DependencyName {
					return refs[i].DependencyName < refs[j].DependencyName
				}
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

func (r *resolver) resolveDependency(consumer packageRef, depName string) (packageRef, error) {
	local := ""
	if target, ok := r.entries[consumer].RenameDependencies[depName]; ok {
		local = target
	} else if target, ok := r.bundle.Config.Repositories[consumer.Repository].RenameDependencies[depName]; ok {
		local = target
	} else {
		local = depName
	}
	depRef, ok := r.byLocal[local]
	if !ok {
		return packageRef{}, fmt.Errorf("dependency package %q resolves to local package %q, which is not selected", depName, local)
	}
	return depRef, nil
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
		prereqs := make([]string, 0, len(node.Dependencies)+1)
		for _, ref := range node.Dependencies {
			prereqs = append(prereqs, ref.NodeID)
		}
		if node.BaseImageSource.IsPresent() {
			prereqs = append(prereqs, node.BaseImageSource.Value().NodeID)
		}
		for _, prereq := range prereqs {
			if prereq == id {
				return nil, fmt.Errorf("package %q depends on itself", id)
			}
			if deps[id][prereq] {
				continue
			}
			deps[id][prereq] = true
			if rdeps[prereq] == nil {
				rdeps[prereq] = map[string]bool{}
			}
			rdeps[prereq][id] = true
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

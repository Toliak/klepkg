package resolve

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/layout"
	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/optional"
)

var metadataTokenRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
var ociTagRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
var ociRepositoryRE = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?(?::[0-9]+)?/)?[a-z0-9]+(?:(?:[._]|__|[-]+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|[-]+)[a-z0-9]+)*)*$`)

type resolver struct {
	bundle *loader.Bundle

	packageRefs []packageRef
	composed    map[packageRef]loader.ComposedPackage
	localNames  map[packageRef]string
	byLocal     map[string]packageRef
	infos       map[packageRef]*model.PackageInfo
	args        map[packageRef]*model.ArgFile
	dirs        map[packageRef]string
	config      *loader.ResolvedConfiguration
	versions    map[packageRef]string
	allowedEnvs map[packageRef]map[string]bool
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
	if err := r.resolvePackageVersions(); err != nil {
		return nil, err
	}
	envs, envOrder, err := r.validateBuildEnvironments()
	if err != nil {
		return nil, err
	}
	if err := r.validatePackageEnvironments(envs); err != nil {
		return nil, err
	}
	targets, err := r.deriveTargets(envs, envOrder)
	if err != nil {
		return nil, err
	}
	if err := r.validateDefaultTarget(targets); err != nil {
		return nil, err
	}
	if err := r.validateBaseEnvironments(envs, envOrder); err != nil {
		return nil, err
	}
	nodes, err := r.buildNodes(envs, envOrder, targets)
	if err != nil {
		return nil, err
	}
	if err := r.resolveOCIExports(nodes); err != nil {
		return nil, err
	}
	if err := r.resolveDependencies(nodes); err != nil {
		return nil, err
	}
	order, err := buildOrder(nodes)
	if err != nil {
		return nil, err
	}
	buildDir := r.bundle.Config.Paths.Build
	if buildDir == "" {
		buildDir = layout.DefaultBuildDir
	}
	outDir := r.bundle.Config.Paths.Out
	if outDir == "" {
		outDir = layout.DefaultOutDir
	}
	distDir := r.bundle.Config.Paths.Dist
	if distDir == "" {
		distDir = layout.DefaultDistDir
	}
	return &model.Plan{
		Root:             r.bundle.Root,
		DefaultTarget:    r.bundle.Config.DefaultTarget,
		BuildDir:         buildDir,
		OutDir:           outDir,
		DistDir:          distDir,
		OCIExportEnabled: r.bundle.Config.OCIExport.Enabled,
		OCIPrefix:        r.bundle.Config.OCIExport.Prefix,
		Nodes:            nodes,
		Order:            order,
		PrereqFiles:      append([]string(nil), r.bundle.Composition.SourceFiles...),
		Warnings:         r.planWarnings(order, nodes),
	}, nil
}

func (r *resolver) resolveOCIExports(nodes map[string]*model.Node) error {
	if !r.bundle.Config.OCIExport.Enabled {
		return nil
	}
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	prefix := r.bundle.Config.OCIExport.Prefix
	if prefix == "" {
		return fmt.Errorf("%s: oci_export.prefix must not be empty when oci_export.enabled is true", bundlePath)
	}
	type owner struct {
		key    string
		nodeID string
	}
	seen := map[string]owner{}
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		node := nodes[id]
		if !node.Exported || node.OutputType != model.OutputTypeImage {
			continue
		}
		if len(node.Outputs) != 1 {
			return fmt.Errorf("%s: package %q: image package has %d outputs, want 1", bundlePath, node.LocalName, len(node.Outputs))
		}
		var output model.Output
		for _, out := range node.Outputs {
			output = out
		}
		repository := prefix + output.Name
		if !ociRepositoryRE.MatchString(repository) {
			return fmt.Errorf("%s: package %q target %q: invalid OCI repository %q", bundlePath, node.LocalName, node.Target, repository)
		}
		if !ociTagRE.MatchString(node.PackageVersion) {
			return fmt.Errorf("%s: package %q: version %q is not a valid OCI tag", bundlePath, node.LocalName, node.PackageVersion)
		}
		ref := repository + ":" + node.PackageVersion
		node.OCIReference = ref
		key := node.Target + "\x00" + node.LocalName
		if prev, ok := seen[ref]; ok {
			if prev.key != key {
				return fmt.Errorf("%s: duplicate OCI image reference %q from nodes %q and %q", bundlePath, ref, prev.nodeID, node.ID)
			}
			continue
		}
		seen[ref] = owner{key: key, nodeID: node.ID}
	}
	return nil
}

func (r *resolver) planWarnings(order []string, nodes map[string]*model.Node) []string {
	var warnings []string
	for _, id := range order {
		node := nodes[id]
		if node == nil || node.OutputType != model.OutputTypeImage || len(node.Secrets) == 0 {
			continue
		}
		infoPath := filepath.Join(node.PackageDir, "INFO.yaml")
		warnings = append(warnings, fmt.Sprintf(
			"%s: image package %q target %q build environment %q uses build secrets; klepkg cannot verify that the published OCI archive does not contain secret material",
			infoPath, node.LocalName, node.Target, node.BuildEnvironment,
		))
	}
	return warnings
}

func (r *resolver) collectPackages() error {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	if r.bundle.Composition == nil {
		return fmt.Errorf("%s: bundle composition is not loaded", bundlePath)
	}
	r.composed = map[packageRef]loader.ComposedPackage{}
	r.localNames = map[packageRef]string{}
	r.byLocal = map[string]packageRef{}
	for _, pkg := range r.bundle.Composition.Packages {
		ref := packageRef{Repository: pkg.Repository, Package: pkg.Package}
		if _, exists := r.composed[ref]; exists {
			return fmt.Errorf("%s: package source %q is imported more than once", bundlePath, ref.String())
		}
		local := pkg.LocalName
		if prev, ok := r.byLocal[local]; ok {
			return fmt.Errorf("%s: local package name %q collides between %q and %q", bundlePath, local, prev.String(), ref.String())
		}
		r.packageRefs = append(r.packageRefs, ref)
		r.composed[ref] = pkg
		r.localNames[ref] = local
		r.byLocal[local] = ref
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
		pkgDir := r.composed[ref].Dir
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
	configPath := filepath.Join(r.bundle.Root, loader.BundleConfigFileName)
	secretsDir := loader.SecretsDir(r.bundle.Root)
	rc, err := loader.ResolveConfigurationEntries(definitions, r.bundle.Composition.ConfigEntries, r.bundle.SecretValues, configPath, secretsDir)
	if err != nil {
		return err
	}
	r.config = rc
	return nil
}

func (r *resolver) resolvePackageVersions() error {
	r.versions = make(map[packageRef]string, len(r.packageRefs))
	for _, ref := range r.packageRefs {
		info := r.infos[ref]
		infoPath := filepath.Join(r.dirs[ref], "INFO.yaml")
		version, err := r.config.ExpandPackage(r.localNames[ref], info.Version)
		if err != nil {
			return fmt.Errorf("%s: package %q version: %w", infoPath, ref.String(), err)
		}
		if strings.TrimSpace(version) == "" {
			return fmt.Errorf("%s: package %q version resolves to an empty value", infoPath, ref.String())
		}
		if !metadataTokenRE.MatchString(version) {
			return fmt.Errorf("%s: package %q version %q contains unsupported characters", infoPath, ref.String(), version)
		}
		if info.Revision != "" && !metadataTokenRE.MatchString(info.Revision) {
			return fmt.Errorf("%s: package %q revision %q contains unsupported characters", infoPath, ref.String(), info.Revision)
		}
		r.versions[ref] = version
	}
	return nil
}

func (r *resolver) validateBuildEnvironments() (map[string]model.BuildEnvironment, []string, error) {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	envs := make(map[string]model.BuildEnvironment, len(r.bundle.Composition.Environments))
	order := make([]string, 0, len(r.bundle.Composition.Environments))
	names := sortedEnvNamesComposed(r.bundle.Composition.Environments)
	for _, name := range names {
		comp := r.bundle.Composition.Environments[name]
		if !loader.ValidName(name) {
			return nil, nil, fmt.Errorf("%s: invalid build environment name %q", bundlePath, name)
		}
		env := model.BuildEnvironment{
			BuildPlatform: comp.BuildPlatform,
			Family:        comp.Family,
			BaseImage:     comp.BaseImage,
			Base:          comp.Base,
		}
		env.BuildPlatform = strings.TrimSpace(env.BuildPlatform)
		if _, err := model.ParsePlatform(env.BuildPlatform); err != nil {
			return nil, nil, fmt.Errorf("%s: build environment %q build_platform: %w", comp.SourcePath, name, err)
		}
		env.Family = strings.TrimSpace(env.Family)
		if !loader.ValidName(env.Family) {
			return nil, nil, fmt.Errorf("%s: build environment %q has invalid family %q", comp.SourcePath, name, env.Family)
		}
		if env.Base.IsPresent() {
			if strings.TrimSpace(env.BaseImage) != "" {
				return nil, nil, fmt.Errorf("%s: build environment %q must set only one of base_image or base", comp.SourcePath, name)
			}
			base := env.Base.Value()
			base.Package = strings.TrimSpace(base.Package)
			base.SourceEnvironment = strings.TrimSpace(base.SourceEnvironment)
			if !loader.ValidName(base.Package) || !loader.ValidName(base.SourceEnvironment) {
				return nil, nil, fmt.Errorf("%s: build environment %q base has an invalid package or source_environment", comp.SourcePath, name)
			}
			env.Base = optional.Some(base)
			env.BaseImage = ""
		} else {
			baseImage, err := r.config.Expand(env.BaseImage)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: build environment %q base_image: %w", comp.SourcePath, name, err)
			}
			baseImage = strings.TrimSpace(baseImage)
			if baseImage == "" {
				return nil, nil, fmt.Errorf("%s: build environment %q is missing base_image", comp.SourcePath, name)
			}
			env.BaseImage = baseImage
		}
		envs[name] = env
		order = append(order, name)
	}
	return envs, order, nil
}

func (r *resolver) validatePackageEnvironments(envs map[string]model.BuildEnvironment) error {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	r.allowedEnvs = map[packageRef]map[string]bool{}
	for _, ref := range r.packageRefs {
		cp := r.composed[ref]
		if cp.AllowedEnvironments == nil {
			continue
		}
		allowed := make(map[string]bool, len(cp.AllowedEnvironments))
		for _, name := range cp.AllowedEnvironments {
			if !loader.ValidName(name) {
				return fmt.Errorf("%s: package %q has invalid environment name %q", bundlePath, ref.String(), name)
			}
			if _, ok := envs[name]; !ok {
				return fmt.Errorf("%s: package %q environment %q is not defined in build_environments", bundlePath, ref.String(), name)
			}
			allowed[name] = true
		}
		r.allowedEnvs[ref] = allowed
	}
	return nil
}

func (r *resolver) environmentAllowed(ref packageRef, name string) bool {
	allowed := r.allowedEnvs[ref]
	return allowed == nil || allowed[name]
}

func (r *resolver) deriveTargets(envs map[string]model.BuildEnvironment, envOrder []string) ([]string, error) {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	targetSet := map[string]bool{}
	matchedPackage := map[packageRef]bool{}
	for _, ref := range r.packageRefs {
		info := r.infos[ref]
		for _, envName := range envOrder {
			if !r.environmentAllowed(ref, envName) {
				continue
			}
			env := envs[envName]
			for _, selector := range info.Containerfiles {
				if selector.Family != env.Family {
					continue
				}
				if !containsString(selector.BuildPlatforms, env.BuildPlatform) {
					continue
				}
				for _, artifact := range selector.ArtifactPlatforms {
					targetSet[artifact] = true
					matchedPackage[ref] = true
				}
			}
		}
	}
	targets := make([]string, 0, len(targetSet))
	for target := range targetSet {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	for _, ref := range r.packageRefs {
		if !matchedPackage[ref] {
			if r.allowedEnvs[ref] != nil {
				return nil, fmt.Errorf("%s: package %q is not compatible with any allowed build environment", bundlePath, ref.String())
			}
			return nil, fmt.Errorf("%s: package %q is not compatible with any enabled build environment", bundlePath, ref.String())
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("%s: no artifact targets are available", bundlePath)
	}
	return targets, nil
}

func (r *resolver) validateDefaultTarget(targets []string) error {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	defaultTarget := r.bundle.Config.DefaultTarget
	if _, err := model.ParsePlatform(defaultTarget); err != nil {
		return fmt.Errorf("%s: default_target: %w", bundlePath, err)
	}
	for _, target := range targets {
		if target == defaultTarget {
			return nil
		}
	}
	return fmt.Errorf("%s: default_target %q is not available from any package/build environment", bundlePath, defaultTarget)
}

func (r *resolver) validateBaseEnvironments(envs map[string]model.BuildEnvironment, envOrder []string) error {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	for _, name := range envOrder {
		env := envs[name]
		if !env.Base.IsPresent() {
			continue
		}
		base := env.Base.Value()
		seed, ok := envs[base.SourceEnvironment]
		if !ok {
			return fmt.Errorf("%s: build environment %q base: source environment %q is not defined", bundlePath, name, base.SourceEnvironment)
		}
		if seed.BuildPlatform != env.BuildPlatform {
			return fmt.Errorf(
				"%s: build environment %q base: source environment %q has build_platform %q, want %q",
				bundlePath, name, base.SourceEnvironment, seed.BuildPlatform, env.BuildPlatform,
			)
		}
		ref, ok := r.byLocal[base.Package]
		if !ok {
			return fmt.Errorf("%s: build environment %q base: package %q is not selected", bundlePath, name, base.Package)
		}
		if !r.environmentAllowed(ref, base.SourceEnvironment) {
			return fmt.Errorf(
				"%s: build environment %q base: package %q is not allowed in source environment %q",
				bundlePath, name, ref.String(), base.SourceEnvironment,
			)
		}
		info := r.infos[ref]
		if info.OutputType != model.OutputTypeImage {
			return fmt.Errorf("%s: build environment %q base: package %q must have output_type %q", bundlePath, name, ref.String(), model.OutputTypeImage)
		}
		if _, err := soleImageOutput(info); err != nil {
			return fmt.Errorf("%s: build environment %q base: package %q: %w", bundlePath, name, ref.String(), err)
		}
		if _, ok := loader.MatchContainerfile(info, seed.Family, seed.BuildPlatform, seed.BuildPlatform); !ok {
			return fmt.Errorf(
				"%s: build environment %q base: package %q is not compatible with source build environment %q",
				bundlePath, name, ref.String(), base.SourceEnvironment,
			)
		}
	}
	state := map[string]int{}
	var visit func(string) error
	visit = func(name string) error {
		switch state[name] {
		case 1:
			return fmt.Errorf("%s: build environment base chain forms a cycle at %q", bundlePath, name)
		case 2:
			return nil
		}
		state[name] = 1
		if envs[name].Base.IsPresent() {
			if err := visit(envs[name].Base.Value().SourceEnvironment); err != nil {
				return err
			}
		}
		state[name] = 2
		return nil
	}
	for _, name := range envOrder {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

func soleImageOutput(info *model.PackageInfo) (string, error) {
	if info.OutputType != model.OutputTypeImage {
		return "", fmt.Errorf("output_type must be %q", model.OutputTypeImage)
	}
	if len(info.Outputs) != 1 {
		return "", fmt.Errorf("expected exactly one image output, found %d", len(info.Outputs))
	}
	for name, out := range info.Outputs {
		if out.Mode != model.OutputModeImage {
			return "", fmt.Errorf("output %q must have mode %q", name, model.OutputModeImage)
		}
		return name, nil
	}
	return "", fmt.Errorf("image output is missing")
}

func (r *resolver) buildNodes(envs map[string]model.BuildEnvironment, envOrder, targets []string) (map[string]*model.Node, error) {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	nodes := map[string]*model.Node{}
	for _, target := range targets {
		for _, envName := range envOrder {
			env := envs[envName]
			for _, ref := range r.packageRefs {
				if !r.environmentAllowed(ref, envName) {
					continue
				}
				info := r.infos[ref]
				containerfile, err := loader.SelectContainerfile(r.dirs[ref], info, env.Family, target, env.BuildPlatform)
				if err != nil {
					if _, ok := loader.MatchContainerfile(info, env.Family, target, env.BuildPlatform); !ok {
						continue
					}
					return nil, fmt.Errorf("%s: package %q target %q build environment %q: %w", bundlePath, ref.String(), target, envName, err)
				}
				args := map[string]string{}
				secrets := map[string]model.SecretRef{}
				if af := r.args[ref]; af != nil {
					idPrefix := r.localNames[ref] + "/"
					for name := range af.Args {
						id := idPrefix + name
						def := r.config.ByID[id]
						if def.Type == loader.VarTypeSecret {
							secrets[name] = model.SecretRef{
								Path:     loader.SecretRelativePath(r.localNames[ref], name),
								Required: def.Required,
								Present:  r.config.Values[id] != "",
							}
							continue
						}
						args[name] = r.config.Values[id]
					}
				}
				artifactPlatform, _ := model.ParsePlatform(target)
				buildPlatform, _ := model.ParsePlatform(env.BuildPlatform)
				args["KLEPKG_BUILD_PLATFORM"] = env.BuildPlatform
				args["KLEPKG_BUILD_OS"] = buildPlatform.OS
				args["KLEPKG_BUILD_ARCH"] = buildPlatform.Arch
				args["KLEPKG_BUILD_VARIANT"] = buildPlatform.Variant
				args["KLEPKG_ARTIFACT_PLATFORM"] = target
				args["KLEPKG_ARTIFACT_OS"] = artifactPlatform.OS
				args["KLEPKG_ARTIFACT_ARCH"] = artifactPlatform.Arch
				args["KLEPKG_ARTIFACT_VARIANT"] = artifactPlatform.Variant

				outputValues := make(map[string]string, len(args)+1)
				for key, value := range args {
					outputValues[key] = value
				}
				outputValues["KLEPKG_PACKAGE_VERSION"] = r.versions[ref]
				outputs, err := loader.ExpandOutputs(info.Outputs, outputValues)
				if err != nil {
					return nil, fmt.Errorf("%s: package %q target %q build environment %q: %w", bundlePath, ref.String(), target, envName, err)
				}

				node := &model.Node{
					ID:               model.NodeID(ref.Repository, ref.Package, target, envName),
					Repository:       ref.Repository,
					Package:          ref.Package,
					LocalName:        r.localNames[ref],
					PackageVersion:   r.versions[ref],
					PackageRevision:  info.Revision,
					PackageDir:       r.dirs[ref],
					Target:           target,
					BuildEnvironment: envName,
					BuildPlatform:    env.BuildPlatform,
					Family:           env.Family,
					Exported:         r.composed[ref].Exported,
					OutputType:       info.OutputType,
					Containerfile:    containerfile,
					Args:             args,
					Secrets:          secrets,
					Outputs:          outputs,
				}
				if info.OutputType == model.OutputTypeImage && target != env.BuildPlatform {
					return nil, fmt.Errorf(
						"%s: package %q target %q build environment %q: image outputs require artifact platform to equal build platform",
						bundlePath, ref.String(), target, envName,
					)
				}
				if env.Base.IsPresent() {
					base := env.Base.Value()
					baseRef := r.byLocal[base.Package]
					seedEnv := envs[base.SourceEnvironment]
					seedTarget := seedEnv.BuildPlatform
					outputName, err := soleImageOutput(r.infos[baseRef])
					if err != nil {
						return nil, fmt.Errorf("%s: build environment %q base: package %q: %w", bundlePath, envName, baseRef.String(), err)
					}
					node.BaseImageSource = optional.Some(model.BaseImageSource{
						NodeID:     model.NodeID(baseRef.Repository, baseRef.Package, seedTarget, base.SourceEnvironment),
						Repository: baseRef.Repository,
						Package:    baseRef.Package,
						LocalName:  r.localNames[baseRef],
						Artifact:   outputName,
					})
					delete(args, "BASE_IMAGE")
					node.Args = args
				} else {
					args["BASE_IMAGE"] = env.BaseImage
					node.BaseImage = env.BaseImage
				}
				nodes[node.ID] = node
			}
		}
	}
	for _, node := range nodes {
		if node.BaseImageSource.IsPresent() {
			sourceID := node.BaseImageSource.Value().NodeID
			if _, ok := nodes[sourceID]; !ok {
				return nil, fmt.Errorf("%s: build environment %q base image node %q is not built", bundlePath, node.BuildEnvironment, sourceID)
			}
		}
	}
	return nodes, nil
}

func (r *resolver) resolveDependencies(nodes map[string]*model.Node) error {
	bundlePath := filepath.Join(r.bundle.Root, loader.BundleFileName)
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		node := nodes[id]
		ref := packageRef{Repository: node.Repository, Package: node.Package}
		info := r.infos[ref]
		var refs []model.ArtifactRef
		for _, dep := range info.BuildDependencies {
			depName := strings.TrimSpace(dep.Package)
			if depName == "" {
				return fmt.Errorf("%s: package %q for target %q build environment %q: build dependency is missing package", bundlePath, ref.String(), node.Target, node.BuildEnvironment)
			}
			if !loader.ValidName(depName) {
				return fmt.Errorf("%s: package %q for target %q build environment %q: invalid dependency package name %q", bundlePath, ref.String(), node.Target, node.BuildEnvironment, depName)
			}
			depRef, err := r.resolveDependency(ref, depName)
			if err != nil {
				return fmt.Errorf("%s: package %q for target %q build environment %q: %w", bundlePath, ref.String(), node.Target, node.BuildEnvironment, err)
			}
			depNode, err := r.selectDependencyNode(nodes, node, depRef, dep.AllowCrossEnvironment)
			if err != nil {
				return fmt.Errorf("%s: package %q for target %q build environment %q: %w", bundlePath, ref.String(), node.Target, node.BuildEnvironment, err)
			}
			depNodeID := depNode.ID
			selected, err := selectOutputs(dep.Outputs, depNode.Outputs)
			if err != nil {
				return fmt.Errorf("%s: package %q for target %q build environment %q: dependency %q: %w", bundlePath, ref.String(), node.Target, node.BuildEnvironment, depRef.String(), err)
			}
			for _, outName := range selected {
				out := depNode.Outputs[outName]
				if out.Mode == model.OutputModeImage {
					return fmt.Errorf("%s: package %q for target %q build environment %q: dependency %q output %q has mode %q and cannot be used as a build dependency", bundlePath, ref.String(), node.Target, node.BuildEnvironment, depRef.String(), outName, out.Mode)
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
	return nil
}

func (r *resolver) selectDependencyNode(nodes map[string]*model.Node, consumer *model.Node, depRef packageRef, allowCross bool) (*model.Node, error) {
	sameID := model.NodeID(depRef.Repository, depRef.Package, consumer.Target, consumer.BuildEnvironment)
	if depNode := nodes[sameID]; depNode != nil {
		return depNode, nil
	}
	if !allowCross {
		return nil, fmt.Errorf(
			"dependency %q is not compatible with target %q and build environment %q; set allow_cross_environment to permit another build environment",
			depRef.String(), consumer.Target, consumer.BuildEnvironment,
		)
	}
	candidates := make([]*model.Node, 0, 1)
	for _, depNode := range nodes {
		if depNode.Repository != depRef.Repository || depNode.Package != depRef.Package {
			continue
		}
		if depNode.Target != consumer.Target || depNode.BuildPlatform != consumer.BuildPlatform {
			continue
		}
		if depNode.BuildEnvironment == consumer.BuildEnvironment {
			continue
		}
		candidates = append(candidates, depNode)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].BuildEnvironment < candidates[j].BuildEnvironment
	})
	switch len(candidates) {
	case 0:
		return nil, fmt.Errorf(
			"dependency %q has no allowed build environment compatible with target %q and build platform %q",
			depRef.String(), consumer.Target, consumer.BuildPlatform,
		)
	case 1:
		return candidates[0], nil
	default:
		names := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			names = append(names, candidate.BuildEnvironment)
		}
		return nil, fmt.Errorf(
			"dependency %q is ambiguous across build environments %q for target %q and build platform %q",
			depRef.String(), names, consumer.Target, consumer.BuildPlatform,
		)
	}
}

func (r *resolver) resolveDependency(consumer packageRef, depName string) (packageRef, error) {
	cp := r.composed[consumer]
	local := ""
	if target, ok := cp.RenameDependencies[depName]; ok {
		if target == "" {
			return packageRef{}, fmt.Errorf("dependency package %q resolves to a package that is not imported", depName)
		}
		local = target
	} else if cp.Scoped {
		return packageRef{}, fmt.Errorf("dependency package %q resolves to local package %q, which is not imported", depName, depName)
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

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func sortedEnvNamesComposed(envs map[string]loader.ComposedEnvironment) []string {
	names := make([]string, 0, len(envs))
	for name := range envs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sortedEnvNames(envs map[string]model.BuildEnvironment) []string {
	names := make([]string, 0, len(envs))
	for name := range envs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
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

package build

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/toliak/klepkg/internal/model"
)

type artifactSpec struct {
	Name         string
	Mode         string
	Path         string
	Filename     string
	ExportName   string
	PublishedRel string
	ImageTag     string
	JSONPrefix   string
}

type depSpec struct {
	Ref          model.ArtifactRef
	Dependency   string
	Mode         string
	Filename     string
	Source       string
	PublishedRel string
	ContextAlias string
	ContextDir   string
	JSONPrefix   string
}

type contextSpec struct {
	Alias string
	Dir   string
}

type keyFileSpec struct {
	Label string
	Path  string
}

type secretSpec struct {
	Name     string
	Path     string
	Required bool
	Present  bool
}

type exportSpec struct {
	Source string
	Name   string
}

type nodeData struct {
	Node             *model.Node
	Work             string
	Stamp            string
	Pub              string
	Containerfile    string
	OverlayDir       string
	BaseImageArchive string
	BaseImageTag     string
	BaseImageKeyFile string
	ImageTag         string
	Artifacts        []artifactSpec
	Exports          []exportSpec
	Secrets          []secretSpec
	Deps             []depSpec
	Contexts         []contextSpec
	KeyFiles         []keyFileSpec
}

type preparedPlan struct {
	Plan  *model.Plan
	Nodes []*nodeData
	ByID  map[string]*nodeData
}

func resolvePath(root, value string) string {
	if value == "" || filepath.IsAbs(value) || root == "" || root == "." {
		return value
	}
	return filepath.Join(root, value)
}

func nodeTargetSlug(node *model.Node) (string, error) {
	platform, err := model.ParsePlatform(node.Target)
	if err != nil {
		return "", err
	}
	return platform.Slug(), nil
}

func nodeWorkDir(plan *model.Plan, node *model.Node) (string, error) {
	slug, err := nodeTargetSlug(node)
	if err != nil {
		return "", err
	}
	return resolvePath(plan.Root, filepath.Join(plan.BuildDir, slug, node.BuildEnvironment, node.LocalName)), nil
}

func nodePubDir(plan *model.Plan, node *model.Node) (string, error) {
	slug, err := nodeTargetSlug(node)
	if err != nil {
		return "", err
	}
	return resolvePath(plan.Root, filepath.Join(plan.OutDir, slug, node.BuildEnvironment, node.LocalName)), nil
}

func normalizePlanPaths(plan *model.Plan) error {
	if plan.Root == "" {
		plan.Root = "."
	}
	if plan.BuildDir == "" {
		plan.BuildDir = "build"
	}
	if plan.OutDir == "" {
		plan.OutDir = "out"
	}
	if plan.DistDir == "" {
		plan.DistDir = "dist"
	}
	for _, item := range []struct {
		field string
		value *string
	}{
		{"build directory", &plan.BuildDir},
		{"output directory", &plan.OutDir},
		{"distribution directory", &plan.DistDir},
	} {
		value := *item.value
		if value == "" {
			return fmt.Errorf("build: %s must not be empty", item.field)
		}
		if strings.HasPrefix(value, "/") || filepath.IsAbs(value) || strings.Contains(value, `\`) {
			return fmt.Errorf("build: %s %q must be bundle-relative", item.field, value)
		}
		clean := path.Clean(value)
		if clean != value || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("build: %s %q is not a safe bundle-relative path", item.field, value)
		}
		if strings.ContainsRune(value, '\x00') || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("build: %s %q contains an unsafe character", item.field, value)
		}
		*item.value = clean
	}
	return nil
}

func preparePlan(plan *model.Plan) (*preparedPlan, error) {
	if plan == nil {
		return nil, fmt.Errorf("build: plan is nil")
	}
	if err := normalizePlanPaths(plan); err != nil {
		return nil, err
	}
	nodes, err := prepareNodes(plan)
	if err != nil {
		return nil, err
	}
	if err := validateExportNames(nodes); err != nil {
		return nil, err
	}
	byID := make(map[string]*nodeData, len(nodes))
	for _, nd := range nodes {
		byID[nd.Node.ID] = nd
	}
	return &preparedPlan{Plan: plan, Nodes: nodes, ByID: byID}, nil
}

func prepareNodes(plan *model.Plan) ([]*nodeData, error) {
	ordered := orderedNodes(plan)
	result := make([]*nodeData, 0, len(ordered))
	for _, node := range ordered {
		nd, err := prepareNode(plan, node)
		if err != nil {
			return nil, err
		}
		result = append(result, nd)
	}
	return result, nil
}

func prepareNode(plan *model.Plan, node *model.Node) (*nodeData, error) {
	if node == nil {
		return nil, fmt.Errorf("build: plan contains a nil node")
	}
	for _, field := range []struct {
		kind  string
		value string
	}{
		{"repository", node.Repository},
		{"package", node.Package},
		{"local package", node.LocalName},
		{"build environment", node.BuildEnvironment},
		{"family", node.Family},
	} {
		if err := validateComponent(field.kind, field.value); err != nil {
			return nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}
	}
	if _, err := model.ParsePlatform(node.BuildPlatform); err != nil {
		return nil, fmt.Errorf("build: node %q build platform: %w", node.ID, err)
	}

	outputType := node.OutputType
	if outputType == "" {
		outputType = model.OutputTypeRootfs
	}
	if outputType != model.OutputTypeRootfs && outputType != model.OutputTypeImage {
		return nil, fmt.Errorf("build: node %q: unsupported output_type %q", node.ID, outputType)
	}
	nodeCopy := *node
	nodeCopy.OutputType = outputType
	node = &nodeCopy

	work, err := nodeWorkDir(plan, node)
	if err != nil {
		return nil, fmt.Errorf("build: node %q: %w", node.ID, err)
	}
	pub, err := nodePubDir(plan, node)
	if err != nil {
		return nil, fmt.Errorf("build: node %q: %w", node.ID, err)
	}
	nd := &nodeData{
		Node:  node,
		Work:  work,
		Stamp: filepath.Join(work, ".stamp"),
		Pub:   pub,
	}
	if node.BaseImageSource.IsPresent() {
		source := node.BaseImageSource.Value()
		if err := validateComponent("base image package", source.LocalName); err != nil {
			return nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}
		if err := validateComponent("base image artifact", source.Artifact); err != nil {
			return nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}
		sourceNode := plan.Nodes[source.NodeID]
		if sourceNode == nil {
			return nil, fmt.Errorf("build: node %q depends on unknown base image node %q", node.ID, source.NodeID)
		}
		out, ok := sourceNode.Outputs[source.Artifact]
		if !ok || out.Mode != model.OutputModeImage {
			return nil, fmt.Errorf("build: node %q base image %q is not an image output of %q", node.ID, source.Artifact, source.NodeID)
		}
		sourcePub, err := nodePubDir(plan, sourceNode)
		if err != nil {
			return nil, fmt.Errorf("build: node %q base image source: %w", node.ID, err)
		}
		sourceWork, err := nodeWorkDir(plan, sourceNode)
		if err != nil {
			return nil, fmt.Errorf("build: node %q base image source: %w", node.ID, err)
		}
		nd.BaseImageArchive = filepath.Join(sourcePub, source.Artifact+".oci.tar")
		nd.BaseImageTag = imageArtifactTag(sourceNode.Target, sourceNode.BuildEnvironment, sourceNode.LocalName, source.Artifact)
		nd.BaseImageKeyFile = filepath.Join(sourceWork, ".stamp")
	} else if node.BaseImage == "" {
		return nil, fmt.Errorf("build: node %q: missing base image", node.ID)
	}

	containerfile := node.Containerfile
	if containerfile == "" {
		return nil, fmt.Errorf("build: node %q: missing explicit Containerfile", node.ID)
	}
	nd.Containerfile = containerfile
	nd.KeyFiles = append(nd.KeyFiles, keyFileSpec{Label: "containerfile", Path: nd.Containerfile})
	if node.PackageDir != "" {
		pkgDir := node.PackageDir
		nd.OverlayDir = filepath.Join(pkgDir, "overlay")
		for _, name := range []string{"INFO.yaml", "ARG.yaml"} {
			p := filepath.Join(pkgDir, name)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				label := "package-info"
				if name == "ARG.yaml" {
					label = "package-args"
				}
				nd.KeyFiles = append(nd.KeyFiles, keyFileSpec{Label: label, Path: p})
			}
		}
		overlayFiles, err := walkFiles(nd.OverlayDir)
		if err != nil {
			return nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}
		for _, file := range overlayFiles {
			rel, err := filepath.Rel(nd.OverlayDir, file)
			if err != nil {
				return nil, fmt.Errorf("build: node %q: overlay path: %w", node.ID, err)
			}
			nd.KeyFiles = append(nd.KeyFiles, keyFileSpec{
				Label: stableKeyLabel("overlay", filepath.ToSlash(rel)),
				Path:  file,
			})
		}
	}

	artifacts, err := prepareArtifacts(node)
	if err != nil {
		return nil, err
	}
	nd.Artifacts = artifacts
	for _, artifact := range artifacts {
		nd.Exports = append(nd.Exports, exportSpec{
			Source: filepath.Join(pub, filepath.FromSlash(artifact.PublishedRel)),
			Name:   artifact.ExportName,
		})
	}
	if outputType == model.OutputTypeImage {
		if len(artifacts) != 1 {
			return nil, fmt.Errorf("build: node %q: image output type requires exactly one artifact", node.ID)
		}
		nd.ImageTag = imageArtifactTag(node.Target, node.BuildEnvironment, node.LocalName, artifacts[0].Name)
		artifacts[0].ImageTag = nd.ImageTag
		artifacts[0].JSONPrefix = artifactManifestPrefix(artifacts[0])
	}

	secrets, err := prepareSecrets(plan.Root, node)
	if err != nil {
		return nil, err
	}
	nd.Secrets = secrets

	deps, contexts, err := prepareDeps(plan, node, work)
	if err != nil {
		return nil, err
	}
	nd.Deps = deps
	nd.Contexts = contexts

	contextKeyFiles, err := prepareContextKeyFiles(plan, deps)
	if err != nil {
		return nil, err
	}
	nd.KeyFiles = append(nd.KeyFiles, contextKeyFiles...)
	sort.Slice(nd.KeyFiles, func(i, j int) bool {
		if nd.KeyFiles[i].Label != nd.KeyFiles[j].Label {
			return nd.KeyFiles[i].Label < nd.KeyFiles[j].Label
		}
		return nd.KeyFiles[i].Path < nd.KeyFiles[j].Path
	})

	return nd, nil
}

func stableKeyLabel(prefix, identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return prefix + "-" + fmt.Sprintf("%x", sum)
}

func prepareContextKeyFiles(plan *model.Plan, deps []depSpec) ([]keyFileSpec, error) {
	seen := map[string]bool{}
	var result []keyFileSpec
	for _, dep := range deps {
		depNode := plan.Nodes[dep.Ref.NodeID]
		if depNode == nil {
			return nil, fmt.Errorf("build: dependency node %q disappeared", dep.Ref.NodeID)
		}
		pub, err := nodePubDir(plan, depNode)
		if err != nil {
			return nil, err
		}
		artifacts, err := prepareArtifacts(depNode)
		if err != nil {
			return nil, err
		}
		rels := make([]string, 0, len(artifacts)+1)
		for _, artifact := range artifacts {
			rels = append(rels, artifact.PublishedRel)
		}
		rels = append(rels, "manifest.json")
		for _, rel := range rels {
			label := stableKeyLabel("context", dep.ContextAlias+"\x00"+rel)
			if seen[label] {
				continue
			}
			seen[label] = true
			result = append(result, keyFileSpec{
				Label: label,
				Path:  filepath.Join(pub, filepath.FromSlash(rel)),
			})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Label < result[j].Label })
	return result, nil
}

func prepareArtifacts(node *model.Node) ([]artifactSpec, error) {
	names := make([]string, 0, len(node.Outputs))
	for name := range node.Outputs {
		names = append(names, name)
	}
	sort.Strings(names)

	result := make([]artifactSpec, 0, len(names))
	for _, name := range names {
		if err := validateComponent("artifact", name); err != nil {
			return nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}
		out := node.Outputs[name]
		mode := out.Mode
		outputType := node.OutputType
		if outputType == "" {
			outputType = model.OutputTypeRootfs
		}
		if outputType != model.OutputTypeImage && mode == "" {
			mode = model.OutputModeRaw
		}
		spec := artifactSpec{Name: name, Mode: mode, Path: out.Path, Filename: out.Filename}
		if outputType == model.OutputTypeImage {
			if mode != model.OutputModeImage || len(node.Outputs) != 1 || out.Path != "" || out.Filename != "" {
				return nil, fmt.Errorf("build: node %q: image output type requires exactly one image output without path or filename", node.ID)
			}
			spec.PublishedRel = name + ".oci.tar"
			spec.ExportName = out.ExportFilename
			if spec.ExportName == "" {
				spec.ExportName = spec.PublishedRel
			}
		} else {
			if mode != model.OutputModeRaw {
				return nil, fmt.Errorf("build: node %q output %q: unsupported mode %q", node.ID, name, mode)
			}
			if out.Path == "" {
				return nil, fmt.Errorf("build: node %q output %q: missing path", node.ID, name)
			}
			if spec.Filename == "" {
				spec.Filename = path.Base(out.Path)
			}
			if err := validateComponent("artifact filename", spec.Filename); err != nil {
				return nil, fmt.Errorf("build: node %q output %q: %w", node.ID, name, err)
			}
			spec.PublishedRel = path.Join(name, spec.Filename)
			spec.ExportName = out.ExportFilename
			if spec.ExportName == "" {
				spec.ExportName = spec.Filename
			}
		}
		if err := validateComponent("export filename", spec.ExportName); err != nil {
			return nil, fmt.Errorf("build: node %q output %q: %w", node.ID, name, err)
		}
		spec.JSONPrefix = artifactManifestPrefix(spec)
		result = append(result, spec)
	}
	return result, nil
}

func prepareSecrets(root string, node *model.Node) ([]secretSpec, error) {
	if len(node.Secrets) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(node.Secrets))
	for name := range node.Secrets {
		names = append(names, name)
	}
	sort.Strings(names)
	secrets := make([]secretSpec, 0, len(names))
	for _, name := range names {
		if err := validateComponent("secret", name); err != nil {
			return nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}
		ref := node.Secrets[name]
		if err := validateSecretPath(ref.Path); err != nil {
			return nil, fmt.Errorf("build: node %q secret %q: %w", node.ID, name, err)
		}
		secrets = append(secrets, secretSpec{
			Name:     name,
			Path:     resolvePath(root, ref.Path),
			Required: ref.Required,
			Present:  ref.Present,
		})
	}
	return secrets, nil
}

func validateSecretPath(value string) error {
	if value == "" {
		return fmt.Errorf("secret path must not be empty")
	}
	if filepath.IsAbs(value) || strings.HasPrefix(value, "/") {
		return fmt.Errorf("secret path %q must be relative to the bundle root", value)
	}
	clean := path.Clean(value)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("secret path %q escapes the bundle root", value)
	}
	if strings.ContainsRune(value, '\x00') || strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("secret path %q contains an unsafe character", value)
	}
	return nil
}

func prepareDeps(plan *model.Plan, node *model.Node, work string) ([]depSpec, []contextSpec, error) {
	refs := make([]model.ArtifactRef, len(node.Dependencies))
	copy(refs, node.Dependencies)
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].DependencyName != refs[j].DependencyName {
			return refs[i].DependencyName < refs[j].DependencyName
		}
		if refs[i].NodeID != refs[j].NodeID {
			return refs[i].NodeID < refs[j].NodeID
		}
		return refs[i].Artifact < refs[j].Artifact
	})

	result := make([]depSpec, 0, len(refs))
	contexts := make([]contextSpec, 0)
	seenContexts := map[string]string{}
	for _, ref := range refs {
		depName := ref.DependencyName
		if depName == "" {
			depName = ref.Package
		}
		if err := validateComponent("dependency package", depName); err != nil {
			return nil, nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}
		if err := validateComponent("dependency source package", ref.Package); err != nil {
			return nil, nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}
		if err := validateComponent("dependency artifact", ref.Artifact); err != nil {
			return nil, nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}
		if err := validateComponent("dependency repository", ref.Repository); err != nil {
			return nil, nil, fmt.Errorf("build: node %q: %w", node.ID, err)
		}

		depNode := plan.Nodes[ref.NodeID]
		if depNode == nil {
			return nil, nil, fmt.Errorf("build: node %q depends on unknown node %q", node.ID, ref.NodeID)
		}
		if err := validateComponent("dependency local package", depNode.LocalName); err != nil {
			return nil, nil, fmt.Errorf("build: node %q dependency %q: %w", node.ID, depName, err)
		}
		mode := ref.Mode
		filename := ref.Filename
		if out, ok := depNode.Outputs[ref.Artifact]; ok {
			if mode == "" {
				mode = out.Mode
			}
			if filename == "" {
				filename = out.Filename
			}
		}
		if mode == "" {
			mode = model.OutputModeRaw
		}

		published, err := nodePubDir(plan, depNode)
		if err != nil {
			return nil, nil, fmt.Errorf("build: node %q dependency %q: %w", node.ID, depName, err)
		}
		spec := depSpec{
			Ref:          ref,
			Dependency:   depName,
			Mode:         mode,
			Filename:     filename,
			ContextAlias: "deps_" + depName,
			ContextDir:   published,
		}
		switch mode {
		case model.OutputModeRaw:
			if err := validateComponent("artifact filename", filename); err != nil {
				return nil, nil, fmt.Errorf("build: node %q dependency %q: %w", node.ID, ref.Artifact, err)
			}
			spec.PublishedRel = path.Join(ref.Artifact, filename)
		default:
			return nil, nil, fmt.Errorf("build: node %q dependency %q: unsupported mode %q", node.ID, ref.Artifact, mode)
		}
		spec.Source = filepath.Join(published, filepath.FromSlash(spec.PublishedRel))
		spec.JSONPrefix = dependencyManifestPrefix(spec, depNode)
		result = append(result, spec)

		if prev, ok := seenContexts[spec.ContextAlias]; ok {
			if prev != spec.ContextDir {
				return nil, nil, fmt.Errorf("build: node %q: dependency context %q collides between %q and %q", node.ID, spec.ContextAlias, prev, spec.ContextDir)
			}
		} else {
			seenContexts[spec.ContextAlias] = spec.ContextDir
			contexts = append(contexts, contextSpec{Alias: spec.ContextAlias, Dir: spec.ContextDir})
		}
	}
	return result, contexts, nil
}

func validateExportNames(nodes []*nodeData) error {
	type exportOwner struct {
		key    string
		nodeID string
	}
	seen := map[string]exportOwner{}
	for _, nd := range nodes {
		if !nd.Node.Exported {
			continue
		}
		key := nd.Node.Target + "\x00" + nd.Node.LocalName
		nodeNames := map[string]bool{}
		for _, export := range nd.Exports {
			if nodeNames[export.Name] {
				return fmt.Errorf("build: duplicate export filename %q from node %q", export.Name, nd.Node.ID)
			}
			nodeNames[export.Name] = true
			if prev, ok := seen[export.Name]; ok {
				if prev.key != key {
					return fmt.Errorf("build: duplicate export filename %q from nodes %q and %q", export.Name, prev.nodeID, nd.Node.ID)
				}
				continue
			}
			seen[export.Name] = exportOwner{key: key, nodeID: nd.Node.ID}
		}
	}
	return nil
}

func orderedNodes(plan *model.Plan) []*model.Node {
	seen := map[string]bool{}
	result := make([]*model.Node, 0, len(plan.Nodes))
	for _, id := range plan.Order {
		node, ok := plan.Nodes[id]
		if ok && !seen[id] {
			seen[id] = true
			result = append(result, node)
		}
	}
	remaining := make([]string, 0, len(plan.Nodes))
	for id := range plan.Nodes {
		if !seen[id] {
			remaining = append(remaining, id)
		}
	}
	sort.Strings(remaining)
	for _, id := range remaining {
		result = append(result, plan.Nodes[id])
	}
	return result
}

func walkFiles(root string) ([]string, error) {
	if root == "" {
		return nil, nil
	}
	if _, err := os.Stat(root); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func artifactManifestPrefix(artifact artifactSpec) string {
	prefix := fmt.Sprintf(`{"name":%s,"mode":%s,"file":%s`, jsonString(artifact.Name), jsonString(artifact.Mode), jsonString(artifact.PublishedRel))
	if artifact.ImageTag != "" {
		prefix += `,"tag":` + jsonString(artifact.ImageTag)
	}
	return prefix + `,"sha256":"`
}

func imageArtifactTag(target, buildEnvironment, localName, artifact string) string {
	platform, err := model.ParsePlatform(target)
	if err != nil {
		target = "x"
	} else {
		target = platform.Slug()
	}
	sanitize := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToLower(s) {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
				b.WriteRune(r)
			default:
				b.WriteByte('-')
			}
		}
		out := strings.Trim(b.String(), ".-_")
		if out == "" {
			return "x"
		}
		return out
	}
	return "localhost/klepkg-" + sanitize(target) + "-" + sanitize(buildEnvironment) + "-" + sanitize(localName) + ":" + sanitize(artifact)
}

func dependencyManifestPrefix(dep depSpec, depNode *model.Node) string {
	return fmt.Sprintf(`{"dependency":%s,"node":%s,"repository":%s,"package":%s,"local_name":%s,"artifact":%s,"mode":%s,"file":%s,"sha256":"`,
		jsonString(dep.Dependency),
		jsonString(dep.Ref.NodeID),
		jsonString(dep.Ref.Repository),
		jsonString(dep.Ref.Package),
		jsonString(depNode.LocalName),
		jsonString(dep.Ref.Artifact),
		jsonString(dep.Mode),
		jsonString(dep.PublishedRel),
	)
}

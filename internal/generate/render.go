package generate

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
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
	Prereqs          []string
	Artifacts        []artifactSpec
	Exports          []exportSpec
	Secrets          []secretSpec
	Deps             []depSpec
	Contexts         []contextSpec
	KeyFiles         []keyFileSpec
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
	return path.Join(plan.BuildDir, slug, node.BuildEnvironment, node.LocalName), nil
}

func nodePubDir(plan *model.Plan, node *model.Node) (string, error) {
	slug, err := nodeTargetSlug(node)
	if err != nil {
		return "", err
	}
	return path.Join(plan.OutDir, slug, node.BuildEnvironment, node.LocalName), nil
}

func normalizePlanPaths(plan *model.Plan) error {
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
			return fmt.Errorf("generate: %s must not be empty", item.field)
		}
		if strings.HasPrefix(value, "/") || filepath.IsAbs(value) || strings.Contains(value, `\`) {
			return fmt.Errorf("generate: %s %q must be bundle-relative", item.field, value)
		}
		clean := path.Clean(value)
		if clean != value || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("generate: %s %q is not a safe bundle-relative path", item.field, value)
		}
		if strings.ContainsRune(value, '\x00') || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("generate: %s %q contains an unsafe character", item.field, value)
		}
		*item.value = clean
	}
	return nil
}

// Render builds the complete generated Makefile for plan.
func Render(plan *model.Plan) ([]byte, error) {
	if plan == nil {
		return nil, fmt.Errorf("generate: plan is nil")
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

	var b strings.Builder
	writeHeader(&b, plan, nodes)
	for _, nd := range nodes {
		writeNode(&b, nd)
	}
	return []byte(b.String()), nil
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
		return nil, fmt.Errorf("generate: plan contains a nil node")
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
			return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
	}
	if _, err := model.ParsePlatform(node.BuildPlatform); err != nil {
		return nil, fmt.Errorf("generate: node %q build platform: %w", node.ID, err)
	}

	outputType := node.OutputType
	if outputType == "" {
		outputType = model.OutputTypeRootfs
	}
	if outputType != model.OutputTypeRootfs && outputType != model.OutputTypeImage {
		return nil, fmt.Errorf("generate: node %q: unsupported output_type %q", node.ID, outputType)
	}
	nodeCopy := *node
	nodeCopy.OutputType = outputType
	node = &nodeCopy

	work, err := nodeWorkDir(plan, node)
	if err != nil {
		return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
	}
	pub, err := nodePubDir(plan, node)
	if err != nil {
		return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
	}
	nd := &nodeData{
		Node:  node,
		Work:  work,
		Stamp: path.Join(work, ".stamp"),
		Pub:   pub,
	}
	if node.BaseImageSource.IsPresent() {
		source := node.BaseImageSource.Value()
		if err := validateComponent("base image package", source.LocalName); err != nil {
			return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		if err := validateComponent("base image artifact", source.Artifact); err != nil {
			return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		sourceNode := plan.Nodes[source.NodeID]
		if sourceNode == nil {
			return nil, fmt.Errorf("generate: node %q depends on unknown base image node %q", node.ID, source.NodeID)
		}
		out, ok := sourceNode.Outputs[source.Artifact]
		if !ok || out.Mode != model.OutputModeImage {
			return nil, fmt.Errorf("generate: node %q base image %q is not an image output of %q", node.ID, source.Artifact, source.NodeID)
		}
		sourcePub, err := nodePubDir(plan, sourceNode)
		if err != nil {
			return nil, fmt.Errorf("generate: node %q base image source: %w", node.ID, err)
		}
		sourceWork, err := nodeWorkDir(plan, sourceNode)
		if err != nil {
			return nil, fmt.Errorf("generate: node %q base image source: %w", node.ID, err)
		}
		nd.BaseImageArchive = path.Join(sourcePub, source.Artifact+".oci.tar")
		nd.BaseImageTag = imageArtifactTag(sourceNode.Target, sourceNode.BuildEnvironment, sourceNode.LocalName, source.Artifact)
		nd.BaseImageKeyFile = path.Join(sourceWork, ".stamp")
		nd.Prereqs = append(nd.Prereqs, nd.BaseImageKeyFile)
	} else if node.BaseImage == "" {
		return nil, fmt.Errorf("generate: node %q: missing base image", node.ID)
	}

	containerfile := node.Containerfile
	if containerfile == "" {
		return nil, fmt.Errorf("generate: node %q: missing explicit Containerfile", node.ID)
	}
	nd.Containerfile = containerfile
	nd.KeyFiles = append(nd.KeyFiles, keyFileSpec{Label: "containerfile", Path: containerfile})
	if node.PackageDir != "" {
		nd.OverlayDir = filepath.Join(node.PackageDir, "overlay")
	}
	nd.Prereqs = append(nd.Prereqs, containerfile)

	if node.PackageDir != "" {
		for _, name := range []string{"INFO.yaml", "ARG.yaml"} {
			p := filepath.Join(node.PackageDir, name)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				nd.Prereqs = append(nd.Prereqs, p)
				label := "package-info"
				if name == "ARG.yaml" {
					label = "package-args"
				}
				nd.KeyFiles = append(nd.KeyFiles, keyFileSpec{Label: label, Path: p})
			}
		}
		overlayFiles, err := walkFiles(nd.OverlayDir)
		if err != nil {
			return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		nd.Prereqs = append(nd.Prereqs, overlayFiles...)
		for _, file := range overlayFiles {
			rel, err := filepath.Rel(nd.OverlayDir, file)
			if err != nil {
				return nil, fmt.Errorf("generate: node %q: overlay path: %w", node.ID, err)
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
			Source: path.Join(pub, artifact.PublishedRel),
			Name:   artifact.ExportName,
		})
	}
	if outputType == model.OutputTypeImage {
		nd.ImageTag = imageArtifactTag(node.Target, node.BuildEnvironment, node.LocalName, artifacts[0].Name)
		artifacts[0].ImageTag = nd.ImageTag
		artifacts[0].JSONPrefix = artifactManifestPrefix(artifacts[0])
	}

	secrets, secretPrereqs, err := prepareSecrets(node)
	if err != nil {
		return nil, err
	}
	nd.Secrets = secrets
	nd.Prereqs = append(nd.Prereqs, secretPrereqs...)

	deps, contexts, depStamps, err := prepareDeps(plan, node, work)
	if err != nil {
		return nil, err
	}
	nd.Deps = deps
	nd.Contexts = contexts
	nd.Prereqs = append(nd.Prereqs, depStamps...)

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
			return nil, fmt.Errorf("generate: dependency node %q disappeared", dep.Ref.NodeID)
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
			result = append(result, keyFileSpec{Label: label, Path: path.Join(pub, rel)})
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
			return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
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
				return nil, fmt.Errorf("generate: node %q: image output type requires exactly one image output without path or filename", node.ID)
			}
			spec.PublishedRel = name + ".oci.tar"
			spec.ExportName = out.ExportFilename
			if spec.ExportName == "" {
				spec.ExportName = spec.PublishedRel
			}
		} else {
			if mode != model.OutputModeRaw {
				return nil, fmt.Errorf("generate: node %q output %q: unsupported mode %q", node.ID, name, mode)
			}
			if out.Path == "" {
				return nil, fmt.Errorf("generate: node %q output %q: missing path", node.ID, name)
			}
			if spec.Filename == "" {
				spec.Filename = path.Base(out.Path)
			}
			if err := validateComponent("artifact filename", spec.Filename); err != nil {
				return nil, fmt.Errorf("generate: node %q output %q: %w", node.ID, name, err)
			}
			spec.PublishedRel = path.Join(name, spec.Filename)
			spec.ExportName = out.ExportFilename
			if spec.ExportName == "" {
				spec.ExportName = spec.Filename
			}
		}
		if err := validateComponent("export filename", spec.ExportName); err != nil {
			return nil, fmt.Errorf("generate: node %q output %q: %w", node.ID, name, err)
		}
		spec.JSONPrefix = artifactManifestPrefix(spec)
		result = append(result, spec)
	}
	return result, nil
}

func prepareSecrets(node *model.Node) ([]secretSpec, []string, error) {
	if len(node.Secrets) == 0 {
		return nil, nil, nil
	}
	names := make([]string, 0, len(node.Secrets))
	for name := range node.Secrets {
		names = append(names, name)
	}
	sort.Strings(names)
	secrets := make([]secretSpec, 0, len(names))
	var prereqs []string
	for _, name := range names {
		if err := validateComponent("secret", name); err != nil {
			return nil, nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		ref := node.Secrets[name]
		if err := validateSecretPath(ref.Path); err != nil {
			return nil, nil, fmt.Errorf("generate: node %q secret %q: %w", node.ID, name, err)
		}
		secrets = append(secrets, secretSpec{
			Name:     name,
			Path:     ref.Path,
			Required: ref.Required,
			Present:  ref.Present,
		})
		if ref.Present {
			prereqs = append(prereqs, ref.Path)
		}
	}
	return secrets, prereqs, nil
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

func prepareDeps(plan *model.Plan, node *model.Node, work string) ([]depSpec, []contextSpec, []string, error) {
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
	stamps := make([]string, 0, len(refs))
	seenStamps := map[string]bool{}
	contexts := make([]contextSpec, 0)
	seenContexts := map[string]string{}
	for _, ref := range refs {
		depName := ref.DependencyName
		if depName == "" {
			depName = ref.Package
		}
		if err := validateComponent("dependency package", depName); err != nil {
			return nil, nil, nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		if err := validateComponent("dependency source package", ref.Package); err != nil {
			return nil, nil, nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		if err := validateComponent("dependency artifact", ref.Artifact); err != nil {
			return nil, nil, nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		if err := validateComponent("dependency repository", ref.Repository); err != nil {
			return nil, nil, nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}

		depNode := plan.Nodes[ref.NodeID]
		if depNode == nil {
			return nil, nil, nil, fmt.Errorf("generate: node %q depends on unknown node %q", node.ID, ref.NodeID)
		}
		if err := validateComponent("dependency local package", depNode.LocalName); err != nil {
			return nil, nil, nil, fmt.Errorf("generate: node %q dependency %q: %w", node.ID, depName, err)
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
			return nil, nil, nil, fmt.Errorf("generate: node %q dependency %q: %w", node.ID, depName, err)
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
				return nil, nil, nil, fmt.Errorf("generate: node %q dependency %q: %w", node.ID, ref.Artifact, err)
			}
			spec.PublishedRel = path.Join(ref.Artifact, filename)
		default:
			return nil, nil, nil, fmt.Errorf("generate: node %q dependency %q: unsupported mode %q", node.ID, ref.Artifact, mode)
		}
		spec.Source = path.Join(published, spec.PublishedRel)
		spec.JSONPrefix = dependencyManifestPrefix(spec, depNode)
		result = append(result, spec)

		if prev, ok := seenContexts[spec.ContextAlias]; ok {
			if prev != spec.ContextDir {
				return nil, nil, nil, fmt.Errorf("generate: node %q: dependency context %q collides between %q and %q", node.ID, spec.ContextAlias, prev, spec.ContextDir)
			}
		} else {
			seenContexts[spec.ContextAlias] = spec.ContextDir
			contexts = append(contexts, contextSpec{Alias: spec.ContextAlias, Dir: spec.ContextDir})
		}

		depWork, err := nodeWorkDir(plan, depNode)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("generate: node %q dependency %q: %w", node.ID, depName, err)
		}
		stamp := path.Join(depWork, ".stamp")
		if !seenStamps[stamp] {
			seenStamps[stamp] = true
			stamps = append(stamps, stamp)
		}
	}
	return result, contexts, stamps, nil
}

func validateExportNames(nodes []*nodeData) error {
	type exportOwner struct {
		key    string
		nodeID string
	}
	seen := map[string]exportOwner{}
	for _, nd := range nodes {
		key := nd.Node.Target + "\x00" + nd.Node.LocalName
		nodeNames := map[string]bool{}
		for _, export := range nd.Exports {
			if nodeNames[export.Name] {
				return fmt.Errorf("generate: duplicate export filename %q from node %q", export.Name, nd.Node.ID)
			}
			nodeNames[export.Name] = true
			if prev, ok := seen[export.Name]; ok {
				if prev.key != key {
					return fmt.Errorf("generate: duplicate export filename %q from nodes %q and %q", export.Name, prev.nodeID, nd.Node.ID)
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

func distFlagsValue(exports []exportSpec) string {
	parts := make([]string, 0, len(exports)*3)
	for _, export := range exports {
		parts = append(parts, "--export", makeRecipeQuote(export.Source), makeRecipeQuote(export.Name))
	}
	return strings.Join(parts, " ")
}

func ociFlagsValue(nd *nodeData) string {
	if nd.Node.OCIReference == "" || len(nd.Artifacts) != 1 {
		return ""
	}
	return strings.Join([]string{
		"--oci",
		makeRecipeQuote(path.Join(nd.Pub, nd.Artifacts[0].PublishedRel)),
		makeRecipeQuote(nd.ImageTag),
		makeRecipeQuote(nd.Node.OCIReference),
	}, " ")
}

func writeHeader(b *strings.Builder, plan *model.Plan, nodes []*nodeData) {
	b.WriteString("# Code generated by klepkg generate; DO NOT EDIT.\n")
	b.WriteString("#\n")
	b.WriteString("# This file is deterministic and non-recursive. It parses no YAML, invokes\n")
	b.WriteString("# neither klepkg nor Git, and does not recurse into make. Required host\n")
	b.WriteString("# utilities: make, local Podman with --build-context, bind mounts and --output,\n")
	b.WriteString("# sh, coreutils and sha256sum.\n")
	b.WriteString("\n")
	b.WriteString("SHELL := /bin/sh\n")
	b.WriteString(".ONESHELL:\n")
	b.WriteString(".DELETE_ON_ERROR:\n")
	b.WriteString(".DEFAULT_GOAL := all\n")
	b.WriteString("\n")
	b.WriteString("KLEPKG_HELPER := $(dir $(lastword $(MAKEFILE_LIST)))klepkg-build.sh\n")
	b.WriteString("KLEPKG_MAKEFILE := $(lastword $(MAKEFILE_LIST))\n")
	b.WriteString("BUILD_ENVIRONMENT ?=\n")

	envPlatforms := map[string]string{}
	type nodeKey struct{ slug, local string }
	candidates := map[nodeKey]map[string]string{}
	for _, nd := range nodes {
		slug, err := nodeTargetSlug(nd.Node)
		if err != nil {
			panic("invalid target in rendered plan: " + err.Error())
		}
		envPlatforms[nd.Node.BuildEnvironment] = nd.Node.BuildPlatform
		key := nodeKey{slug: slug, local: nd.Node.LocalName}
		if candidates[key] == nil {
			candidates[key] = map[string]string{}
		}
		candidates[key][nd.Node.BuildEnvironment] = nd.Node.BuildPlatform
	}
	envNames := make([]string, 0, len(envPlatforms))
	for name := range envPlatforms {
		envNames = append(envNames, name)
	}
	sort.Strings(envNames)
	knownEnvs := strings.Join(envNames, " ")

	defaultPlatform, err := model.ParsePlatform(plan.DefaultTarget)
	if err != nil {
		panic("invalid default target in rendered plan: " + err.Error())
	}
	b.WriteString("DEFAULT_TARGET := " + escapeMake(plan.DefaultTarget) + "\n")
	b.WriteString("DEFAULT_TARGET_SLUG := " + escapeMake(defaultPlatform.Slug()) + "\n")
	prereqWords := []string{"bundle-config.yaml"}
	for _, file := range plan.PrereqFiles {
		prereqWords = append(prereqWords, escapeMake(file))
	}
	b.WriteString("CONFIG_PREREQ := $(wildcard " + strings.Join(prereqWords, " ") + ")\n")
	b.WriteString("TARGET ?= $(DEFAULT_TARGET)\n")
	b.WriteString("TARGET_SLUG = $(subst /,-,$(TARGET))\n")
	b.WriteString("PACKAGE ?=\n")
	b.WriteString("KNOWN_BUILD_ENVIRONMENTS := " + knownEnvs + "\n")
	b.WriteString("\n")

	for _, nd := range nodes {
		slug, err := nodeTargetSlug(nd.Node)
		if err != nil {
			panic("invalid target in rendered plan: " + err.Error())
		}
		env := nd.Node.BuildEnvironment
		local := nd.Node.LocalName
		b.WriteString("STAMP__" + escapeMake(env) + "__" + escapeMake(slug) + "__" + escapeMake(local) + " := " + escapeMake(nd.Stamp) + "\n")
		b.WriteString("DIST_FLAGS__" + escapeMake(env) + "__" + escapeMake(slug) + "__" + escapeMake(local) + " := " + distFlagsValue(nd.Exports) + "\n")
		b.WriteString("OCI_FLAGS__" + escapeMake(env) + "__" + escapeMake(slug) + "__" + escapeMake(local) + " := " + ociFlagsValue(nd) + "\n")
	}

	keys := make([]nodeKey, 0, len(candidates))
	for key := range candidates {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].slug != keys[j].slug {
			return keys[i].slug < keys[j].slug
		}
		return keys[i].local < keys[j].local
	})

	targetNodeVars := map[string][]string{}
	packageNodeVars := map[string][]string{}
	targetDistVars := map[string][]string{}
	targetOCIVars := map[string][]string{}
	packageOCIVars := map[string][]string{}
	allNodeVars := make([]string, 0, len(keys))
	allDistVars := make([]string, 0, len(keys))
	allOCIVars := make([]string, 0, len(keys))
	for _, key := range keys {
		slug := key.slug
		local := key.local
		baseName := "__" + escapeMake(slug) + "__" + escapeMake(local)
		b.WriteString("STAMP__ENVIRONMENT_SELECTION_ERROR" + baseName + " := __klepkg-environment-error\n")
		b.WriteString("HAS_NODE__" + escapeMake(slug) + "__" + escapeMake(local) + " := 1\n")
		b.WriteString("ENV__" + escapeMake(slug) + "__" + escapeMake(local) + " = $(shell sh '$(KLEPKG_HELPER)' select-environment '$(BUILD_ENVIRONMENT)'")
		envList := make([]string, 0, len(candidates[key]))
		for env := range candidates[key] {
			envList = append(envList, env)
		}
		sort.Strings(envList)
		for _, env := range envList {
			b.WriteString(" " + shellQuote(env+"="+candidates[key][env]))
		}
		b.WriteString(" || printf ENVIRONMENT_SELECTION_ERROR)\n")
		b.WriteString("NODE__" + escapeMake(slug) + "__" + escapeMake(local) + " = $(STAMP__$(ENV__" + escapeMake(slug) + "__" + escapeMake(local) + ")" + baseName + ")\n")
		b.WriteString("DIST_FLAGS__" + escapeMake(slug) + "__" + escapeMake(local) + " = $(DIST_FLAGS__$(ENV__" + escapeMake(slug) + "__" + escapeMake(local) + ")__" + escapeMake(slug) + "__" + escapeMake(local) + ")\n")
		b.WriteString("OCI_FLAGS__" + escapeMake(slug) + "__" + escapeMake(local) + " = $(OCI_FLAGS__$(ENV__" + escapeMake(slug) + "__" + escapeMake(local) + ")__" + escapeMake(slug) + "__" + escapeMake(local) + ")\n")
		nodeVar := "NODE__" + escapeMake(slug) + "__" + escapeMake(local)
		distVar := "DIST_FLAGS__" + escapeMake(slug) + "__" + escapeMake(local)
		ociVar := "OCI_FLAGS__" + escapeMake(slug) + "__" + escapeMake(local)
		targetNodeVars[slug] = append(targetNodeVars[slug], nodeVar)
		packageNodeVars[local] = append(packageNodeVars[local], nodeVar)
		targetDistVars[slug] = append(targetDistVars[slug], distVar)
		targetOCIVars[slug] = append(targetOCIVars[slug], ociVar)
		packageOCIVars[local] = append(packageOCIVars[local], ociVar)
		allNodeVars = append(allNodeVars, nodeVar)
		allDistVars = append(allDistVars, distVar)
		allOCIVars = append(allOCIVars, ociVar)
	}
	b.WriteString("\n")
	b.WriteString("ALL_NODE_VARS := " + strings.Join(allNodeVars, " ") + "\n")
	targetSlugs := make([]string, 0, len(targetNodeVars))
	for slug := range targetNodeVars {
		targetSlugs = append(targetSlugs, slug)
	}
	sort.Strings(targetSlugs)
	for _, slug := range targetSlugs {
		b.WriteString("TARGET_NODE_VARS__" + escapeMake(slug) + " := " + strings.Join(targetNodeVars[slug], " ") + "\n")
	}
	locals := make([]string, 0, len(packageNodeVars))
	for local := range packageNodeVars {
		locals = append(locals, local)
	}
	sort.Strings(locals)
	for _, local := range locals {
		b.WriteString("PACKAGE_NODE_VARS__" + escapeMake(local) + " := " + strings.Join(packageNodeVars[local], " ") + "\n")
	}
	b.WriteString("ALL_DIST_VARS := " + strings.Join(allDistVars, " ") + "\n")
	b.WriteString("ALL_OCI_VARS := " + strings.Join(allOCIVars, " ") + "\n")
	for _, slug := range targetSlugs {
		b.WriteString("TARGET_DIST_VARS__" + escapeMake(slug) + " := " + strings.Join(targetDistVars[slug], " ") + "\n")
		b.WriteString("TARGET_OCI_VARS__" + escapeMake(slug) + " := " + strings.Join(targetOCIVars[slug], " ") + "\n")
	}
	for _, local := range locals {
		b.WriteString("PACKAGE_OCI_VARS__" + escapeMake(local) + " := " + strings.Join(packageOCIVars[local], " ") + "\n")
	}
	b.WriteString("ALL_DIST_FLAGS = $(foreach v,$(ALL_DIST_VARS),$($(v)))\n")
	b.WriteString("ALL_OCI_FLAGS = $(foreach v,$(ALL_OCI_VARS),$($(v)))\n")
	for _, slug := range targetSlugs {
		b.WriteString("TARGET_DIST_FLAGS__" + escapeMake(slug) + " = $(foreach v,$(TARGET_DIST_VARS__" + escapeMake(slug) + "),$($(v)))\n")
		b.WriteString("TARGET_OCI_FLAGS__" + escapeMake(slug) + " = $(foreach v,$(TARGET_OCI_VARS__" + escapeMake(slug) + "),$($(v)))\n")
	}
	for _, local := range locals {
		b.WriteString("PACKAGE_OCI_FLAGS__" + escapeMake(local) + " = $(foreach v,$(PACKAGE_OCI_VARS__" + escapeMake(local) + "),$($(v)))\n")
	}
	b.WriteString("ALL_SELECTED_STAMPS = $(foreach v,$(ALL_NODE_VARS),$($(v)))\n")
	b.WriteString("TARGET_SELECTED_STAMPS = $(foreach v,$(TARGET_NODE_VARS__$(TARGET_SLUG)),$($(v)))\n")
	b.WriteString("PACKAGE_SELECTED_STAMPS = $(foreach v,$(PACKAGE_NODE_VARS__$(PACKAGE)),$($(v)))\n")
	b.WriteString("NODE_SELECTED_STAMP = $(NODE__$(TARGET_SLUG)__$(PACKAGE))\n")
	b.WriteString("\n")
	b.WriteString(".SECONDEXPANSION:\n")
	b.WriteString(".PHONY: all build dist check-env __klepkg-environment-error")
	for _, nd := range nodes {
		b.WriteString(" ")
		b.WriteString(escapeMake(nd.Stamp))
	}
	b.WriteString("\n")
	b.WriteString("all: check-env $$(ALL_SELECTED_STAMPS)\n")
	b.WriteString("check-env:\n")
	b.WriteString("\t@if [ -n \"$(BUILD_ENVIRONMENT)\" ]; then case \" $(KNOWN_BUILD_ENVIRONMENTS) \" in *\" $(BUILD_ENVIRONMENT) \"*) ;; *) echo \"unknown build environment: $(BUILD_ENVIRONMENT)\" >&2; exit 2;; esac; fi\n")
	b.WriteString("build: $$(if $$(PACKAGE),$$(if $$(filter all,$$(TARGET)),$$(PACKAGE_SELECTED_STAMPS),$$(NODE_SELECTED_STAMP)),$$(if $$(filter all,$$(TARGET)),$$(ALL_SELECTED_STAMPS),$$(TARGET_SELECTED_STAMPS)))\n")
	b.WriteString("\t@if [ -n \"$(PACKAGE)\" ]; then \\\n")
	b.WriteString("\t  if [ \"$(TARGET)\" = all ]; then \\\n")
	b.WriteString("\t    test -n \"$(PACKAGE_NODE_VARS__$(PACKAGE))\" || { echo \"unknown package: $(PACKAGE)\" >&2; exit 2; }; \\\n")
	b.WriteString("\t  else \\\n")
	b.WriteString("\t    test -n \"$(HAS_NODE__$(TARGET_SLUG)__$(PACKAGE))\" || { echo \"unknown package/target: $(PACKAGE)/$(TARGET)\" >&2; exit 2; }; \\\n")
	b.WriteString("\t  fi; \\\n")
	b.WriteString("\telif [ \"$(TARGET)\" != all ]; then \\\n")
	b.WriteString("\t  test -n \"$(TARGET_NODE_VARS__$(TARGET_SLUG))\" || { echo \"unknown target: $(TARGET)\" >&2; exit 2; }; \\\n")
	b.WriteString("\tfi\n")
	b.WriteString("\t@sh '$(KLEPKG_HELPER)' oci-export $(if $(PACKAGE),$(if $(filter all,$(TARGET)),$(PACKAGE_OCI_FLAGS__$(PACKAGE)),$(OCI_FLAGS__$(TARGET_SLUG)__$(PACKAGE))),$(if $(filter all,$(TARGET)),$(ALL_OCI_FLAGS),$(TARGET_OCI_FLAGS__$(TARGET_SLUG))))\n")
	b.WriteString("dist: $$(if $$(filter all,$$(TARGET)),$$(ALL_SELECTED_STAMPS),$$(TARGET_SELECTED_STAMPS))\n")
	b.WriteString("\t@if [ \"$(TARGET)\" != all ]; then \\\n")
	b.WriteString("\t  test -n \"$(TARGET_NODE_VARS__$(TARGET_SLUG))\" || { echo \"unknown target: $(TARGET)\" >&2; exit 2; }; \\\n")
	b.WriteString("\tfi\n")
	b.WriteString("\t@sh '$(KLEPKG_HELPER)' dist")
	writeRecipeArg(b, "--dest", plan.DistDir)
	b.WriteString(" $(if $(filter all,$(TARGET)),$(ALL_DIST_FLAGS),$(TARGET_DIST_FLAGS__$(TARGET_SLUG)))\n")
	b.WriteString("__klepkg-environment-error:\n")
	b.WriteString("\t@exit 2\n")
}

func writeRecipeArg(b *strings.Builder, flag string, values ...string) {
	b.WriteString(" \\\n\t    ")
	b.WriteString(flag)
	for _, value := range values {
		b.WriteString(" ")
		b.WriteString(makeRecipeQuote(value))
	}
}

func writeNode(b *strings.Builder, nd *nodeData) {
	b.WriteString("\n")
	b.WriteString(escapeMake(nd.Stamp))
	b.WriteString(":")
	for _, prereq := range nd.Prereqs {
		b.WriteString(" ")
		b.WriteString(escapeMake(prereq))
	}
	b.WriteString(" $(CONFIG_PREREQ) $(KLEPKG_HELPER) $(KLEPKG_MAKEFILE)\n")
	b.WriteString("\t@sh '$(KLEPKG_HELPER)' build")
	writeRecipeArg(b, "--work", nd.Work)
	writeRecipeArg(b, "--out", nd.Pub)
	writeRecipeArg(b, "--manifest-target", nd.Node.Target)
	writeRecipeArg(b, "--manifest-package", nd.Node.LocalName)
	writeRecipeArg(b, "--manifest-repository", nd.Node.Repository)
	writeRecipeArg(b, "--manifest-source-package", nd.Node.Package)
	writeRecipeArg(b, "--manifest-build-environment", nd.Node.BuildEnvironment)
	writeRecipeArg(b, "--manifest-version", nd.Node.PackageVersion)
	writeRecipeArg(b, "--manifest-revision", nd.Node.PackageRevision)
	writeRecipeArg(b, "--build-platform", nd.Node.BuildPlatform)
	writeRecipeArg(b, "--artifact-platform", nd.Node.Target)
	if nd.BaseImageArchive != "" {
		writeRecipeArg(b, "--base-image-archive", nd.BaseImageArchive)
		writeRecipeArg(b, "--base-image-tag", nd.BaseImageTag)
		writeRecipeArg(b, "--base-image-key-file", nd.BaseImageKeyFile)
	} else {
		writeRecipeArg(b, "--base-image", nd.Node.BaseImage)
	}
	writeRecipeArg(b, "--output-type", nd.Node.OutputType)
	if nd.ImageTag != "" {
		writeRecipeArg(b, "--image-tag", nd.ImageTag)
	}
	writeRecipeArg(b, "--containerfile", nd.Containerfile)
	writeRecipeArg(b, "--overlay", nd.OverlayDir)
	for _, keyFile := range nd.KeyFiles {
		writeRecipeArg(b, "--key-file", keyFile.Label, keyFile.Path)
	}

	argNames := make([]string, 0, len(nd.Node.Args))
	for name := range nd.Node.Args {
		if name == "BASE_IMAGE" {
			continue
		}
		argNames = append(argNames, name)
	}
	sort.Strings(argNames)
	for _, name := range argNames {
		writeRecipeArg(b, "--arg", name+"="+nd.Node.Args[name])
	}
	for _, secret := range nd.Secrets {
		writeRecipeArg(b, "--secret", secret.Name, secret.Path, strconv.FormatBool(secret.Required))
	}
	for _, artifact := range nd.Artifacts {
		writeRecipeArg(b, "--artifact", artifact.Name, artifact.Mode, artifact.Path, artifact.PublishedRel, artifact.JSONPrefix)
	}
	for _, context := range nd.Contexts {
		writeRecipeArg(b, "--context", context.Alias, context.Dir)
	}
	for _, dep := range nd.Deps {
		writeRecipeArg(b, "--dependency", dep.Dependency, dep.Mode, dep.Source, dep.JSONPrefix)
	}
	b.WriteString("\n")
}

func artifactManifestPrefix(artifact artifactSpec) string {
	prefix := `{"name":` + jsonString(artifact.Name) +
		`,"mode":` + jsonString(artifact.Mode) +
		`,"file":` + jsonString(artifact.PublishedRel)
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
	return `{"dependency":` + jsonString(dep.Dependency) +
		`,"node":` + jsonString(dep.Ref.NodeID) +
		`,"repository":` + jsonString(dep.Ref.Repository) +
		`,"package":` + jsonString(dep.Ref.Package) +
		`,"local_name":` + jsonString(depNode.LocalName) +
		`,"artifact":` + jsonString(dep.Ref.Artifact) +
		`,"mode":` + jsonString(dep.Mode) +
		`,"file":` + jsonString(dep.PublishedRel) +
		`,"sha256":"`
}

func makeRecipeQuote(s string) string {
	return strings.ReplaceAll(shellQuote(s), "$", "$$")
}

func escapeMakeList(values []string) string {
	escaped := make([]string, len(values))
	for i, value := range values {
		escaped[i] = escapeMake(value)
	}
	return strings.Join(escaped, " ")
}

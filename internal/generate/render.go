package generate

import (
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

type nodeData struct {
	Node             *model.Node
	Work             string
	Stamp            string
	Pub              string
	Containerfile    string
	OverlayDir       string
	BaseImageArchive string
	BaseImageTag     string
	ImageTag         string
	Prereqs          []string
	Artifacts        []artifactSpec
	Deps             []depSpec
	Contexts         []contextSpec
}

// Render builds the complete generated Makefile for plan.
func Render(plan *model.Plan) ([]byte, error) {
	if plan == nil {
		return nil, fmt.Errorf("generate: plan is nil")
	}
	nodes, err := prepareNodes(plan)
	if err != nil {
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
		{"target", node.Target},
	} {
		if err := validateComponent(field.kind, field.value); err != nil {
			return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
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

	work := path.Join("build", node.Target, node.LocalName)
	pub := path.Join("out", node.Target, node.LocalName)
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
		nd.BaseImageArchive = path.Join("out", sourceNode.Target, sourceNode.LocalName, source.Artifact+".oci.tar")
		nd.BaseImageTag = imageArtifactTag(sourceNode.Target, sourceNode.LocalName, source.Artifact)
		nd.Prereqs = append(nd.Prereqs, path.Join("build", sourceNode.Target, sourceNode.LocalName, ".stamp"))
	} else if node.BaseImage == "" {
		return nil, fmt.Errorf("generate: node %q: missing base image", node.ID)
	}

	containerfile := node.Containerfile
	if containerfile == "" && node.PackageDir != "" {
		containerfile = filepath.Join(node.PackageDir, "Containerfile")
	}
	if containerfile == "" {
		return nil, fmt.Errorf("generate: node %q: missing Containerfile", node.ID)
	}
	nd.Containerfile = containerfile
	if node.PackageDir != "" {
		nd.OverlayDir = filepath.Join(node.PackageDir, "overlay")
	}
	nd.Prereqs = append(nd.Prereqs, containerfile)

	if node.PackageDir != "" {
		for _, name := range []string{"INFO.yaml", "ARG.yaml"} {
			p := filepath.Join(node.PackageDir, name)
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				nd.Prereqs = append(nd.Prereqs, p)
			}
		}
		overlayFiles, err := walkFiles(nd.OverlayDir)
		if err != nil {
			return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		nd.Prereqs = append(nd.Prereqs, overlayFiles...)
	}

	artifacts, err := prepareArtifacts(node)
	if err != nil {
		return nil, err
	}
	nd.Artifacts = artifacts
	if outputType == model.OutputTypeImage {
		nd.ImageTag = imageArtifactTag(node.Target, node.LocalName, artifacts[0].Name)
		artifacts[0].ImageTag = nd.ImageTag
		artifacts[0].JSONPrefix = artifactManifestPrefix(artifacts[0])
	}

	deps, contexts, depStamps, err := prepareDeps(plan, node, work)
	if err != nil {
		return nil, err
	}
	nd.Deps = deps
	nd.Contexts = contexts
	nd.Prereqs = append(nd.Prereqs, depStamps...)

	return nd, nil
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
		if mode == "" {
			mode = model.OutputModeArchive
		}
		outputType := node.OutputType
		if outputType == "" {
			outputType = model.OutputTypeRootfs
		}
		spec := artifactSpec{Name: name, Mode: mode, Path: out.Path, Filename: out.Filename}
		if outputType == model.OutputTypeImage {
			if mode != model.OutputModeImage || len(node.Outputs) != 1 || out.Path != "" || out.Filename != "" {
				return nil, fmt.Errorf("generate: node %q: image output type requires exactly one image output without path or filename", node.ID)
			}
			spec.PublishedRel = name + ".oci.tar"
		} else {
			if out.Path == "" {
				return nil, fmt.Errorf("generate: node %q output %q: missing path", node.ID, name)
			}
			switch mode {
			case model.OutputModeArchive:
				spec.PublishedRel = name + ".tar.zst"
			case model.OutputModeRaw:
				if spec.Filename == "" {
					spec.Filename = path.Base(out.Path)
				}
				if err := validateComponent("artifact filename", spec.Filename); err != nil {
					return nil, fmt.Errorf("generate: node %q output %q: %w", node.ID, name, err)
				}
				spec.PublishedRel = path.Join(name, spec.Filename)
			default:
				return nil, fmt.Errorf("generate: node %q output %q: unsupported mode %q", node.ID, name, mode)
			}
		}
		spec.JSONPrefix = artifactManifestPrefix(spec)
		result = append(result, spec)
	}
	return result, nil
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
			mode = model.OutputModeArchive
		}

		published := path.Join("out", depNode.Target, depNode.LocalName)
		spec := depSpec{
			Ref:          ref,
			Dependency:   depName,
			Mode:         mode,
			Filename:     filename,
			ContextAlias: "deps_" + depName,
			ContextDir:   published,
		}
		switch mode {
		case model.OutputModeArchive:
			spec.PublishedRel = ref.Artifact + ".tar.zst"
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

		stamp := path.Join("build", depNode.Target, depNode.LocalName, ".stamp")
		if !seenStamps[stamp] {
			seenStamps[stamp] = true
			stamps = append(stamps, stamp)
		}
	}
	return result, contexts, stamps, nil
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

func writeHeader(b *strings.Builder, plan *model.Plan, nodes []*nodeData) {
	b.WriteString("# Code generated by klepkg generate; DO NOT EDIT.\n")
	b.WriteString("#\n")
	b.WriteString("# This file is deterministic and non-recursive. It parses no YAML, invokes\n")
	b.WriteString("# neither klepkg nor Git, and does not recurse into make. Required host\n")
	b.WriteString("# utilities: make, local Podman with --build-context and --output, sh,\n")
	b.WriteString("# coreutils, GNU tar with zstd support, zstd, and sha256sum.\n")
	b.WriteString("\n")
	b.WriteString("SHELL := /bin/sh\n")
	b.WriteString(".ONESHELL:\n")
	b.WriteString(".DELETE_ON_ERROR:\n")
	b.WriteString(".DEFAULT_GOAL := all\n")
	b.WriteString("\n")
	b.WriteString("KLEPKG_HELPER := $(dir $(lastword $(MAKEFILE_LIST)))klepkg-build.sh\n")
	b.WriteString("DEFAULT_TARGET := " + escapeMake(plan.DefaultTarget) + "\n")
	b.WriteString("CONFIG_PREREQ := $(wildcard " + "bundle-config.yaml" + ")\n")
	b.WriteString("TARGET ?= $(DEFAULT_TARGET)\n")
	b.WriteString("PACKAGE ?=\n")
	allStamps := make([]string, 0, len(nodes))
	targetStamps := map[string][]string{}
	packageStamps := map[string][]string{}
	for _, nd := range nodes {
		allStamps = append(allStamps, nd.Stamp)
		targetStamps[nd.Node.Target] = append(targetStamps[nd.Node.Target], nd.Stamp)
		packageStamps[nd.Node.LocalName] = append(packageStamps[nd.Node.LocalName], nd.Stamp)
		b.WriteString("STAMP__" + escapeMake(nd.Node.Target) + "__" + escapeMake(nd.Node.LocalName) + " := " + escapeMake(nd.Stamp) + "\n")
	}
	b.WriteString("ALL_STAMPS := " + escapeMakeList(allStamps) + "\n")
	targetNames := make([]string, 0, len(targetStamps))
	for name := range targetStamps {
		targetNames = append(targetNames, name)
	}
	sort.Strings(targetNames)
	for _, name := range targetNames {
		b.WriteString("TARGET_STAMPS__" + escapeMake(name) + " := " + escapeMakeList(targetStamps[name]) + "\n")
	}
	packageNames := make([]string, 0, len(packageStamps))
	for name := range packageStamps {
		packageNames = append(packageNames, name)
	}
	sort.Strings(packageNames)
	for _, name := range packageNames {
		b.WriteString("PACKAGE_STAMPS__" + escapeMake(name) + " := " + escapeMakeList(packageStamps[name]) + "\n")
	}
	b.WriteString("\n")
	b.WriteString(".SECONDEXPANSION:\n")
	b.WriteString(".PHONY: all build\n")
	b.WriteString("all: $(ALL_STAMPS)\n")
	b.WriteString("build: $$(if $$(PACKAGE),$$(if $$(filter all,$$(TARGET)),$$(PACKAGE_STAMPS__$$(PACKAGE)),$$(STAMP__$$(TARGET)__$$(PACKAGE))),$$(if $$(filter all,$$(TARGET)),$$(ALL_STAMPS),$$(TARGET_STAMPS__$$(TARGET))))\n")
	b.WriteString("\t@if [ -n \"$(PACKAGE)\" ]; then \\\n")
	b.WriteString("\t  if [ \"$(TARGET)\" = all ]; then \\\n")
	b.WriteString("\t    test -n \"$(PACKAGE_STAMPS__$(PACKAGE))\" || { echo \"unknown package: $(PACKAGE)\" >&2; exit 2; }; \\\n")
	b.WriteString("\t  else \\\n")
	b.WriteString("\t    test -n \"$(STAMP__$(TARGET)__$(PACKAGE))\" || { echo \"unknown package/target: $(PACKAGE)/$(TARGET)\" >&2; exit 2; }; \\\n")
	b.WriteString("\t  fi; \\\n")
	b.WriteString("\telif [ \"$(TARGET)\" != all ]; then \\\n")
	b.WriteString("\t  test -n \"$(TARGET_STAMPS__$(TARGET))\" || { echo \"unknown target: $(TARGET)\" >&2; exit 2; }; \\\n")
	b.WriteString("\tfi\n")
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
	b.WriteString(" $(CONFIG_PREREQ)\n")
	b.WriteString("\t@sh '$(KLEPKG_HELPER)' build")
	writeRecipeArg(b, "--work", nd.Work)
	writeRecipeArg(b, "--out", nd.Pub)
	writeRecipeArg(b, "--manifest-target", nd.Node.Target)
	writeRecipeArg(b, "--manifest-package", nd.Node.LocalName)
	writeRecipeArg(b, "--manifest-repository", nd.Node.Repository)
	writeRecipeArg(b, "--manifest-source-package", nd.Node.Package)
	writeRecipeArg(b, "--platform", nd.Node.Platform)
	if nd.BaseImageArchive != "" {
		writeRecipeArg(b, "--base-image-archive", nd.BaseImageArchive)
		writeRecipeArg(b, "--base-image-tag", nd.BaseImageTag)
	} else {
		writeRecipeArg(b, "--base-image", nd.Node.BaseImage)
	}
	writeRecipeArg(b, "--output-type", nd.Node.OutputType)
	if nd.ImageTag != "" {
		writeRecipeArg(b, "--image-tag", nd.ImageTag)
	}
	writeRecipeArg(b, "--containerfile", nd.Containerfile)
	writeRecipeArg(b, "--overlay", nd.OverlayDir)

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

func imageArtifactTag(target, localName, artifact string) string {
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
	return "localhost/klepkg-" + sanitize(target) + "-" + sanitize(localName) + ":" + sanitize(artifact)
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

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
	Node          *model.Node
	Work          string
	Stamp         string
	Pub           string
	Containerfile string
	OverlayDir    string
	Prereqs       []string
	Artifacts     []artifactSpec
	Deps          []depSpec
	Contexts      []contextSpec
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

	work := path.Join("build", node.Target, node.LocalName)
	pub := path.Join("out", node.Target, node.LocalName)
	nd := &nodeData{
		Node:  node,
		Work:  work,
		Stamp: path.Join(work, ".stamp"),
		Pub:   pub,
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
		spec := artifactSpec{Name: name, Mode: mode, Path: out.Path, Filename: out.Filename}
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
	b.WriteString("TARGET ?= $(DEFAULT_TARGET)\n")
	b.WriteString("PACKAGE ?=\n")
	for _, nd := range nodes {
		b.WriteString("STAMP__" + escapeMake(nd.Node.Target) + "__" + escapeMake(nd.Node.LocalName) + " := " + escapeMake(nd.Stamp) + "\n")
	}
	b.WriteString("\n")
	b.WriteString(".SECONDEXPANSION:\n")
	b.WriteString(".PHONY: all build\n")
	b.WriteString("all:")
	for _, nd := range nodes {
		b.WriteString(" ")
		b.WriteString(escapeMake(nd.Stamp))
	}
	b.WriteString("\n")
	b.WriteString("build: $$(STAMP__$$(TARGET)__$$(PACKAGE))\n")
	b.WriteString("\t@test -n \"$(PACKAGE)\" || { echo \"PACKAGE is required\" >&2; exit 2; }\n")
	b.WriteString("\t@test -n \"$(STAMP__$(TARGET)__$(PACKAGE))\" || { echo \"unknown package/target: $(PACKAGE)/$(TARGET)\" >&2; exit 2; }\n")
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
	b.WriteString("\n")
	b.WriteString("\t@sh '$(KLEPKG_HELPER)' build")
	writeRecipeArg(b, "--work", nd.Work)
	writeRecipeArg(b, "--out", nd.Pub)
	writeRecipeArg(b, "--manifest-target", nd.Node.Target)
	writeRecipeArg(b, "--manifest-package", nd.Node.LocalName)
	writeRecipeArg(b, "--manifest-repository", nd.Node.Repository)
	writeRecipeArg(b, "--manifest-source-package", nd.Node.Package)
	writeRecipeArg(b, "--platform", nd.Node.Platform)
	writeRecipeArg(b, "--base-image", nd.Node.BaseImage)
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
	return `{"name":` + jsonString(artifact.Name) +
		`,"mode":` + jsonString(artifact.Mode) +
		`,"file":` + jsonString(artifact.PublishedRel) +
		`,"sha256":"`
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

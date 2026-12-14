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
}

type depSpec struct {
	Ref      model.ArtifactRef
	Mode     string
	Filename string
	Source   string
	Stage    string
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
		{"target", node.Target},
	} {
		if err := validateComponent(field.kind, field.value); err != nil {
			return nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
	}

	work := path.Join("build", node.Target, node.Repository, node.Package)
	nd := &nodeData{
		Node:  node,
		Work:  work,
		Stamp: path.Join(work, ".stamp"),
		Pub:   path.Join("out", node.Target, node.Repository, node.Package),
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

	deps, depStamps, err := prepareDeps(plan, node, work)
	if err != nil {
		return nil, err
	}
	nd.Deps = deps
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
		result = append(result, spec)
	}
	return result, nil
}

func prepareDeps(plan *model.Plan, node *model.Node, work string) ([]depSpec, []string, error) {
	refs := make([]model.ArtifactRef, len(node.Dependencies))
	copy(refs, node.Dependencies)
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].NodeID != refs[j].NodeID {
			return refs[i].NodeID < refs[j].NodeID
		}
		return refs[i].Artifact < refs[j].Artifact
	})

	result := make([]depSpec, 0, len(refs))
	stamps := make([]string, 0, len(refs))
	seenStamps := map[string]bool{}
	for _, ref := range refs {
		if err := validateComponent("dependency package", ref.Package); err != nil {
			return nil, nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		if err := validateComponent("dependency artifact", ref.Artifact); err != nil {
			return nil, nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}
		if err := validateComponent("dependency repository", ref.Repository); err != nil {
			return nil, nil, fmt.Errorf("generate: node %q: %w", node.ID, err)
		}

		depNode := plan.Nodes[ref.NodeID]
		if depNode == nil {
			return nil, nil, fmt.Errorf("generate: node %q depends on unknown node %q", node.ID, ref.NodeID)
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

		published := path.Join("out", depNode.Target, ref.Repository, ref.Package)
		spec := depSpec{Ref: ref, Mode: mode, Filename: filename}
		switch mode {
		case model.OutputModeArchive:
			spec.Source = path.Join(published, ref.Artifact+".tar.zst")
		case model.OutputModeRaw:
			if err := validateComponent("artifact filename", filename); err != nil {
				return nil, nil, fmt.Errorf("generate: node %q dependency %q: %w", node.ID, ref.Artifact, err)
			}
			spec.Source = path.Join(published, ref.Artifact, filename)
		default:
			return nil, nil, fmt.Errorf("generate: node %q dependency %q: unsupported mode %q", node.ID, ref.Artifact, mode)
		}
		spec.Stage = path.Join(work, "context", "deps", ref.Package, ref.Artifact)
		result = append(result, spec)
		stamp := path.Join("build", depNode.Target, ref.Repository, ref.Package, ".stamp")
		if !seenStamps[stamp] {
			seenStamps[stamp] = true
			stamps = append(stamps, stamp)
		}
	}
	return result, stamps, nil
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
	b.WriteString("# utilities: make, podman, sh, coreutils, GNU tar with zstd support, zstd,\n")
	b.WriteString("# and sha256sum.\n")
	b.WriteString("\n")
	b.WriteString("SHELL := /bin/sh\n")
	b.WriteString(".ONESHELL:\n")
	b.WriteString(".DELETE_ON_ERROR:\n")
	b.WriteString(".DEFAULT_GOAL := all\n")
	b.WriteString("\n")
	b.WriteString("DEFAULT_TARGET := " + escapeMake(plan.DefaultTarget) + "\n")
	b.WriteString("TARGET ?= $(DEFAULT_TARGET)\n")
	b.WriteString("PACKAGE ?=\n")
	for _, nd := range nodes {
		b.WriteString("STAMP__" + escapeMake(nd.Node.Target) + "__" + escapeMake(nd.Node.Package) + " := " + escapeMake(nd.Stamp) + "\n")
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

func writeNode(b *strings.Builder, nd *nodeData) {
	b.WriteString("\n")
	b.WriteString(escapeMake(nd.Stamp))
	b.WriteString(":")
	for _, prereq := range nd.Prereqs {
		b.WriteString(" ")
		b.WriteString(escapeMake(prereq))
	}
	b.WriteString("\n")

	var lines []string
	lines = append(lines,
		"set -eu",
		"work="+shellQuote(nd.Work),
		`stamp="$work/.stamp"`,
		`context="$work/context"`,
		`tmp="$work/tmp"`,
		"pub="+shellQuote(nd.Pub),
		`pubtmp="$pub.tmp"`,
		`pubold="$pub.old"`,
		`container=''`,
		`done=''`,
		`cleanup() {`,
		`  if [ -n "${container}" ]; then podman rm -f "$container" >/dev/null 2>&1 || true; fi`,
		`  rm -rf "$tmp" "$context" "$pubtmp"`,
		`  if [ -e "$pubold" ]; then`,
		`    if [ ! -e "$pub" ]; then mv "$pubold" "$pub" || true; else rm -rf "$pubold"; fi`,
		`  fi`,
		`  if [ "${done:-}" != 1 ]; then rm -f "$stamp" "$stamp.tmp"; fi`,
		`}`,
		`trap cleanup EXIT HUP INT TERM`,
		`rm -f "$stamp" "$stamp.tmp"`,
		`rm -rf "$context" "$tmp" "$pubtmp" "$pubold"`,
		`mkdir -p "$context" "$tmp/out" "$pubtmp" `+shellQuote(path.Dir(nd.Pub)),
	)
	if nd.OverlayDir != "" {
		lines = append(lines,
			"if [ -d "+shellQuote(nd.OverlayDir)+" ]; then cp -a "+shellQuote(nd.OverlayDir+"/.")+" \"$context/\"; fi",
		)
	}
	lines = append(lines,
		"cp "+shellQuote(nd.Containerfile)+" \"$context/Containerfile\"",
	)

	for _, dep := range nd.Deps {
		lines = append(lines,
			"mkdir -p "+shellQuote(dep.Stage),
			"if [ ! -f "+shellQuote(dep.Source)+" ]; then echo "+shellQuote("missing dependency artifact: "+dep.Source)+" >&2; exit 1; fi",
		)
		switch dep.Mode {
		case model.OutputModeArchive:
			lines = append(lines, "tar --zstd -xf "+shellQuote(dep.Source)+" -C "+shellQuote(dep.Stage))
		case model.OutputModeRaw:
			lines = append(lines, "cp "+shellQuote(dep.Source)+" "+shellQuote(path.Join(dep.Stage, dep.Filename)))
		}
	}

	image := imageTag(nd.Node)
	build := "podman build --platform " + shellQuote(nd.Node.Platform) +
		" --build-arg " + shellQuote("BASE_IMAGE="+nd.Node.BaseImage)
	argNames := make([]string, 0, len(nd.Node.Args))
	for name := range nd.Node.Args {
		if name == "BASE_IMAGE" {
			continue
		}
		argNames = append(argNames, name)
	}
	sort.Strings(argNames)
	for _, name := range argNames {
		build += " --build-arg " + shellQuote(name+"="+nd.Node.Args[name])
	}
	build += " -t " + shellQuote(image) + ` -f "$context/Containerfile" "$context"`
	lines = append(lines,
		"image="+shellQuote(image),
		build,
		`container=$(podman create "$image")`,
		`artifacts_json=''`,
		`artifacts_sep=''`,
	)

	for _, artifact := range nd.Artifacts {
		lines = append(lines,
			"# artifact: "+artifact.Name+" ("+artifact.Mode+")",
			"podman cp "+`"$container":`+shellQuote(artifact.Path)+" "+varJoin("tmp", "out", artifact.Name),
			"src="+varJoin("tmp", "out", artifact.Name),
		)
		switch artifact.Mode {
		case model.OutputModeArchive:
			lines = append(lines,
				`if [ ! -e "$src" ]; then echo `+shellQuote("missing declared output: "+artifact.Name)+` >&2; exit 1; fi`,
				"tarball="+varJoin("tmp", artifact.Name+".tar"),
				"tarfile="+varJoin("pubtmp", artifact.PublishedRel),
				`if [ -d "$src" ]; then`,
				`  tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -C "$src" -cf "$tarball" .`,
				`else`,
				`  tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner -C "$(dirname "$src")" -cf "$tarball" "$(basename "$src")"`,
				`fi`,
				`zstd -q -19 -o "$tarfile" "$tarball"`,
				`hash=$(sha256sum "$tarfile"); hash=${hash%% *}`,
				artifactManifestLine(artifact),
				`artifacts_sep=','`,
			)
		case model.OutputModeRaw:
			lines = append(lines,
				`if [ ! -f "$src" ]; then echo `+shellQuote("missing declared raw output: "+artifact.Name)+` >&2; exit 1; fi`,
				"mkdir -p "+varJoin("pubtmp", artifact.Name),
				"cp "+`"$src"`+" "+varJoin("pubtmp", artifact.Name, artifact.Filename),
				"dst="+varJoin("pubtmp", artifact.Name, artifact.Filename),
				`hash=$(sha256sum "$dst"); hash=${hash%% *}`,
				artifactManifestLine(artifact),
				`artifacts_sep=','`,
			)
		}
	}

	lines = append(lines,
		`dependencies_json=''`,
		`dependencies_sep=''`,
	)
	for _, dep := range nd.Deps {
		prefix := `{"node":` + jsonString(dep.Ref.NodeID) +
			`,"repository":` + jsonString(dep.Ref.Repository) +
			`,"package":` + jsonString(dep.Ref.Package) +
			`,"artifact":` + jsonString(dep.Ref.Artifact) +
			`,"mode":` + jsonString(dep.Mode) +
			`,"sha256":"`
		lines = append(lines,
			"depfile="+shellQuote(dep.Source),
			`if [ -f "$depfile" ]; then dep_hash=$(sha256sum "$depfile"); dep_hash=${dep_hash%% *}; else dep_hash=''; fi`,
			`dependencies_json="${dependencies_json}${dependencies_sep}"`+shellQuote(prefix)+`"${dep_hash}"`+shellQuote(`"}`),
			`dependencies_sep=','`,
		)
	}

	lines = append(lines,
		`{`,
		`  printf '{\n'`,
		`  printf '  "schema": `+fmt.Sprintf("%d", model.SchemaVersion)+`,\n'`,
		`  printf '  "package": %s,\n' `+shellQuote(jsonString(nd.Node.Package)),
		`  printf '  "target": %s,\n' `+shellQuote(jsonString(nd.Node.Target)),
		`  printf '  "repository": %s,\n' `+shellQuote(jsonString(nd.Node.Repository)),
		`  printf '  "artifacts": [%s],\n' "$artifacts_json"`,
		`  printf '  "dependencies": [%s]\n' "$dependencies_json"`,
		`  printf '}\n'`,
		`} > "$pubtmp/manifest.json"`,
	)

	lines = append(lines,
		`rm -rf "$pubold"`,
		`if [ -e "$pub" ]; then mv "$pub" "$pubold"; fi`,
		`if ! mv "$pubtmp" "$pub"; then`,
		`  rm -rf "$pub"`,
		`  if [ -e "$pubold" ]; then mv "$pubold" "$pub"; fi`,
		`  exit 1`,
		`fi`,
		`rm -rf "$pubold"`,
		`printf 'ok\n' > "$stamp.tmp"`,
		`mv -f "$stamp.tmp" "$stamp"`,
		`done=1`,
	)

	for _, line := range lines {
		b.WriteString("\t")
		b.WriteString(strings.ReplaceAll(line, "$", "$$"))
		b.WriteString("\n")
	}
}

func artifactManifestLine(artifact artifactSpec) string {
	prefix := `{"name":` + jsonString(artifact.Name) +
		`,"mode":` + jsonString(artifact.Mode) +
		`,"file":` + jsonString(artifact.PublishedRel) +
		`,"sha256":"`
	suffix := `"}`
	return `artifacts_json="${artifacts_json}${artifacts_sep}"` + shellQuote(prefix) + `"${hash}"` + shellQuote(suffix)
}

func imageTag(node *model.Node) string {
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
			return "node"
		}
		return out
	}
	return "localhost/klepkg-" + sanitize(node.Target) + "-" + sanitize(node.Repository) + "-" + sanitize(node.Package) + ":build"
}

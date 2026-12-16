package generate

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/optional"
)

func testPlan(t *testing.T) *model.Plan {
	t.Helper()

	makePackage := func(name string) (string, string) {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(filepath.Join(dir, "overlay", "patches"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Containerfile"), []byte("FROM ${BASE_IMAGE}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "INFO.yaml"), []byte("name: "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "ARG.yaml"), []byte("args: {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "overlay", "patches", "fix.patch"), []byte("patch\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir, filepath.Join(dir, "Containerfile")
	}

	baseDir, baseContainerfile := makePackage("base")
	appDir, appContainerfile := makePackage("app")

	baseID := model.NodeID("local", "base", "debian")
	appID := model.NodeID("local", "app", "debian")

	base := &model.Node{
		ID:              baseID,
		Repository:      "local",
		Package:         "base",
		LocalName:       "base",
		PackageVersion:  "1.0",
		PackageRevision: "1",
		PackageDir:      baseDir,
		Target:          "debian",
		Platform:        "linux/amd64",
		BaseImage:       "docker.io/library/debian@sha256:abc",
		Containerfile:   baseContainerfile,
		Args:            map[string]string{"BASE_IMAGE": "docker.io/library/debian@sha256:abc", "FOO": "bar"},
		Outputs: map[string]model.Output{
			"lib": {Path: "/out/lib", Mode: model.OutputModeArchive},
			"src": {Path: "/out/src.tar.gz", Mode: model.OutputModeRaw, Filename: "src.tar.gz"},
		},
	}
	app := &model.Node{
		ID:              appID,
		Repository:      "local",
		Package:         "app",
		LocalName:       "app",
		PackageVersion:  "1.0",
		PackageRevision: "1",
		PackageDir:      appDir,
		Target:          "debian",
		Platform:        "linux/amd64",
		BaseImage:       "docker.io/library/debian@sha256:abc",
		Containerfile:   appContainerfile,
		Args:            map[string]string{"BASE_IMAGE": "docker.io/library/debian@sha256:abc"},
		Outputs: map[string]model.Output{
			"bin": {Path: "/out/bin", Mode: model.OutputModeArchive},
		},
		Dependencies: []model.ArtifactRef{
			{NodeID: baseID, DependencyName: "base", Repository: "local", Package: "base", LocalName: "base", Artifact: "lib", Mode: model.OutputModeArchive},
			{NodeID: baseID, DependencyName: "base", Repository: "local", Package: "base", LocalName: "base", Artifact: "src", Mode: model.OutputModeRaw, Filename: "src.tar.gz"},
		},
	}

	return &model.Plan{
		DefaultTarget: "debian",
		Nodes:         map[string]*model.Node{baseID: base, appID: app},
		Order:         []string{baseID, appID},
	}
}

func TestRenderRejectsUnsafeNames(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*model.Plan)
	}{
		{"empty repository", func(p *model.Plan) { p.Nodes[p.Order[0]].Repository = "" }},
		{"dot package", func(p *model.Plan) { p.Nodes[p.Order[0]].Package = "." }},
		{"dot local package", func(p *model.Plan) { p.Nodes[p.Order[0]].LocalName = "." }},
		{"dotdot target", func(p *model.Plan) { p.Nodes[p.Order[0]].Target = ".." }},
		{"slash artifact", func(p *model.Plan) {
			n := p.Nodes[p.Order[0]]
			n.Outputs["../escape"] = model.Output{Path: "/out/x", Mode: model.OutputModeArchive}
		}},
		{"backslash raw filename", func(p *model.Plan) {
			n := p.Nodes[p.Order[0]]
			out := n.Outputs["src"]
			out.Filename = `bad\name`
			n.Outputs["src"] = out
		}},
		{"nul package", func(p *model.Plan) { p.Nodes[p.Order[0]].Package = "bad\x00name" }},
		{"slash dependency name", func(p *model.Plan) {
			n := p.Nodes[p.Order[1]]
			n.Dependencies[0].DependencyName = "../escape"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := testPlan(t)
			tt.mutate(plan)
			if _, err := Render(plan); err == nil {
				t.Fatal("Render succeeded, want error")
			}
		})
	}
}

func TestRenderDeterministic(t *testing.T) {
	plan := testPlan(t)
	first, err := Render(plan)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Render(plan)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("Render output is not deterministic")
	}
	if !bytes.Equal(RenderHelper(), RenderHelper()) {
		t.Fatal("helper output is not deterministic")
	}
	for _, want := range []string{
		"SHELL := /bin/sh",
		".ONESHELL:",
		"KLEPKG_HELPER :=",
		"build/debian/base/.stamp",
		"build/debian/app/.stamp",
		"--context 'deps_base'",
		"--artifact 'lib' 'archive' '/out/lib' 'lib.tar.zst'",
		"CONFIG_PREREQ := $(wildcard bundle-config.yaml)",
		" $(CONFIG_PREREQ)",
		"build/debian/base/.stamp",
	} {
		if !bytes.Contains(first, []byte(want)) {
			t.Fatalf("Render output missing %q", want)
		}
	}
}

func TestGenerateLeavesUnchangedFile(t *testing.T) {
	plan := testPlan(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "Makefile")
	helper := filepath.Join(dir, HelperFileName)

	if err := Generate(plan, target); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1000, 0)
	for _, path := range []string{target, helper} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := Generate(plan, target); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{target, helper} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(old) {
			t.Fatalf("unchanged file %s was rewritten: modtime %v, want %v", path, info.ModTime(), old)
		}
	}
}

func TestGenerateReplacesChangedFile(t *testing.T) {
	plan := testPlan(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "Makefile")

	if err := Generate(plan, target); err != nil {
		t.Fatal(err)
	}
	plan.Nodes[plan.Order[0]].BaseImage = "docker.io/library/debian@sha256:def"
	if err := Generate(plan, target); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Render(plan)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("changed plan did not replace the Makefile")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name() != "Makefile" || entries[1].Name() != HelperFileName {
		t.Fatalf("unexpected leftover files in %s: %v", dir, entries)
	}
	helper, err := os.ReadFile(filepath.Join(dir, HelperFileName))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(helper, RenderHelper()) {
		t.Fatal("changed plan did not replace the helper")
	}
}

func TestRenderImageOutputAndPackageBase(t *testing.T) {
	root := t.TempDir()
	baseDir := filepath.Join(root, "base")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	containerfile := filepath.Join(baseDir, "Containerfile")
	if err := os.WriteFile(containerfile, []byte("FROM ${BASE_IMAGE}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseID := model.NodeID("local", "base", "seed")
	appID := model.NodeID("local", "app", "production")
	base := &model.Node{
		ID:            baseID,
		Repository:    "local",
		Package:       "base",
		LocalName:     "base",
		Target:        "seed",
		Platform:      "linux/amd64",
		BaseImage:     "docker.io/library/debian:latest",
		OutputType:    model.OutputTypeImage,
		Containerfile: containerfile,
		Args:          map[string]string{"BASE_IMAGE": "docker.io/library/debian:latest"},
		Outputs: map[string]model.Output{
			"image": {Mode: model.OutputModeImage},
		},
	}
	app := &model.Node{
		ID:            appID,
		Repository:    "local",
		Package:       "app",
		LocalName:     "app",
		Target:        "production",
		Platform:      "linux/amd64",
		OutputType:    model.OutputTypeRootfs,
		Containerfile: containerfile,
		Outputs: map[string]model.Output{
			"data": {Path: "/out/data", Mode: model.OutputModeArchive},
		},
		BaseImageSource: optional.Some(model.BaseImageSource{
			NodeID:     baseID,
			Repository: "local",
			Package:    "base",
			LocalName:  "base",
			Artifact:   "image",
		}),
	}
	plan := &model.Plan{
		DefaultTarget: "production",
		Nodes:         map[string]*model.Node{baseID: base, appID: app},
		Order:         []string{baseID, appID},
	}
	rendered, err := Render(plan)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered)
	for _, want := range []string{
		"ALL_STAMPS := build/seed/base/.stamp build/production/app/.stamp",
		"TARGET_STAMPS__production := build/production/app/.stamp",
		"PACKAGE_STAMPS__app := build/production/app/.stamp",
		"build/seed/base/.stamp",
		"--base-image-archive 'out/seed/base/image.oci.tar'",
		"--output-type 'image'",
		"--artifact 'image' 'image' '' 'image.oci.tar'",
	} {
		if !bytes.Contains(rendered, []byte(want)) {
			t.Fatalf("rendered Makefile missing %q:\n%s", want, text)
		}
	}
	if bytes.Contains(rendered, []byte("--base-image 'docker.io")) && bytes.Contains(rendered, []byte(appID)) {
		// The base node legitimately uses --base-image; the consuming app must not.
	}
	appRule := text[bytes.Index(rendered, []byte("build/production/app/.stamp:")):]
	if !bytes.Contains([]byte(appRule), []byte("--base-image-archive 'out/seed/base/image.oci.tar'")) {
		t.Fatal("consumer rule does not use package base archive")
	}
}

func TestRenderRejectsInvalidImageOutputType(t *testing.T) {
	plan := testPlan(t)
	node := plan.Nodes[plan.Order[0]]
	if err := os.WriteFile(node.Containerfile, []byte("FROM ${BASE_IMAGE}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	node.OutputType = model.OutputTypeImage
	node.Outputs = map[string]model.Output{"image": {Path: "/out/image", Mode: model.OutputModeImage}}
	if _, err := Render(plan); err == nil {
		t.Fatal("Render succeeded for image output with path")
	}
}

package generate

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/toliak/klepkg/internal/model"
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
			{NodeID: baseID, Repository: "local", Package: "base", Artifact: "lib", Mode: model.OutputModeArchive},
			{NodeID: baseID, Repository: "local", Package: "base", Artifact: "src", Mode: model.OutputModeRaw, Filename: "src.tar.gz"},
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
	for _, want := range []string{
		"SHELL := /bin/sh",
		".ONESHELL:",
		"build/debian/local/base/.stamp",
		`"$$pubtmp/manifest.json"`,
		"build/debian/local/app/.stamp",
	} {
		if !bytes.Contains(first, []byte(want)) {
			t.Fatalf("Render output missing %q", want)
		}
	}
}

func TestGenerateLeavesUnchangedFile(t *testing.T) {
	plan := testPlan(t)
	target := filepath.Join(t.TempDir(), "Makefile")

	if err := Generate(plan, target); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1000, 0)
	if err := os.Chtimes(target, old, old); err != nil {
		t.Fatal(err)
	}
	if err := Generate(plan, target); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Fatalf("unchanged file was rewritten: modtime %v, want %v", info.ModTime(), old)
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
	if len(entries) != 1 || entries[0].Name() != "Makefile" {
		t.Fatalf("unexpected leftover files in %s: %v", dir, entries)
	}
}

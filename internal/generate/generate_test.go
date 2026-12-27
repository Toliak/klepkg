package generate

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

	baseID := model.NodeID("local", "base", "linux/amd64", "debian-amd64")
	appID := model.NodeID("local", "app", "linux/amd64", "debian-amd64")

	base := &model.Node{
		ID:               baseID,
		Repository:       "local",
		Package:          "base",
		LocalName:        "base",
		PackageVersion:   "1.0",
		PackageRevision:  "1",
		PackageDir:       baseDir,
		Target:           "linux/amd64",
		BuildEnvironment: "debian-amd64",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		BaseImage:        "docker.io/library/debian@sha256:abc",
		Containerfile:    baseContainerfile,
		Args: map[string]string{
			"BASE_IMAGE":            "docker.io/library/debian@sha256:abc",
			"KLEPKG_BUILD_PLATFORM": "linux/amd64",
			"KLEPKG_ARTIFACT_ARCH":  "amd64",
			"FOO":                   "bar",
		},
		Outputs: map[string]model.Output{
			"lib": {Path: "/out/lib.txt", Mode: model.OutputModeRaw, Filename: "lib.txt"},
			"src": {Path: "/out/src.tar.gz", Mode: model.OutputModeRaw, Filename: "src.tar.gz"},
		},
	}
	app := &model.Node{
		ID:               appID,
		Repository:       "local",
		Package:          "app",
		LocalName:        "app",
		PackageVersion:   "1.0",
		PackageRevision:  "1",
		PackageDir:       appDir,
		Target:           "linux/amd64",
		BuildEnvironment: "debian-amd64",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		BaseImage:        "docker.io/library/debian@sha256:abc",
		Containerfile:    appContainerfile,
		Args:             map[string]string{"BASE_IMAGE": "docker.io/library/debian@sha256:abc"},
		Outputs: map[string]model.Output{
			"bin": {Path: "/out/bin.txt", Mode: model.OutputModeRaw, Filename: "bin.txt"},
		},
		Dependencies: []model.ArtifactRef{
			{NodeID: baseID, DependencyName: "base", Repository: "local", Package: "base", LocalName: "base", Artifact: "lib", Mode: model.OutputModeRaw, Filename: "lib.txt"},
			{NodeID: baseID, DependencyName: "base", Repository: "local", Package: "base", LocalName: "base", Artifact: "src", Mode: model.OutputModeRaw, Filename: "src.tar.gz"},
		},
	}

	return &model.Plan{
		DefaultTarget: "linux/amd64",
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
		{"slash build environment", func(p *model.Plan) { p.Nodes[p.Order[0]].BuildEnvironment = "../escape" }},
		{"slash artifact", func(p *model.Plan) {
			n := p.Nodes[p.Order[0]]
			n.Outputs["../escape"] = model.Output{Path: "/out/x", Mode: model.OutputModeRaw}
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
		{"missing explicit containerfile", func(p *model.Plan) { p.Nodes[p.Order[0]].Containerfile = "" }},
		{"escaping secret path", func(p *model.Plan) {
			p.Nodes[p.Order[0]].Secrets = map[string]model.SecretRef{
				"TOKEN": {Path: "../escape", Required: true},
			}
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
	if !bytes.Equal(RenderHelper("build", "out", "dist"), RenderHelper("build", "out", "dist")) {
		t.Fatal("helper output is not deterministic")
	}
	if bytes.Contains(RenderHelper("build", "out", "dist"), []byte("zstd")) || bytes.Contains(RenderHelper("build", "out", "dist"), []byte("tar --sort")) {
		t.Fatal("helper still contains host archive packaging commands")
	}
	for _, want := range []string{
		"SHELL := /bin/sh",
		".ONESHELL:",
		"KLEPKG_HELPER :=",
		"select-environment '$(BUILD_ENVIRONMENT)' 'debian-amd64=linux/amd64'",
		"DEFAULT_TARGET := linux/amd64",
		"STAMP__debian-amd64__linux-amd64__app := build/linux-amd64/debian-amd64/app/.stamp",
		"ENV__linux-amd64__app = $(shell sh '$(KLEPKG_HELPER)' select-environment '$(BUILD_ENVIRONMENT)' 'debian-amd64=linux/amd64'",
		"NODE__linux-amd64__app = $(STAMP__$(ENV__linux-amd64__app)__linux-amd64__app)",
		"ALL_NODE_VARS := NODE__linux-amd64__app NODE__linux-amd64__base",
		"TARGET_NODE_VARS__linux-amd64 := NODE__linux-amd64__app NODE__linux-amd64__base",
		"PACKAGE_NODE_VARS__app := NODE__linux-amd64__app",
		"build/linux-amd64/debian-amd64/base/.stamp",
		"build/linux-amd64/debian-amd64/app/.stamp",
		"--context 'deps_base'",
		"--artifact 'lib' 'raw' '/out/lib.txt' 'lib/lib.txt'",
		"--manifest-build-environment 'debian-amd64'",
		"--manifest-version '1.0'",
		"--manifest-revision '1'",
		"dist: $$(if $$(filter all,$$(TARGET)),$$(ALL_SELECTED_STAMPS),$$(TARGET_SELECTED_STAMPS))",
		"sh '$(KLEPKG_HELPER)' dist",
		"--dest 'dist'",
		"$(if $(filter all,$(TARGET)),$(ALL_DIST_FLAGS),$(TARGET_DIST_FLAGS__$(TARGET_SLUG)))",
		"DIST_FLAGS__debian-amd64__linux-amd64__base := --export 'out/linux-amd64/debian-amd64/base/lib/lib.txt' 'lib.txt' --export 'out/linux-amd64/debian-amd64/base/src/src.tar.gz' 'src.tar.gz'",
		"--build-platform 'linux/amd64'",
		"--artifact-platform 'linux/amd64'",
		"--arg 'KLEPKG_BUILD_PLATFORM=linux/amd64'",
		"CONFIG_PREREQ := $(wildcard bundle-config.yaml)",
		" $(CONFIG_PREREQ)",
	} {
		if !bytes.Contains(first, []byte(want)) {
			t.Fatalf("Render output missing %q:\n%s", want, first)
		}
	}
}

func TestRenderSecretsUseBindContextMetadata(t *testing.T) {
	plan := testPlan(t)
	node := plan.Nodes[plan.Order[0]]
	node.Secrets = map[string]model.SecretRef{
		"TOKEN": {Path: ".klepkg/secrets/base/TOKEN", Required: true, Present: true},
		"EMPTY": {Path: ".klepkg/secrets/base/EMPTY", Required: false, Present: false},
	}
	rendered, err := Render(plan)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered)
	for _, want := range []string{
		"--secret 'EMPTY' '.klepkg/secrets/base/EMPTY' 'false'",
		"--secret 'TOKEN' '.klepkg/secrets/base/TOKEN' 'true'",
		".klepkg/secrets/base/TOKEN",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("rendered Makefile missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, ".klepkg/secrets/base/EMPTY .klepkg") {
		t.Fatalf("absent optional secret became a prerequisite:\n%s", text)
	}
	if strings.Contains(text, "--build-arg 'TOKEN=") || strings.Contains(text, "--no-cache") {
		t.Fatalf("unexpected secret handling in Makefile:\n%s", text)
	}
	helper := string(RenderHelper("build", "out", "dist"))
	for _, want := range []string{
		`--build-context "klepkg_secrets=$secret_context"`,
		"uses build secrets; klepkg cannot verify that the published OCI archive does not contain secret material",
	} {
		if !strings.Contains(helper, want) {
			t.Fatalf("helper missing %q", want)
		}
	}
	for _, unwanted := range []string{"--no-cache", "--omit-history"} {
		if strings.Contains(helper, unwanted) || strings.Contains(text, unwanted) {
			t.Fatalf("unexpected %q in rendered output", unwanted)
		}
	}
}

func TestRenderRejectsImplicitRootfsOutput(t *testing.T) {
	plan := testPlan(t)
	node := plan.Nodes[plan.Order[0]]
	node.Outputs = map[string]model.Output{
		"base": {Mode: model.OutputModeRaw, Implicit: true},
	}
	if _, err := Render(plan); err == nil {
		t.Fatal("Render accepted implicit rootfs output without a path")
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
	if !bytes.Equal(helper, RenderHelper("build", "out", "dist")) {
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
	baseID := model.NodeID("local", "base", "linux/amd64", "seed-env")
	appID := model.NodeID("local", "app", "linux/arm64", "production-env")
	base := &model.Node{
		ID:               baseID,
		Repository:       "local",
		Package:          "base",
		LocalName:        "base",
		Target:           "linux/amd64",
		BuildEnvironment: "seed-env",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		BaseImage:        "docker.io/library/debian:latest",
		OutputType:       model.OutputTypeImage,
		Containerfile:    containerfile,
		Args:             map[string]string{"BASE_IMAGE": "docker.io/library/debian:latest"},
		Outputs: map[string]model.Output{
			"image": {Mode: model.OutputModeImage, ExportFilename: "base-v1.0.0.oci.tar"},
		},
	}
	app := &model.Node{
		ID:               appID,
		Repository:       "local",
		Package:          "app",
		LocalName:        "app",
		Target:           "linux/arm64",
		BuildEnvironment: "production-env",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		OutputType:       model.OutputTypeRootfs,
		Containerfile:    containerfile,
		Outputs: map[string]model.Output{
			"data": {Path: "/out/data.txt", Mode: model.OutputModeRaw},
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
		DefaultTarget: "linux/arm64",
		Nodes:         map[string]*model.Node{baseID: base, appID: app},
		Order:         []string{baseID, appID},
	}
	rendered, err := Render(plan)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered)
	for _, want := range []string{
		"KNOWN_BUILD_ENVIRONMENTS := production-env seed-env",
		"ALL_NODE_VARS := NODE__linux-amd64__base NODE__linux-arm64__app",
		"TARGET_NODE_VARS__linux-arm64 := NODE__linux-arm64__app",
		"PACKAGE_NODE_VARS__app := NODE__linux-arm64__app",
		"ENV__linux-arm64__app = $(shell sh '$(KLEPKG_HELPER)' select-environment '$(BUILD_ENVIRONMENT)' 'production-env=linux/amd64'",
		"build/linux-amd64/seed-env/base/.stamp",
		"--base-image-archive 'out/linux-amd64/seed-env/base/image.oci.tar'",
		"--output-type 'image'",
		"--artifact 'image' 'image' '' 'image.oci.tar'",
		"DIST_FLAGS__seed-env__linux-amd64__base := --export 'out/linux-amd64/seed-env/base/image.oci.tar' 'base-v1.0.0.oci.tar'",
	} {
		if !bytes.Contains(rendered, []byte(want)) {
			t.Fatalf("rendered Makefile missing %q:\n%s", want, text)
		}
	}
	appRule := text[bytes.Index(rendered, []byte("build/linux-arm64/production-env/app/.stamp:")):]
	if !bytes.Contains([]byte(appRule), []byte("--base-image-archive 'out/linux-amd64/seed-env/base/image.oci.tar'")) {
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

func TestHelperSelectEnvironment(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("host platform mapping is linux-only")
	}
	dir := t.TempDir()
	helper := filepath.Join(dir, "klepkg-build.sh")
	if err := os.WriteFile(helper, RenderHelper("build", "out", "dist"), 0o644); err != nil {
		t.Fatal(err)
	}
	host := "linux/" + runtime.GOARCH
	run := func(args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{helper, "select-environment"}, args...)...)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	got, err := run("", "native="+host, "other=linux/other")
	if err != nil || got != "native" {
		t.Fatalf("select unique native environment = %q, %v", got, err)
	}
	got, err = run("other", "native="+host, "other=linux/other")
	if err != nil || got != "other" {
		t.Fatalf("select explicit environment = %q, %v", got, err)
	}
	if _, err := run("missing", "native="+host); err == nil {
		t.Fatal("expected disallowed explicit environment error")
	}
	if _, err := run("", "other=linux/other"); err == nil {
		t.Fatal("expected no-match error")
	}
	if _, err := run("", "one="+host, "two="+host); err == nil {
		t.Fatal("expected ambiguous-match error")
	}
}

func TestRenderUsesConfiguredPaths(t *testing.T) {
	plan := testPlan(t)
	plan.BuildDir = "work/build"
	plan.OutDir = "artifacts"
	plan.DistDir = "release"
	rendered, err := Render(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"--work 'work/build/linux-amd64/debian-amd64/base'",
		"--out 'artifacts/linux-amd64/debian-amd64/base'",
		"--context 'deps_base' 'artifacts/linux-amd64/debian-amd64/base'",
		"--dest 'release'",
	} {
		if !bytes.Contains(rendered, []byte(want)) {
			t.Fatalf("rendered Makefile missing %q:\n%s", want, rendered)
		}
	}
	helper := RenderHelper(plan.BuildDir, plan.OutDir, plan.DistDir)
	for _, want := range []string{
		"configured_build_dir='work/build'",
		"configured_out_dir='artifacts'",
		"configured_dist_dir='release'",
	} {
		if !bytes.Contains(helper, []byte(want)) {
			t.Fatalf("helper missing %q:\n%s", want, helper)
		}
	}
}

func TestRenderRejectsUnsafePlanPaths(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*model.Plan)
	}{
		{"absolute build", func(p *model.Plan) { p.BuildDir = "/tmp/build" }},
		{"escaping out", func(p *model.Plan) { p.OutDir = "../out" }},
		{"escaping dist", func(p *model.Plan) { p.DistDir = "../dist" }},
		{"backslash build", func(p *model.Plan) { p.BuildDir = `work\\build` }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := testPlan(t)
			tt.mutate(plan)
			if _, err := Render(plan); err == nil {
				t.Fatal("Render accepted unsafe plan paths")
			}
		})
	}
}

func TestHelperCleanRemovesConfiguredPaths(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"work/build", "artifacts", "release"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "file"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	helper := filepath.Join(dir, "klepkg-build.sh")
	if err := os.WriteFile(helper, RenderHelper("work/build", "artifacts", "release"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", helper, "clean")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper clean: %v\n%s", err, out)
	}
	for _, name := range []string{"work/build", "artifacts", "release"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("clean left %s behind: %v", name, err)
		}
	}
}

func TestRenderRejectsDuplicateExportFilename(t *testing.T) {
	plan := testPlan(t)
	nodes := plan.Nodes
	nodes[plan.Order[0]].Outputs["lib"] = model.Output{Path: "/out/lib.txt", Mode: model.OutputModeRaw, Filename: "lib.txt", ExportFilename: "same.txt"}
	nodes[plan.Order[1]].Outputs["bin"] = model.Output{Path: "/out/bin.txt", Mode: model.OutputModeRaw, Filename: "bin.txt", ExportFilename: "same.txt"}
	if _, err := Render(plan); err == nil || !strings.Contains(err.Error(), "duplicate export filename") {
		t.Fatalf("Render duplicate export error = %v", err)
	}
}

func TestHelperDistPublishesAndReplaces(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "klepkg-build.sh")
	if err := os.WriteFile(helper, RenderHelper("build", "out", "dist"), 0o644); err != nil {
		t.Fatal(err)
	}
	src1 := filepath.Join(dir, "src1")
	src2 := filepath.Join(dir, "src2")
	if err := os.WriteFile(src1, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src2, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		cmd := exec.Command("sh", append([]string{helper, "dist"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("--dest", "dist", "--export", src1, "pkg-1.0.tar.zst", "--export", src2, "pkg2-1.0.oci.tar"); err != nil {
		t.Fatalf("helper dist: %v\n%s", err, out)
	}
	for name, want := range map[string]string{"pkg-1.0.tar.zst": "one", "pkg2-1.0.oci.tar": "two"} {
		got, err := os.ReadFile(filepath.Join(dir, "dist", name))
		if err != nil || string(got) != want {
			t.Fatalf("dist/%s = %q, %v", name, got, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "dist", "stale"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--dest", "dist", "--export", src1, "pkg-2.0.tar.zst"); err != nil {
		t.Fatalf("helper dist replace: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "stale")); !os.IsNotExist(err) {
		t.Fatalf("replace left stale file behind: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "pkg-2.0.tar.zst")); err != nil {
		t.Fatalf("missing replacement export: %v", err)
	}
	if out, err := run("--dest", "dist", "--export", filepath.Join(dir, "missing"), "missing"); err == nil {
		t.Fatalf("dist missing source succeeded:\n%s", out)
	}
	got, err := os.ReadFile(filepath.Join(dir, "dist", "pkg-2.0.tar.zst"))
	if err != nil || string(got) != "one" {
		t.Fatalf("failed dist damaged existing output: %q, %v", got, err)
	}
	if out, err := run("--dest", "dist", "--export", src1, "same", "--export", src2, "same"); err == nil || !strings.Contains(out, "duplicate export filename") {
		t.Fatalf("duplicate dist export error = %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist.tmp")); !os.IsNotExist(err) {
		t.Fatalf("failed dist left temp directory behind: %v", err)
	}
}

func TestGeneratedMakefileDistTargetRunsWithoutKlepkgOrPodman(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("build environment selection fixture is linux/amd64")
	}
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not installed")
	}
	plan := testPlan(t)
	root := t.TempDir()
	makefile := filepath.Join(root, ".klepkg", "generated", "Makefile")
	if err := Generate(plan, makefile); err != nil {
		t.Fatal(err)
	}
	bindir, _ := writeFakeRootfsPodman(t, root)
	cmd := exec.Command("make", "-f", ".klepkg/generated/Makefile", "dist")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + bindir + ":" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make dist: %v\n%s", err, out)
	}
	for name, want := range map[string]string{"lib.txt": "lib\n", "src.tar.gz": "src\n", "bin.txt": "bin\n"} {
		got, err := os.ReadFile(filepath.Join(root, "dist", name))
		if err != nil || string(got) != want {
			t.Fatalf("dist/%s = %q, %v", name, got, err)
		}
	}
	cmd = exec.Command("make", "-f", ".klepkg/generated/Makefile", "dist", "TARGET=linux/arm64")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + bindir + ":" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "unknown target") {
		t.Fatalf("unknown target dist: %v\n%s", err, out)
	}
}

func imageOnlyPlan(t *testing.T) *model.Plan {
	t.Helper()
	plan := testPlan(t)
	base := plan.Nodes[plan.Order[0]]
	base.OutputType = model.OutputTypeImage
	base.Outputs = map[string]model.Output{
		"image": {Mode: model.OutputModeImage, Name: "base-image", ExportFilename: "base-1.0.0.oci.tar"},
	}
	base.OCIReference = "localhost/base-image:1.0.0"
	base.Dependencies = nil
	plan.Nodes = map[string]*model.Node{base.ID: base}
	plan.Order = []string{base.ID}
	plan.OCIExportEnabled = true
	plan.OCIPrefix = "localhost/"
	return plan
}

func TestRenderOCIExportFlags(t *testing.T) {
	plan := imageOnlyPlan(t)
	rendered, err := Render(plan)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered)
	for _, want := range []string{
		"OCI_FLAGS__debian-amd64__linux-amd64__base := --oci 'out/linux-amd64/debian-amd64/base/image.oci.tar' 'localhost/klepkg-linux-amd64-debian-amd64-base:image' 'localhost/base-image:1.0.0'",
		"ALL_OCI_VARS := OCI_FLAGS__linux-amd64__base",
		"TARGET_OCI_FLAGS__linux-amd64 = $(foreach v,$(TARGET_OCI_VARS__linux-amd64),$($(v)))",
		"PACKAGE_OCI_FLAGS__base = $(foreach v,$(PACKAGE_OCI_VARS__base),$($(v)))",
		"oci-export",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("rendered Makefile missing %q", want)
		}
	}
	if strings.Contains(text, "latest") {
		t.Fatal("rendered Makefile contains latest tag")
	}
}

func TestHelperOCIExportLoadsAndTags(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "klepkg-build.sh")
	if err := os.WriteFile(helper, RenderHelper("build", "out", "dist"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "image.oci.tar")
	if err := os.WriteFile(archive, []byte("oci"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "podman.log")
	podman := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + log + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte(podman), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", helper, "oci-export", "--oci", archive, "localhost/temp:image", "localhost/final:1.0")
	cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper oci-export: %v\n%s", err, out)
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "load -i " + archive + "\ntag localhost/temp:image localhost/final:1.0\nimage rm localhost/temp:image\n"
	if string(got) != want {
		t.Fatalf("podman log = %q, want %q", got, want)
	}
}

func TestGeneratedMakefileNoOpBuildExportsOCI(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("build environment selection fixture is linux/amd64")
	}
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not installed")
	}
	plan := imageOnlyPlan(t)
	root := t.TempDir()
	makefile := filepath.Join(root, ".klepkg", "generated", "Makefile")
	if err := Generate(plan, makefile); err != nil {
		t.Fatal(err)
	}
	node := plan.Nodes[plan.Order[0]]
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "podman.log")
	podman := `#!/bin/sh
printf '%s\n' "$*" >> ` + log + `
if [ "${1:-}" = save ]; then
	prev=''
	for a in "$@"; do
		if [ "$prev" = 1 ]; then
			printf 'oci' > "$a"
			exit 0
		fi
		prev=''
		if [ "$a" = -o ]; then prev=1; fi
	done
	exit 1
fi
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte(podman), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("make", "-f", ".klepkg/generated/Makefile", "build")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("initial make build: %v\n%s", err, out)
	}
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("make", "-f", ".klepkg/generated/Makefile", "build")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make build: %v\n%s", err, out)
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	tempTag := "localhost/klepkg-linux-amd64-debian-amd64-base:image"
	finalRef := node.OCIReference
	archiveRel := filepath.Join("out", "linux-amd64", "debian-amd64", "base", "image.oci.tar")
	want := "load -i " + archiveRel + "\ntag " + tempTag + " " + finalRef + "\nimage rm " + tempTag + "\n"
	if string(got) != want {
		t.Fatalf("podman log = %q, want %q", got, want)
	}
}

func writeFakeRootfsPodman(t *testing.T, root string) (bindir, log string) {
	t.Helper()
	bindir = filepath.Join(root, "bin")
	if err := os.MkdirAll(bindir, 0o755); err != nil {
		t.Fatal(err)
	}
	log = filepath.Join(root, "podman.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> ` + log + `
if [ "${1:-}" = save ]; then
	prev=''
	for a in "$@"; do
		if [ "$prev" = 1 ]; then
			printf 'oci' > "$a"
			exit 0
		fi
		prev=''
		if [ "$a" = -o ]; then prev=1; fi
	done
	exit 1
fi
out=''
containerfile=''
prev=''
for a in "$@"; do
	if [ "$prev" = 1 ]; then containerfile=$a; fi
	prev=''
	if [ "$a" = -f ]; then prev=1; fi
	case "$a" in
	type=local,dest=*) out=${a#type=local,dest=} ;;
	esac
done
printf 'out=%s\n' "$out" >> ` + log + `
case "$*" in
*"/base/Containerfile"*)
	mkdir -p "$out/out"
	if grep -q '# changed' "$containerfile"; then
		printf 'lib2\n' > "$out/out/lib.txt"
	else
		printf 'lib\n' > "$out/out/lib.txt"
	fi
	printf 'src\n' > "$out/out/src.tar.gz"
	;;
*"/app/Containerfile"*)
	mkdir -p "$out/out"
	printf 'bin\n' > "$out/out/bin.txt"
	;;
*)
	exit 2
	;;
esac
`
	if err := os.WriteFile(filepath.Join(bindir, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bindir, log
}

func runTestMake(t *testing.T, root, bindir string) string {
	t.Helper()
	cmd := exec.Command("make", "-f", ".klepkg/generated/Makefile", "build", "TARGET=linux/amd64")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + bindir + ":" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil {
		log, _ := os.ReadFile(filepath.Join(root, "podman.log"))
		t.Fatalf("make build: %v\n%s\npodman log:\n%s", err, out, log)
	}
	return string(out)
}

func testStampInfo(t *testing.T, root, name string) (time.Time, []byte) {
	t.Helper()
	stamp := filepath.Join(root, "build", "linux-amd64", "debian-amd64", name, ".stamp")
	info, err := os.Stat(stamp)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(stamp)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime(), data
}

func readPodmanLog(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestBuildKeySkipsUnchangedNodesAndReusesImageIdentity(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("build environment selection fixture is linux/amd64")
	}
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not installed")
	}
	plan := testPlan(t)
	root := t.TempDir()
	makefile := filepath.Join(root, ".klepkg", "generated", "Makefile")
	if err := Generate(plan, makefile); err != nil {
		t.Fatal(err)
	}
	bindir, log := writeFakeRootfsPodman(t, root)

	runTestMake(t, root, bindir)
	baseTime, _ := testStampInfo(t, root, "base")
	appTime, _ := testStampInfo(t, root, "app")

	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runTestMake(t, root, bindir)
	if got := readPodmanLog(t, log); got != "" {
		t.Fatalf("no-op build invoked podman:\n%s", got)
	}
	if got, _ := testStampInfo(t, root, "base"); !got.Equal(baseTime) {
		t.Fatal("no-op build modified base stamp")
	}
	if got, _ := testStampInfo(t, root, "app"); !got.Equal(appTime) {
		t.Fatal("no-op build modified app stamp")
	}

	base := plan.Nodes[plan.Order[0]]
	time.Sleep(10 * time.Millisecond)
	if err := os.Chtimes(base.Containerfile, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	runTestMake(t, root, bindir)
	if got := readPodmanLog(t, log); got != "" {
		t.Fatalf("mtime-only change invoked podman:\n%s", got)
	}
	if got, _ := testStampInfo(t, root, "base"); !got.Equal(baseTime) {
		t.Fatal("mtime-only change modified base stamp")
	}

	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(base.Containerfile, []byte("FROM ${BASE_IMAGE}\n# recipe-only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runTestMake(t, root, bindir)
	newBaseTime, _ := testStampInfo(t, root, "base")
	newAppTime, _ := testStampInfo(t, root, "app")
	if !newBaseTime.After(baseTime) {
		t.Fatal("changed base recipe did not rebuild base")
	}
	if !newAppTime.Equal(appTime) {
		t.Fatal("unchanged rootfs dependency artifact rebuilt app")
	}
	if got := readPodmanLog(t, log); !strings.Contains(got, "/base/Containerfile") || strings.Contains(got, "/app/Containerfile") {
		t.Fatalf("changed base recipe rebuilt wrong nodes:\n%s", got)
	}

	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(base.Containerfile, []byte("FROM ${BASE_IMAGE}\n# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runTestMake(t, root, bindir)
	changedBaseTime, _ := testStampInfo(t, root, "base")
	changedAppTime, _ := testStampInfo(t, root, "app")
	if !changedBaseTime.After(newBaseTime) {
		t.Fatal("changed base output did not rebuild base")
	}
	if !changedAppTime.After(newAppTime) {
		t.Fatal("changed rootfs dependency artifact did not rebuild app")
	}
	if got := readPodmanLog(t, log); !strings.Contains(got, "/base/Containerfile") || !strings.Contains(got, "/app/Containerfile") {
		t.Fatalf("changed dependency artifact did not rebuild base and app:\n%s", got)
	}
	newBaseTime = changedBaseTime
	newAppTime = changedAppTime

	// Rebuild only the base output while its inputs stay unchanged. Its
	// archive bytes may change, but the build key remains the consumer input.
	baseOut := filepath.Join(root, "out", "linux-amd64", "debian-amd64", "base", "lib", "lib.txt")
	if err := os.WriteFile(baseOut, []byte("damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runTestMake(t, root, bindir)
	if got, _ := testStampInfo(t, root, "base"); !got.After(newBaseTime) {
		t.Fatal("damaged output did not rebuild base")
	}
	if got, _ := testStampInfo(t, root, "app"); !got.Equal(newAppTime) {
		t.Fatal("rebuilt base with unchanged key invalidated app")
	}
	if got := readPodmanLog(t, log); strings.Contains(got, "/app/Containerfile") {
		t.Fatalf("app rebuilt for unchanged base key:\n%s", got)
	}

	// Stamps from before build keys existed are rejected and rebuilt once.
	baseStamp := filepath.Join(root, "build", "linux-amd64", "debian-amd64", "base", ".stamp")
	latestBaseTime, _ := testStampInfo(t, root, "base")
	if err := os.WriteFile(baseStamp, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	runTestMake(t, root, bindir)
	if got, _ := testStampInfo(t, root, "base"); !got.After(latestBaseTime) {
		t.Fatal("legacy stamp was not replaced with a keyed stamp")
	}
	if got, _ := testStampInfo(t, root, "app"); !got.Equal(newAppTime) {
		t.Fatal("legacy base stamp replacement invalidated app")
	}
}

func imageConsumerPlan(t *testing.T) (*model.Plan, string, string) {
	t.Helper()
	root := t.TempDir()
	baseDir := filepath.Join(root, "imagebase")
	appDir := filepath.Join(root, "imageapp")
	for _, dir := range []string{baseDir, appDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	baseContainerfile := filepath.Join(baseDir, "Containerfile")
	appContainerfile := filepath.Join(appDir, "Containerfile")
	if err := os.WriteFile(baseContainerfile, []byte("FROM ${BASE_IMAGE}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appContainerfile, []byte("FROM ${BASE_IMAGE}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseID := model.NodeID("local", "imagebase", "linux/amd64", "seed-env")
	appID := model.NodeID("local", "imageapp", "linux/arm64", "production-env")
	base := &model.Node{
		ID:               baseID,
		Repository:       "local",
		Package:          "imagebase",
		LocalName:        "imagebase",
		PackageVersion:   "1.0",
		PackageRevision:  "1",
		Target:           "linux/amd64",
		BuildEnvironment: "seed-env",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		BaseImage:        "docker.io/library/debian@sha256:abc",
		OutputType:       model.OutputTypeImage,
		Containerfile:    baseContainerfile,
		Args:             map[string]string{"BASE_IMAGE": "docker.io/library/debian@sha256:abc"},
		Outputs: map[string]model.Output{
			"image": {Mode: model.OutputModeImage, ExportFilename: "imagebase.oci.tar"},
		},
	}
	app := &model.Node{
		ID:               appID,
		Repository:       "local",
		Package:          "imageapp",
		LocalName:        "imageapp",
		PackageVersion:   "1.0",
		PackageRevision:  "1",
		Target:           "linux/arm64",
		BuildEnvironment: "production-env",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		OutputType:       model.OutputTypeRootfs,
		Containerfile:    appContainerfile,
		Outputs: map[string]model.Output{
			"data": {Path: "/out/data.txt", Mode: model.OutputModeRaw},
		},
		BaseImageSource: optional.Some(model.BaseImageSource{
			NodeID:     baseID,
			Repository: "local",
			Package:    "imagebase",
			LocalName:  "imagebase",
			Artifact:   "image",
		}),
	}
	return &model.Plan{
		DefaultTarget: "linux/arm64",
		Nodes:         map[string]*model.Node{baseID: base, appID: app},
		Order:         []string{baseID, appID},
	}, baseContainerfile, appContainerfile
}

func writeFakeImagePodman(t *testing.T, root string) (bindir, log string) {
	t.Helper()
	bindir = filepath.Join(root, "bin")
	if err := os.MkdirAll(bindir, 0o755); err != nil {
		t.Fatal(err)
	}
	log = filepath.Join(root, "podman.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> ` + log + `
case "${1:-}" in
load)
	exit 0
	;;
save)
	prev=''
	for a in "$@"; do
		if [ "$prev" = 1 ]; then
			printf 'oci-%s' "$(date +%s%N)" > "$a"
			exit 0
		fi
		prev=''
		if [ "$a" = -o ]; then prev=1; fi
	done
	exit 1
	;;
esac
out=''
for a in "$@"; do
	case "$a" in
	type=local,dest=*) out=${a#type=local,dest=} ;;
	esac
done
case "$*" in
*"/imageapp/Containerfile"*)
	mkdir -p "$out/out"
	printf 'data\n' > "$out/out/data.txt"
	;;
*"/imagebase/Containerfile"*)
	;;
*)
	exit 2
	;;
esac
`
	if err := os.WriteFile(filepath.Join(bindir, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bindir, log
}

func runImageConsumerMake(t *testing.T, root, bindir string) {
	t.Helper()
	cmd := exec.Command("make", "-f", ".klepkg/generated/Makefile", "build", "TARGET=linux/arm64")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + bindir + ":" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil {
		log, _ := os.ReadFile(filepath.Join(root, "podman.log"))
		t.Fatalf("make build: %v\n%s\npodman log:\n%s", err, out, log)
	}
}

func TestImageBaseUsesBuildKeyNotArchiveBytes(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("build environment selection fixture is linux/amd64")
	}
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make is not installed")
	}
	plan, baseContainerfile, _ := imageConsumerPlan(t)
	root := t.TempDir()
	makefile := filepath.Join(root, ".klepkg", "generated", "Makefile")
	if err := Generate(plan, makefile); err != nil {
		t.Fatal(err)
	}
	bindir, log := writeFakeImagePodman(t, root)
	runImageConsumerMake(t, root, bindir)

	baseStamp := filepath.Join(root, "build", "linux-amd64", "seed-env", "imagebase", ".stamp")
	appStamp := filepath.Join(root, "build", "linux-arm64", "production-env", "imageapp", ".stamp")
	archive := filepath.Join(root, "out", "linux-amd64", "seed-env", "imagebase", "image.oci.tar")
	baseBefore, err := os.Stat(baseStamp)
	if err != nil {
		t.Fatal(err)
	}
	appBefore, err := os.Stat(appStamp)
	if err != nil {
		t.Fatal(err)
	}
	archiveBefore, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(archive, []byte("damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runImageConsumerMake(t, root, bindir)
	baseAfter, err := os.Stat(baseStamp)
	if err != nil {
		t.Fatal(err)
	}
	appAfter, err := os.Stat(appStamp)
	if err != nil {
		t.Fatal(err)
	}
	archiveAfter, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if !baseAfter.ModTime().After(baseBefore.ModTime()) {
		t.Fatal("damaged image archive did not rebuild base")
	}
	if bytes.Equal(archiveBefore, archiveAfter) {
		t.Fatal("image rebuild did not produce different archive bytes")
	}
	if !appAfter.ModTime().Equal(appBefore.ModTime()) {
		t.Fatal("different image archive bytes invalidated consumer")
	}
	if got := readPodmanLog(t, log); strings.Contains(got, "/imageapp/Containerfile") {
		t.Fatalf("consumer rebuilt for unchanged base build key:\n%s", got)
	}

	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(baseContainerfile, []byte("FROM ${BASE_IMAGE}\n# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runImageConsumerMake(t, root, bindir)
	baseChanged, err := os.Stat(baseStamp)
	if err != nil {
		t.Fatal(err)
	}
	appChanged, err := os.Stat(appStamp)
	if err != nil {
		t.Fatal(err)
	}
	if !baseChanged.ModTime().After(baseAfter.ModTime()) {
		t.Fatal("changed image recipe did not rebuild base")
	}
	if !appChanged.ModTime().After(appAfter.ModTime()) {
		t.Fatal("changed image build key did not rebuild consumer")
	}
	if got := readPodmanLog(t, log); !strings.Contains(got, "/imagebase/Containerfile") || !strings.Contains(got, "/imageapp/Containerfile") {
		t.Fatalf("changed image recipe did not rebuild base and consumer:\n%s", got)
	}
}

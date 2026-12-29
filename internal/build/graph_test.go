package build

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toliak/klepkg/internal/graph"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/optional"
)

func TestPlanGraphMapsSelectedNodesArtifactsAndEdges(t *testing.T) {
	baseID := model.NodeID("local", "base-image", "linux/amd64", "debian-amd64")
	libID := model.NodeID("local", "lib", "linux/amd64", "musl-amd64")
	appID := model.NodeID("local", "app", "linux/amd64", "debian-amd64")
	base := &nodeData{
		Node: &model.Node{
			ID:               baseID,
			Repository:       "local",
			Package:          "base-image",
			LocalName:        "base-image",
			Target:           "linux/amd64",
			BuildEnvironment: "debian-amd64",
			BuildPlatform:    "linux/amd64",
			OutputType:       model.OutputTypeImage,
			OCIReference:     "localhost/base-image:image",
		},
		Artifacts: []artifactSpec{{Name: "image", Mode: model.OutputModeImage, ExportName: "image.oci.tar"}},
	}
	lib := &nodeData{
		Node: &model.Node{
			ID:               libID,
			Repository:       "local",
			Package:          "lib",
			LocalName:        "lib",
			Target:           "linux/amd64",
			BuildEnvironment: "musl-amd64",
			BuildPlatform:    "linux/amd64",
			OutputType:       model.OutputTypeRootfs,
		},
		Artifacts: []artifactSpec{{Name: "lib", Mode: model.OutputModeRaw, ExportName: "lib.a"}},
	}
	app := &nodeData{
		Node: &model.Node{
			ID:               appID,
			Repository:       "local",
			Package:          "app",
			LocalName:        "app",
			Target:           "linux/amd64",
			BuildEnvironment: "debian-amd64",
			BuildPlatform:    "linux/amd64",
			OutputType:       model.OutputTypeRootfs,
			BaseImageSource: optional.Some(model.BaseImageSource{
				NodeID:   baseID,
				Artifact: "image",
			}),
		},
		Artifacts: []artifactSpec{
			{Name: "bin", Mode: model.OutputModeRaw, ExportName: "bin.txt"},
			{Name: "docs", Mode: model.OutputModeRaw, ExportName: "docs.txt"},
		},
		Deps: []depSpec{{
			Ref:        model.ArtifactRef{NodeID: libID, Artifact: "lib"},
			Dependency: "runtime",
		}},
	}
	sel := &selection{
		Roots: []*nodeData{app},
		Nodes: []*nodeData{lib, base, app},
	}
	view, err := planGraph(sel)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Targets) != 1 || view.Targets[0].Platform != "linux/amd64" {
		t.Fatalf("targets = %#v", view.Targets)
	}
	artifacts := view.Targets[0].Artifacts
	if len(artifacts) != 2 || artifacts[0].Artifact != "bin" || artifacts[1].Artifact != "docs" {
		t.Fatalf("target artifacts = %#v", artifacts)
	}
	if len(view.Nodes) != 3 {
		t.Fatalf("nodes = %#v", view.Nodes)
	}
	roots := 0
	for _, node := range view.Nodes {
		if node.ID == appID {
			if !node.Root {
				t.Fatal("requested node is not marked as root")
			}
			roots++
		} else if node.Root {
			t.Fatalf("dependency %q marked as root", node.ID)
		}
	}
	if roots != 1 {
		t.Fatalf("root count = %d", roots)
	}
	if len(view.Edges) != 2 {
		t.Fatalf("edges = %#v", view.Edges)
	}
	var artifactEdge, baseEdge *graph.Edge
	for i := range view.Edges {
		edge := &view.Edges[i]
		switch edge.Kind {
		case graph.EdgeArtifact:
			artifactEdge = edge
		case graph.EdgeBaseImage:
			baseEdge = edge
		}
	}
	if artifactEdge == nil || artifactEdge.From != libID || artifactEdge.To != appID ||
		artifactEdge.Artifact != "lib" || artifactEdge.Alias != "runtime" || !artifactEdge.CrossEnvironment {
		t.Fatalf("artifact edge = %#v", artifactEdge)
	}
	if baseEdge == nil || baseEdge.From != baseID || baseEdge.To != appID ||
		baseEdge.Artifact != "image" || baseEdge.Alias != "" || baseEdge.CrossEnvironment {
		t.Fatalf("base edge = %#v", baseEdge)
	}
}

func TestPlanGraphRejectsUnselectedDependency(t *testing.T) {
	appID := model.NodeID("local", "app", "linux/amd64", "debian-amd64")
	app := &nodeData{
		Node: &model.Node{
			ID:               appID,
			Repository:       "local",
			Package:          "app",
			LocalName:        "app",
			Target:           "linux/amd64",
			BuildEnvironment: "debian-amd64",
			BuildPlatform:    "linux/amd64",
		},
		Deps: []depSpec{{
			Ref:        model.ArtifactRef{NodeID: "missing", Artifact: "lib"},
			Dependency: "lib",
		}},
	}
	_, err := planGraph(&selection{Roots: []*nodeData{app}, Nodes: []*nodeData{app}})
	if err == nil || !strings.Contains(err.Error(), "unknown node") {
		t.Fatalf("error = %v", err)
	}
}

func TestPlanWritesRequestedGraphAndKeepsTextPlan(t *testing.T) {
	root := t.TempDir()
	plan := newTestPlan(t, root)
	graphPath := filepath.Join(root, "plan.svg")
	var out bytes.Buffer
	ex := Executor{Stdout: &out, Stderr: &bytes.Buffer{}}
	if err := ex.Plan(plan, Options{Package: "app", Target: "linux/amd64", Graph: graphPath}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"<svg ",
		"target linux/amd64",
		"target artifacts:",
		"app/bin -&gt; bin.txt",
		"REQUESTED",
		">lib</text>",
		">src</text>",
		"edge-artifact",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("graph missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "FOO") || strings.Contains(text, "bar") {
		t.Fatalf("graph leaked build arguments:\n%s", text)
	}
	for _, want := range []string{
		"node local:base@linux/amd64@debian-amd64",
		"node local:app@linux/amd64@debian-amd64",
		"build plan: 2 node(s)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("text plan missing %q:\n%s", want, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(root, "build")); !os.IsNotExist(err) {
		t.Fatalf("plan with graph created build state: %v", err)
	}

	secondPath := filepath.Join(root, "second.svg")
	out.Reset()
	if err := ex.Plan(plan, Options{Package: "app", Target: "linux/amd64", Graph: secondPath}); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(secondPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(second) {
		t.Fatal("plan graph output is not deterministic")
	}
}

func TestPlanRejectsPNGGraphWithoutPrintingPlan(t *testing.T) {
	root := t.TempDir()
	plan := newTestPlan(t, root)
	graphPath := filepath.Join(root, "plan.png")
	var out bytes.Buffer
	ex := Executor{Stdout: &out, Stderr: &bytes.Buffer{}}
	err := ex.Plan(plan, Options{Graph: graphPath})
	if err == nil || !strings.Contains(err.Error(), "only SVG") {
		t.Fatalf("error = %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("failed graph write still printed the plan:\n%s", out.String())
	}
	if _, err := os.Stat(graphPath); !os.IsNotExist(err) {
		t.Fatalf("PNG output was created: %v", err)
	}
}

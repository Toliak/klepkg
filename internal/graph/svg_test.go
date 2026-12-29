package graph

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testGraph() *Graph {
	return &Graph{
		Targets: []Target{
			{
				Platform: "linux/amd64",
				Artifacts: []TargetArtifact{
					{NodeID: "app-amd64", Package: "app", Artifact: "docs", ExportName: "docs.txt", Mode: "raw"},
					{NodeID: "app-amd64", Package: "app", Artifact: "bin", ExportName: "bin.txt", Mode: "raw"},
				},
			},
			{
				Platform: "linux/arm64",
				Artifacts: []TargetArtifact{
					{NodeID: "app-arm64", Package: "app", Artifact: "bin", ExportName: "bin.txt", Mode: "raw"},
				},
			},
		},
		Nodes: []Node{
			{
				ID:               "app-amd64",
				Repository:       "local",
				Package:          "app",
				LocalName:        "app",
				Target:           "linux/amd64",
				BuildEnvironment: "debian-amd64",
				BuildPlatform:    "linux/amd64",
				OutputType:       "rootfs",
				Artifacts: []Artifact{
					{Name: "bin", Mode: "raw"},
					{Name: "docs", Mode: "raw"},
				},
				Root: true,
			},
			{
				ID:               "lib-amd64",
				Repository:       "local",
				Package:          "lib",
				LocalName:        "lib",
				Target:           "linux/amd64",
				BuildEnvironment: "musl-amd64",
				BuildPlatform:    "linux/amd64",
				OutputType:       "rootfs",
				Artifacts:        []Artifact{{Name: "lib", Mode: "raw"}},
			},
			{
				ID:               "base-image-amd64",
				Repository:       "local",
				Package:          "base-image",
				LocalName:        "base-image",
				Target:           "linux/amd64",
				BuildEnvironment: "debian-amd64",
				BuildPlatform:    "linux/amd64",
				OutputType:       "image",
				Artifacts:        []Artifact{{Name: "image", Mode: "image"}},
				OCIReference:     "localhost/base-image:image",
			},
			{
				ID:               "app-arm64",
				Repository:       "local",
				Package:          "app",
				LocalName:        "app",
				Target:           "linux/arm64",
				BuildEnvironment: "debian-arm64",
				BuildPlatform:    "linux/amd64",
				OutputType:       "rootfs",
				Artifacts:        []Artifact{{Name: "bin", Mode: "raw"}},
				Root:             true,
			},
		},
		Edges: []Edge{
			{From: "lib-amd64", To: "app-amd64", Kind: EdgeArtifact, Artifact: "lib", Alias: "runtime", CrossEnvironment: true},
			{From: "base-image-amd64", To: "app-amd64", Kind: EdgeBaseImage, Artifact: "image"},
		},
	}
}

func TestRenderSVGDeterministicAndComplete(t *testing.T) {
	g := testGraph()
	first, err := RenderSVG(g)
	if err != nil {
		t.Fatal(err)
	}
	second, err := RenderSVG(g)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("rendering the same graph twice produced different SVG")
	}
	if err := xml.Unmarshal(first, &struct{}{}); err != nil {
		t.Fatalf("SVG is not well-formed XML: %v", err)
	}

	text := string(first)
	for _, want := range []string{
		"<svg ",
		"target linux/amd64",
		"target linux/arm64",
		"target artifacts:",
		"app/bin -&gt; bin.txt",
		"app/docs -&gt; docs.txt",
		"runtime",
		"(as runtime)",
		"cross-env",
		"base image: image",
		"REQUESTED",
		"OCI: localhost/base-image:image",
		"rootfs",
		"IMAGE",
		"edge-artifact",
		"edge-base",
		"arrow-base",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("SVG missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "<script") {
		t.Fatal("SVG contains a script element")
	}

	reversed := testGraph()
	for i, j := 0, len(reversed.Nodes)-1; i < j; i, j = i+1, j-1 {
		reversed.Nodes[i], reversed.Nodes[j] = reversed.Nodes[j], reversed.Nodes[i]
	}
	for i, j := 0, len(reversed.Edges)-1; i < j; i, j = i+1, j-1 {
		reversed.Edges[i], reversed.Edges[j] = reversed.Edges[j], reversed.Edges[i]
	}
	reordered, err := RenderSVG(reversed)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(reordered) {
		t.Fatal("SVG changed when input nodes and edges were reordered")
	}
}

func TestRenderSVGEscapesText(t *testing.T) {
	g := &Graph{
		Targets: []Target{{
			Platform: "linux/amd64",
			Artifacts: []TargetArtifact{{
				NodeID: "node", Package: `app <x> & "y"`, Artifact: `bin<&>`, ExportName: `bin<&>`,
			}},
		}},
		Nodes: []Node{{
			ID:               "node",
			Repository:       "local",
			Package:          "app",
			LocalName:        `app <x> & "y"`,
			Target:           "linux/amd64",
			BuildEnvironment: "debian-amd64",
			BuildPlatform:    "linux/amd64",
			OutputType:       "rootfs",
			Artifacts:        []Artifact{{Name: `bin<&>`, Mode: "raw"}},
			Root:             true,
		}},
	}
	data, err := RenderSVG(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := xml.Unmarshal(data, &struct{}{}); err != nil {
		t.Fatalf("SVG with special characters is not well-formed XML: %v", err)
	}
	text := string(data)
	if strings.Contains(text, `<x>`) || strings.Contains(text, `bin<&>`) {
		t.Fatalf("SVG contains unescaped text:\n%s", text)
	}
	for _, want := range []string{"&lt;x&gt;", "&amp;", "&#34;y&#34;"} {
		if !strings.Contains(text, want) {
			t.Fatalf("SVG missing escaped sequence %q:\n%s", want, text)
		}
	}
}

func TestRenderSVGRejectsCycleAndUnknownNodes(t *testing.T) {
	cycle := &Graph{
		Targets: []Target{{Platform: "linux/amd64"}},
		Nodes: []Node{
			{ID: "a", Target: "linux/amd64"},
			{ID: "b", Target: "linux/amd64"},
		},
		Edges: []Edge{
			{From: "a", To: "b", Kind: EdgeArtifact, Artifact: "x"},
			{From: "b", To: "a", Kind: EdgeArtifact, Artifact: "y"},
		},
	}
	if _, err := RenderSVG(cycle); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle error = %v", err)
	}

	unknown := &Graph{
		Targets: []Target{{Platform: "linux/amd64"}},
		Nodes:   []Node{{ID: "a", Target: "linux/amd64"}},
		Edges:   []Edge{{From: "missing", To: "a", Kind: EdgeArtifact, Artifact: "x"}},
	}
	if _, err := RenderSVG(unknown); err == nil || !strings.Contains(err.Error(), "unknown node") {
		t.Fatalf("unknown node error = %v", err)
	}
}

func TestWriteSVGReplacesAtomicallyAndRejectsOtherFormats(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "graph.svg")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteSVG(path, testGraph()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "<?xml") {
		t.Fatalf("replacement is not SVG: %q", string(data[:min(len(data), 40)]))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "graph.svg" {
		t.Fatalf("unexpected files after atomic write: %v", entries)
	}

	pngPath := filepath.Join(dir, "graph.png")
	if err := WriteSVG(pngPath, testGraph()); err == nil || !strings.Contains(err.Error(), "only SVG") {
		t.Fatalf("PNG error = %v", err)
	}
	if _, err := os.Stat(pngPath); !os.IsNotExist(err) {
		t.Fatalf("PNG output was created: %v", err)
	}

	keepPath := filepath.Join(dir, "keep.svg")
	if err := os.WriteFile(keepPath, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	failing := &Graph{
		Targets: []Target{{Platform: "linux/amd64"}},
		Nodes: []Node{
			{ID: "a", Target: "linux/amd64"},
			{ID: "b", Target: "linux/amd64"},
		},
		Edges: []Edge{
			{From: "a", To: "b", Kind: EdgeArtifact, Artifact: "x"},
			{From: "b", To: "a", Kind: EdgeArtifact, Artifact: "y"},
		},
	}
	if err := WriteSVG(keepPath, failing); err == nil {
		t.Fatal("expected cycle error")
	}
	if data, err := os.ReadFile(keepPath); err != nil || string(data) != "keep" {
		t.Fatalf("failed write changed existing file: %q, %v", data, err)
	}
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("failed render left temporary files: %v", entries)
	}
}

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePlanBundle(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"bundle.yaml": `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian:latest
repositories:
  local:
    packages:
      - name: app
    type: local
    path: packages
`,
		"repositories.lock": "schema: 1\nrepositories: {}\n",
		"packages/app/INFO.yaml": `schema: 1
name: app
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
		"packages/app/Containerfile": "FROM scratch\n",
	}
	for rel, content := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestPlanGraphWritesSVGAndKeepsTextOutput(t *testing.T) {
	root := writePlanBundle(t)
	graphPath := filepath.Join(root, "graph.svg")
	var stdout, stderr bytes.Buffer
	runner := Runner{Stdout: &stdout, Stderr: &stderr}
	code := runner.Run([]string{"plan", "--root", root, "--graph", graphPath})
	if code != ExitOK {
		t.Fatalf("plan exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "build plan: 1 node(s)") {
		t.Fatalf("missing text plan:\n%s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("plan wrote to stderr: %s", stderr.String())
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
		"app/data",
		"REQUESTED",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("graph missing %q:\n%s", want, text)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "build")); !os.IsNotExist(err) {
		t.Fatalf("plan --graph created build state: %v", err)
	}
}

func TestPlanGraphRejectsPNG(t *testing.T) {
	root := writePlanBundle(t)
	graphPath := filepath.Join(root, "graph.png")
	var stdout, stderr bytes.Buffer
	runner := Runner{Stdout: &stdout, Stderr: &stderr}
	code := runner.Run([]string{"plan", "--root", root, "--graph", graphPath})
	if code != ExitError {
		t.Fatalf("plan exit = %d, want %d", code, ExitError)
	}
	if !strings.Contains(stderr.String(), "only SVG") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("failed graph command printed the plan:\n%s", stdout.String())
	}
	if _, err := os.Stat(graphPath); !os.IsNotExist(err) {
		t.Fatalf("PNG output was created: %v", err)
	}
}

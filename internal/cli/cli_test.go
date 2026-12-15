package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitDoesNotCreateConfiguration(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "packages"), 0o755); err != nil {
		t.Fatalf("create packages directory: %v", err)
	}
	bundle := "schema: 1\ndefault_target: debian\ntargets:\n  debian:\n    platform: linux/amd64\n    base_image: docker.io/library/debian:latest\nrepositories:\n  packages:\n    type: local\n    path: packages\nvariables: []\n"
	if err := os.WriteFile(filepath.Join(root, "bundle.yaml"), []byte(bundle), 0o644); err != nil {
		t.Fatalf("write bundle.yaml: %v", err)
	}

	var stdout, stderr bytes.Buffer
	runner := Runner{
		Stdout: &stdout,
		Stderr: &stderr,
		Stdin:  strings.NewReader(""),
	}
	if code := runner.Run([]string{"init", "--root", root}); code != ExitOK {
		t.Fatalf("init exit = %d, stderr = %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".bundle")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("init created configuration state: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "repositories.lock")); err != nil {
		t.Fatalf("init did not write repositories.lock: %v", err)
	}
}

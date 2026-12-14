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
	repositories := "schema: 1\nrepositories:\n  packages:\n    type: local\n    path: packages\n"
	if err := os.WriteFile(filepath.Join(root, "repositories.yaml"), []byte(repositories), 0o644); err != nil {
		t.Fatalf("write repositories.yaml: %v", err)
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

package loader

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/toliak/klepkg/internal/model"
)

func TestExpandUndefinedVariable(t *testing.T) {
	if _, err := Expand("${MISSING}", map[string]string{}); err == nil {
		t.Fatal("expected error for undefined variable")
	}
}

func TestSelectContainerfileEscape(t *testing.T) {
	dir := t.TempDir()
	info := &model.PackageInfo{
		Name:          "app",
		Containerfile: "../escape.Containerfile",
	}
	if _, err := SelectContainerfile(dir, info, "debian"); err == nil {
		t.Fatal("expected error for escaping Containerfile")
	}
}

func TestLoadArgFileReservedBaseImage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ARG.yaml"), []byte(`schema: 1
args:
  BASE_IMAGE:
    default: bad
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadArgFile(dir); err == nil {
		t.Fatal("expected error for reserved BASE_IMAGE")
	}
}

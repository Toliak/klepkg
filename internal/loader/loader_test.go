package loader

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/toliak/klepkg/internal/model"
)

func writeBundle(t *testing.T, root, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, BundleFileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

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
	if _, err := SelectContainerfile(dir, info, "debian", "debian"); err == nil {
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

func TestLoadDeclarativeRejectsUnsupportedSchema(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "schema: 2\ndefault_target: debian\ntargets:\n  debian:\n    platform: linux/amd64\n    base_image: docker.io/library/debian:latest\nrepositories:\n  local:\n    packages:\n      - name: app\n    type: local\n    path: packages\nvariables: []\n")
	if _, err := LoadDeclarative(root); err == nil {
		t.Fatal("expected unsupported schema error")
	}
}

func TestLoadDeclarativeRejectsEscapingRepositoryName(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "schema: 1\ndefault_target: debian\ntargets:\n  debian:\n    platform: linux/amd64\n    base_image: docker.io/library/debian:latest\nrepositories:\n  ../evil:\n    type: local\n    path: packages\nvariables: []\n")
	if _, err := LoadDeclarative(root); err == nil {
		t.Fatal("expected escaping repository name error")
	}
}

func TestLoadDeclarativeAcceptsNoLockOrConfig(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "schema: 1\ndefault_target: debian\ntargets:\n  debian:\n    platform: linux/amd64\n    base_image: docker.io/library/debian:latest\nrepositories:\n  local:\n    packages:\n      - name: app\n    type: local\n    path: packages\nvariables: []\n")
	if _, err := LoadDeclarative(root); err != nil {
		t.Fatalf("expected no error without lock or config: %v", err)
	}
}

func TestLoadRequiresLockAndConfig(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "schema: 1\ndefault_target: debian\ntargets:\n  debian:\n    platform: linux/amd64\n    base_image: docker.io/library/debian:latest\nrepositories:\n  local:\n    packages:\n      - name: app\n    type: local\n    path: packages\nvariables: []\n")
	if _, err := Load(root); err == nil {
		t.Fatal("expected error without lock file")
	}
	if err := os.WriteFile(filepath.Join(root, "repositories.lock"), []byte("schema: 1\nrepositories: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err != nil {
		t.Fatalf("expected success once lock exists with no required variables: %v", err)
	}
}

func TestLoadRequiresConfigForRequiredVariable(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "schema: 1\ndefault_target: debian\ntargets:\n  debian:\n    platform: linux/amd64\n    base_image: docker.io/library/debian:latest\nrepositories:\n  local:\n    packages:\n      - name: app\n    type: local\n    path: packages\nvariables:\n  - name: TOKEN\n    type: secret\n    required: true\n")
	if err := os.WriteFile(filepath.Join(root, "repositories.lock"), []byte("schema: 1\nrepositories: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil {
		t.Fatal("expected error without config values for required variable")
	}
}

func TestLoadRejectsDuplicateVariable(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "schema: 1\ndefault_target: debian\ntargets:\n  debian:\n    platform: linux/amd64\n    base_image: docker.io/library/debian:latest\nrepositories:\n  local:\n    packages:\n      - name: app\n    type: local\n    path: packages\nvariables:\n  - name: A\n    type: string\n  - name: A\n    type: string\n\n")
	if _, err := LoadDeclarative(root); err == nil {
		t.Fatal("expected duplicate variable error")
	}
}

func TestLoadDeclarativeKeepsConfigOut(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "schema: 1\ndefault_target: debian\ntargets:\n  debian:\n    platform: linux/amd64\n    base_image: docker.io/library/debian:latest\nrepositories:\n  local:\n    packages:\n      - name: app\n    type: local\n    path: packages\nvariables: []\n")
	if _, err := LoadDeclarative(root); err != nil {
		t.Fatalf("declarative load must not read .bundle state: %v", err)
	}
}

func TestSecretVariableNotExpandedInLoad(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "schema: 1\ndefault_target: debian\ntargets:\n  debian:\n    platform: linux/amd64\n    base_image: docker.io/library/${SECRET}\nrepositories:\n  local:\n    packages:\n      - name: app\n    type: local\n    path: packages\nvariables:\n  - name: SECRET\n    type: secret\n    required: true\n")
	b, err := LoadDeclarative(root)
	if err != nil {
		t.Fatalf("declarative load: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "packages"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RepositoryPath("local"); err != nil {
		t.Fatalf("repository path: %v", err)
	}
}

func TestSelectContainerfileFamilyPrecedence(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"common", "family", "exact"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("FROM scratch\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info := &model.PackageInfo{
		Name:          "app",
		Containerfile: "common",
		Containerfiles: map[string]string{
			"debian": "family",
			"os":     "exact",
		},
	}
	got, err := SelectContainerfile(dir, info, "os", "debian")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "exact" {
		t.Fatalf("exact target selection = %q, want exact", got)
	}
	got, err = SelectContainerfile(dir, info, "other", "debian")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "family" {
		t.Fatalf("family selection = %q, want family", got)
	}
	delete(info.Containerfiles, "debian")
	got, err = SelectContainerfile(dir, info, "other", "debian")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "common" {
		t.Fatalf("common selection = %q, want common", got)
	}
}

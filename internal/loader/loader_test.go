package loader

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toliak/klepkg/internal/model"
)

func writeBundle(t *testing.T, root, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, BundleFileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const minimalBundle = `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
repositories:
  local:
    packages:
      - name: app
    type: local
    path: packages
`

func writeArg(t *testing.T, root, content string) {
	t.Helper()
	dir := filepath.Join(root, "packages", "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ARG.yaml"), []byte(content), 0o644); err != nil {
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

func TestLoadArgFileRejectsBadDefinitions(t *testing.T) {
	cases := []string{
		"schema: 1\nargs:\n  A:\n    type: number\n",
		"schema: 1\nargs:\n  A:\n    type: enum\n",
		"schema: 1\nargs:\n  A:\n    type: string\n    validate: '['\n",
		"schema: 1\nargs:\n  A:\n    type: string\n    choices:\n      - name: x\n        value: a\n      - name: x\n        value: b\n",
		"schema: 1\nargs:\n  A:\n    type: string\n    allow_custom: false\n",
		"schema: 1\nargs:\n  A:\n    type: secret\n    default: visible\n",
	}
	for _, body := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "ARG.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadArgFile(dir); err == nil {
			t.Errorf("expected error for ARG.yaml:\n%s", body)
		}
	}
}

func TestLoadDeclarativeRejectsUnsupportedSchema(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, strings.Replace(minimalBundle, "schema: 1", "schema: 2", 1))
	if _, err := LoadDeclarative(root); err == nil {
		t.Fatal("expected unsupported schema error")
	}
}

func TestLoadDeclarativeRejectsEscapingRepositoryName(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, strings.Replace(minimalBundle, "local:", "../evil:", 1))
	if _, err := LoadDeclarative(root); err == nil {
		t.Fatal("expected escaping repository name error")
	}
}

func TestLoadDeclarativeRejectsVariablesSection(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, minimalBundle+"variables: []\n")
	if _, err := LoadDeclarative(root); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("expected unknown variables field error, got %v", err)
	}
}

func TestLoadDeclarativeAcceptsNoLockOrConfig(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, minimalBundle)
	if _, err := LoadDeclarative(root); err != nil {
		t.Fatalf("expected no error without lock or config: %v", err)
	}
}

func TestLoadRequiresLock(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, minimalBundle)
	if _, err := Load(root); err == nil {
		t.Fatal("expected error without lock file")
	}
	if err := os.WriteFile(filepath.Join(root, "repositories.lock"), []byte("schema: 1\nrepositories: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err != nil {
		t.Fatalf("expected success with lock and no config file: %v", err)
	}
}

func TestVariableChoiceAndReferenceResolution(t *testing.T) {
	defs := []model.Variable{
		{ID: "app/VERSION", Package: "app", Name: "VERSION", Type: VarTypeString,
			Choices: []model.Choice{{Name: "v1", Value: "1.2.3"}}, AllowCustom: true, SourcePath: "arg"},
		{ID: "app/URL", Package: "app", Name: "URL", Type: VarTypeString, Default: "https://example/${VERSION}/a", SourcePath: "arg"},
	}
	rc, err := ResolveConfiguration(defs, map[string]string{
		"app/VERSION": "v1",
		"RELEASE":     "stable",
	}, map[string]string{}, "config", "secrets")
	if err != nil {
		t.Fatal(err)
	}
	if rc.Values["app/VERSION"] != "1.2.3" {
		t.Fatalf("choice did not resolve: %q", rc.Values["app/VERSION"])
	}
	if rc.Values["app/URL"] != "https://example/1.2.3/a" {
		t.Fatalf("local reference did not resolve: %q", rc.Values["app/URL"])
	}
}

func TestVariableBundleReferenceAndCycle(t *testing.T) {
	defs := []model.Variable{
		{ID: "app/A", Package: "app", Name: "A", Type: VarTypeString, SourcePath: "arg"},
		{ID: "app/B", Package: "app", Name: "B", Type: VarTypeString, SourcePath: "arg"},
	}
	if _, err := ResolveConfiguration(defs, map[string]string{
		"app/A": "${app/B}",
		"app/B": "${app/A}",
	}, map[string]string{}, "config", "secrets"); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}

func TestSecretReferenceIsRejected(t *testing.T) {
	defs := []model.Variable{
		{ID: "app/TOKEN", Package: "app", Name: "TOKEN", Type: VarTypeSecret, SourcePath: "arg"},
		{ID: "app/URL", Package: "app", Name: "URL", Type: VarTypeString, SourcePath: "arg"},
	}
	_, err := ResolveConfiguration(defs, map[string]string{
		"app/URL": "https://${app/TOKEN}",
	}, map[string]string{"app/TOKEN": "topsecretvalue"}, "config", "secrets")
	if err == nil || !strings.Contains(err.Error(), "secret") {
		t.Fatalf("expected secret reference error, got %v", err)
	}
	if strings.Contains(err.Error(), "topsecretvalue") {
		t.Fatalf("secret value leaked in error: %v", err)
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

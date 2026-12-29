package complete

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestValues(t *testing.T) {
	root := writeBundle(t)

	tests := []struct {
		kind string
		want []string
	}{
		{KindPackage, []string{"alpha", "gamma", "renamed"}},
		{KindTarget, []string{"all", "linux/amd64", "linux/arm64"}},
		{KindEnvironment, []string{"test-env"}},
		{"unknown", nil},
	}
	for _, test := range tests {
		if got := Values(root, test.kind); !reflect.DeepEqual(got, test.want) {
			t.Errorf("Values(%q) = %v, want %v", test.kind, got, test.want)
		}
	}
}

func TestValuesDoesNotReadSecrets(t *testing.T) {
	root := writeBundle(t)
	secretsDir := filepath.Join(root, ".klepkg", "secrets")
	if err := os.MkdirAll(secretsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secretsDir, "loose"), []byte("not-a-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got, want := Values(root, KindPackage), []string{"alpha", "gamma", "renamed"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Values(package) = %v, want %v", got, want)
	}
}

func TestValuesInvalidBundle(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "bundle.yaml"), []byte("not: [valid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{KindPackage, KindTarget, KindEnvironment} {
		if got := Values(root, kind); got != nil {
			t.Errorf("Values(%q) = %v, want nil", kind, got)
		}
	}
}

func writeBundle(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"bundle.yaml": `schema: 1
default_target: linux/amd64
build_environments:
  test-env:
    build_platform: linux/amd64
    family: test
    base_image: docker.io/library/debian:latest
  unused-env:
    build_platform: linux/amd64
    family: other
    base_image: docker.io/library/debian:latest
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: alpha
      - name: beta
        local_name: renamed
      - name: gamma
`,
		"repositories.lock":            "schema: 1\nrepositories: {}\n",
		"packages/alpha/Containerfile": "FROM scratch\n",
		"packages/alpha/INFO.yaml":     packageInfo("alpha", "linux/amd64, linux/arm64"),
		"packages/beta/Containerfile":  "FROM scratch\n",
		"packages/beta/INFO.yaml":      packageInfo("beta", "linux/amd64"),
		"packages/gamma/Containerfile": "FROM scratch\n",
		"packages/gamma/INFO.yaml":     packageInfoWithBuild("gamma", "linux/s390x", "linux/arm64"),
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func packageInfo(name, targets string) string {
	return packageInfoWithBuild(name, targets, "linux/amd64")
}

func packageInfoWithBuild(name, targets, buildPlatforms string) string {
	return `schema: 1
name: ` + name + `
version: "1.0.0"
containerfiles:
  - file: Containerfile
    family: test
    artifact_platforms: [` + targets + `]
    build_platforms: [` + buildPlatforms + `]
outputs:
  data:
    path: /out/data.txt
    export_filename: data.txt
`
}

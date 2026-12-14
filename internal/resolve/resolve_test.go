package resolve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func baseBundle(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "bundle.yaml", `schema: 1
tool_version: "1"
default_target: debian
packages:
  - "local:app"
targets:
  - debian
`)
	writeFile(t, root, "targets.yaml", `schema: 1
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
`)
	writeFile(t, root, "repositories.yaml", `schema: 1
repositories:
  local:
    type: local
    path: packages
`)
	writeFile(t, root, "repositories.lock", `schema: 1
repositories: {}
`)
	writeFile(t, root, "configure.yaml", `schema: 1
variables: []
`)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
outputs:
  app:
    path: /out/app
containerfile: Containerfile
`)
	writeFile(t, root, "packages/app/Containerfile", "FROM scratch\n")
	return root
}

func TestUnknownField(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "bundle.yaml", `schema: 1
tool_version: "1"
default_target: debian
packages:
  - "local:app"
targets:
  - debian
bogus: true
`)
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("expected error for unknown field")
	}
}

func TestMissingTarget(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "bundle.yaml", `schema: 1
tool_version: "1"
default_target: debian
packages:
  - "local:app"
targets:
  - debian
  - arch
`)
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("expected error for undefined target")
	}
}

func assertPlanError(t *testing.T, root string, parts ...string) {
	t.Helper()
	_, err := LoadPlan(root)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not contain %q", err, part)
		}
	}
}

func TestSelectedPackageWithUndefinedRepository(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "bundle.yaml", `schema: 1
tool_version: "1"
default_target: debian
packages:
  - "missing:app"
targets:
  - debian
`)
	assertPlanError(t, root, "bundle.yaml", `selected package "missing:app"`, `repository "missing" is not defined`)
}

func TestSelectedGitPackageRequiresLockEntry(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "bundle.yaml", `schema: 1
tool_version: "1"
default_target: debian
packages:
  - "remote:app"
targets:
  - debian
`)
	writeFile(t, root, "repositories.yaml", `schema: 1
repositories:
  remote:
    type: git
    url: https://example.invalid/repo.git
    ref: main
`)
	assertPlanError(t, root, "bundle.yaml", `selected package "remote:app"`, `git repository "remote" has no lock entry`)
}

func TestSelectedPackageMissingFromRepository(t *testing.T) {
	root := baseBundle(t)
	if err := os.RemoveAll(filepath.Join(root, "packages", "app")); err != nil {
		t.Fatal(err)
	}
	assertPlanError(t, root, "bundle.yaml", `selected package "local:app"`, "INFO.yaml")
}

func TestUnselectedRepositoryPackageIsIgnored(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "packages/extra/INFO.yaml", "bogus: true\n")
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatalf("load plan: %v", err)
	}
	if len(plan.Nodes) != 1 {
		t.Fatalf("got %d nodes, want 1", len(plan.Nodes))
	}
	for _, node := range plan.Nodes {
		if node.Package != "app" {
			t.Errorf("unexpected selected package %q", node.Package)
		}
	}
}

func TestDependencyPackageIsNotSelectedAutomatically(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
outputs:
  app:
    path: /out/app
build_dependencies:
  - package: lib
containerfile: Containerfile
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  lib:
    path: /out/lib
containerfile: Containerfile
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	assertPlanError(t, root, `package "local:app"`, `dependency package "lib" is not among the selected packages`)
}

func TestEmptyPackageSelection(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "bundle.yaml", `schema: 1
tool_version: "1"
default_target: debian
packages: []
targets:
  - debian
`)
	assertPlanError(t, root, "bundle.yaml", "packages must not be empty")
}

func TestDependencyCycle(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "bundle.yaml", `schema: 1
tool_version: "1"
default_target: debian
packages:
  - "local:app"
  - "local:lib"
targets:
  - debian
`)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
outputs:
  app:
    path: /out/app
build_dependencies:
  - package: lib
containerfile: Containerfile
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  lib:
    path: /out/lib
build_dependencies:
  - package: app
containerfile: Containerfile
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	_, err := LoadPlan(root)
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}

func TestMissingDependencyOutput(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "bundle.yaml", `schema: 1
tool_version: "1"
default_target: debian
packages:
  - "local:app"
  - "local:lib"
targets:
  - debian
`)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
outputs:
  app:
    path: /out/app
build_dependencies:
  - package: lib
    outputs: [missing]
containerfile: Containerfile
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  lib:
    path: /out/lib
containerfile: Containerfile
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("expected error for missing dependency output")
	}
}

func TestRepositoryPathEscape(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "repositories.yaml", `schema: 1
repositories:
  local:
    type: local
    path: ../outside
`)
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("expected error for escaping repository path")
	}
}

func TestAmbiguousDependency(t *testing.T) {
	selected := map[string]map[string]bool{
		"one": {"foo": true},
		"two": {"foo": true},
	}
	if _, err := resolveBareName("foo", "three", selected); err == nil {
		t.Fatal("expected ambiguity error")
	}
}

func TestMissingRequiredConfig(t *testing.T) {
	root := baseBundle(t)
	writeFile(t, root, "configure.yaml", `schema: 1
variables:
  - name: TOKEN
    type: secret
    required: true
`)
	_, err := LoadPlan(root)
	if err == nil || !strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("expected missing required variable error, got %v", err)
	}
}

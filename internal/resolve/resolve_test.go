package resolve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toliak/klepkg/internal/model"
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

func defaultBundle(t *testing.T, extra ...string) string {
	t.Helper()
	root := t.TempDir()
	sections := []string{`schema: 1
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
variables: []`}
	for _, s := range extra {
		sections = append(sections, s)
	}
	writeFile(t, root, "bundle.yaml", strings.Join(sections, ""))
	writeFile(t, root, "repositories.lock", `schema: 1
repositories: {}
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

func patchBundle(t *testing.T, root string, content string) {
	t.Helper()
	writeFile(t, root, "bundle.yaml", content)
}

func TestUnknownSection(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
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
variables: []
bogus: true`)
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("expected error for unknown section")
	}
}

func TestUnknownTargetField(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
    bogus: true
repositories:
  local:
    packages:
      - name: app
    type: local
    path: packages
variables: []`)
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("expected error for unknown target field")
	}
}

func TestMissingTarget(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: arch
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
variables: []`)
	assertPlanError(t, root, "bundle.yaml", `default_target "arch" is not defined`)
}

func assertPlanError(t *testing.T, root string, parts ...string) {
	t.Helper()
	_, err := LoadPlan(root)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not contain %q", err.Error(), part)
		}
	}
}

func TestRenameTargetMissing(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
repositories:
  local:
    packages:
      - name: app
        rename_dependencies:
          lib: ghost
    type: local
    path: packages
variables: []`)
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
	assertPlanError(t, root, "bundle.yaml", `dependency rename "lib" targets local package "ghost", which is not selected`)
}

func TestSelectedGitPackageRequiresLockEntry(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
repositories:
  remote:
    packages:
      - name: app
    type: git
    url: https://example.invalid/repo.git
    ref: main
variables: []`)
	assertPlanError(t, root, "bundle.yaml", `selected package "remote:app"`, `git repository "remote" has no lock entry`)
}

func TestSelectedPackageMissingFromRepository(t *testing.T) {
	root := defaultBundle(t)
	if err := os.RemoveAll(filepath.Join(root, "packages", "app")); err != nil {
		t.Fatal(err)
	}
	assertPlanError(t, root, "bundle.yaml", `selected package "local:app"`, "INFO.yaml")
}

func TestUnselectedRepositoryPackageIsIgnored(t *testing.T) {
	root := defaultBundle(t)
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
	root := defaultBundle(t)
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
	assertPlanError(t, root, `package "local:app"`, `dependency package "lib" resolves to local package "lib"`)
}

func TestEmptyPackageSelection(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
repositories:
  local:
    type: local
    path: packages
variables: []`)
	assertPlanError(t, root, "bundle.yaml", "packages must not be empty")
}

func TestDependencyCycle(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
repositories:
  local:
    packages:
      - name: app
      - name: lib
    type: local
    path: packages
variables: []`)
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
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
repositories:
  local:
    packages:
      - name: app
      - name: lib
    type: local
    path: packages
variables: []`)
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
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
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
    path: ../outside
variables: []`)
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("expected error for escaping repository path")
	}
}

func TestDependencyRenameRules(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
repositories:
  repo-a:
    type: local
    path: repo-a
    packages:
      - name: libsomething
  repo-b:
    type: local
    path: repo-b
    rename_dependencies:
      libsomething: libsomething-b
    packages:
      - name: libsomething
        local_name: libsomething-b
      - name: myapp
        rename_dependencies:
          libsomething: libsomething
      - name: otherapp
variables: []`)
	writeFile(t, root, "repo-a/libsomething/INFO.yaml", `schema: 1
name: libsomething
version: 1.0.0
outputs:
  lib:
    path: /out/lib
containerfile: Containerfile
`)
	writeFile(t, root, "repo-a/libsomething/Containerfile", "FROM scratch\n")
	writeFile(t, root, "repo-b/libsomething/INFO.yaml", `schema: 1
name: libsomething
version: 1.0.0
outputs:
  lib:
    path: /out/lib
containerfile: Containerfile
`)
	writeFile(t, root, "repo-b/libsomething/Containerfile", "FROM scratch\n")
	for _, name := range []string{"myapp", "otherapp"} {
		writeFile(t, root, "repo-b/"+name+"/INFO.yaml", `schema: 1
name: `+name+`
version: 1.0.0
outputs:
  app:
    path: /out/app
build_dependencies:
  - package: libsomething
containerfile: Containerfile
`)
		writeFile(t, root, "repo-b/"+name+"/Containerfile", "FROM scratch\n")
	}
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	myapp := plan.Nodes[model.NodeID("repo-b", "myapp", "debian")]
	if myapp == nil || len(myapp.Dependencies) != 1 {
		t.Fatalf("unexpected myapp dependencies: %#v", myapp)
	}
	dep := myapp.Dependencies[0]
	if dep.DependencyName != "libsomething" || dep.Repository != "repo-a" || dep.Package != "libsomething" || dep.LocalName != "libsomething" {
		t.Fatalf("myapp dependency = %#v, want repo-a/libsomething", dep)
	}
	other := plan.Nodes[model.NodeID("repo-b", "otherapp", "debian")]
	if other == nil || len(other.Dependencies) != 1 {
		t.Fatalf("unexpected otherapp dependencies: %#v", other)
	}
	dep = other.Dependencies[0]
	if dep.Repository != "repo-b" || dep.LocalName != "libsomething-b" {
		t.Fatalf("otherapp dependency = %#v, want repo-b/libsomething-b", dep)
	}
}

func TestLocalNameCollision(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
repositories:
  repo-a:
    type: local
    path: repo-a
    packages:
      - name: app
  repo-b:
    type: local
    path: repo-b
    packages:
      - name: app
variables: []`)
	assertPlanError(t, root, "bundle.yaml", `local package name "app" collides between "repo-a:app" and "repo-b:app"`)
}

func TestMissingRequiredConfig(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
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
variables:
  - name: TOKEN
    type: secret
    required: true`)
	_, err := LoadPlan(root)
	if err == nil || !strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("expected missing required variable error, got %v", err)
	}
}

func TestSecretVariableNotExpanded(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/${SECRET}
repositories:
  local:
    packages:
      - name: app
    type: local
    path: packages
variables:
  - name: SECRET
    type: secret
    required: true`)
	writeFile(t, root, ".bundle/config.secrets", `schema: 1
values:
  SECRET: topsecret
`)
	assertPlanError(t, root, "bundle.yaml", `target "debian" base_image`, `undefined variable "SECRET"`)
}

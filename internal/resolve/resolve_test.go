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
`}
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
`)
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
`)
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
`)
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
`)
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
`)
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
`)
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
`)
	assertPlanError(t, root, "bundle.yaml", `local package name "app" collides between "repo-a:app" and "repo-b:app"`)
}

func TestMissingRequiredConfig(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/ARG.yaml", `schema: 1
args:
  TOKEN:
    type: string
    required: true
`)
	_, err := LoadPlan(root)
	if err == nil || !strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("expected missing required variable error, got %v", err)
	}
}

func TestSecretBuildArgIsRejected(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/ARG.yaml", `schema: 1
args:
  TOKEN:
    type: secret
    required: true
`)
	writeFile(t, root, ".bundle/config.secrets", `schema: 1
values:
  app/TOKEN: topsecret
`)
	assertPlanError(t, root, `variable "app/TOKEN"`, "secret ARG values cannot be passed")
}

func TestPackageArgumentOverride(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/ARG.yaml", `schema: 1
args:
  VERSION:
    type: string
    default: v1
    choices:
      - name: v1
        value: "1.0"
      - name: v2
        value: "2.0"
  URL:
    type: string
    default: "https://example/${VERSION}/artifact"
`)
	writeFile(t, root, "bundle-config.yaml", `schema: 1
values:
  app/VERSION: v2
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	node := plan.Nodes[model.NodeID("local", "app", "debian")]
	if node == nil {
		t.Fatal("missing app node")
	}
	if node.Args["VERSION"] != "2.0" || node.Args["URL"] != "https://example/2.0/artifact" {
		t.Fatalf("resolved args = %#v", node.Args)
	}
}

func TestTargetExpansionUsesBundleConfigValue(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: "${BASE}"
repositories:
  local:
    packages:
      - name: app
    type: local
    path: packages
`)
	writeFile(t, root, "bundle-config.yaml", `schema: 1
values:
  BASE: docker.io/library/debian@sha256:abc
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	node := plan.Nodes[model.NodeID("local", "app", "debian")]
	if node.BaseImage != "docker.io/library/debian@sha256:abc" {
		t.Fatalf("base image = %q", node.BaseImage)
	}
}

func TestPackageCompatibilityFamiliesAndPlatforms(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: somethingos
targets:
  somethingos:
    platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian:latest
  arch:
    platform: linux/amd64
    family: arch
    base_image: docker.io/library/archlinux:latest
repositories:
  local:
    packages:
      - name: app
    type: local
    path: packages
`)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
families: [debian]
platforms: [linux/amd64]
containerfiles:
  debian: Containerfile
outputs:
  app:
    path: /out/app
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(plan.Nodes); got != 1 {
		t.Fatalf("got %d nodes, want 1", got)
	}
	if plan.Nodes[model.NodeID("local", "app", "somethingos")] == nil {
		t.Fatal("debian-family target did not build family-matched package")
	}
	if plan.Nodes[model.NodeID("local", "app", "arch")] != nil {
		t.Fatal("arch target unexpectedly built debian-only package")
	}
}

func TestPackageIncompatibleWithAllTargets(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: arch
targets:
  arch:
    platform: linux/amd64
    family: arch
    base_image: docker.io/library/archlinux:latest
repositories:
  local:
    packages:
      - name: app
    type: local
    path: packages
`)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
families: [debian]
outputs:
  app:
    path: /out/app
containerfile: Containerfile
`)
	assertPlanError(t, root, "bundle.yaml", `package "local:app" is not compatible with any enabled target`)
}

func TestDependencyNotCompatibleWithTarget(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian:latest
  arch:
    platform: linux/amd64
    family: arch
    base_image: docker.io/library/archlinux:latest
repositories:
  local:
    packages:
      - name: app
      - name: lib
    type: local
    path: packages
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
families: [debian]
outputs:
  lib:
    path: /out/lib
containerfile: Containerfile
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	assertPlanError(t, root, `dependency "local:lib" is not compatible with target "arch"`)
}

func TestPackagePlatformCompatibility(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
platforms: [linux/arm64]
outputs:
  app:
    path: /out/app
containerfile: Containerfile
`)
	assertPlanError(t, root, `package "local:app" is not compatible with any enabled target`)
}

func TestPackageBuiltBaseImage(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: somethingos
targets:
  seed:
    platform: linux/amd64
    family: debian-seed
    base_image: docker.io/library/debian:latest
  somethingos:
    platform: linux/amd64
    family: debian
    base:
      package: mybase
      output: image
      target: seed
repositories:
  local:
    packages:
      - name: base-image
        local_name: mybase
      - name: app
    type: local
    path: packages
`)
	writeFile(t, root, "packages/base-image/INFO.yaml", `schema: 1
name: base-image
version: "1"
output_type: image
families: [debian-seed]
outputs:
  image:
    mode: image
containerfile: Containerfile
`)
	writeFile(t, root, "packages/base-image/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
families: [debian]
outputs:
  app:
    path: /out/app
containerfile: Containerfile
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	baseID := model.NodeID("local", "base-image", "seed")
	appID := model.NodeID("local", "app", "somethingos")
	base := plan.Nodes[baseID]
	app := plan.Nodes[appID]
	if base == nil || app == nil {
		t.Fatalf("missing nodes: %#v", plan.Nodes)
	}
	if base.OutputType != model.OutputTypeImage {
		t.Fatalf("base output type = %q", base.OutputType)
	}
	if !app.BaseImageSource.IsPresent() {
		t.Fatal("app has no package-built base image source")
	}
	source := app.BaseImageSource.Value()
	if source.NodeID != baseID || source.LocalName != "mybase" || source.Artifact != "image" {
		t.Fatalf("unexpected base image source: %#v", source)
	}
	if app.BaseImage != "" {
		t.Fatalf("app has literal base image %q", app.BaseImage)
	}
	if len(plan.Order) != 2 || plan.Order[0] != baseID || plan.Order[1] != appID {
		t.Fatalf("unexpected build order: %v", plan.Order)
	}
}

func baseImageBundle(t *testing.T) string {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: somethingos
targets:
  seed:
    platform: linux/amd64
    family: debian-seed
    base_image: docker.io/library/debian:latest
  somethingos:
    platform: linux/amd64
    family: debian
    base:
      package: base
      output: image
      target: seed
repositories:
  local:
    packages:
      - name: base
      - name: app
    type: local
    path: packages
`)
	writeFile(t, root, "packages/base/INFO.yaml", `schema: 1
name: base
version: "1"
output_type: image
families: [debian-seed]
outputs:
  image:
    mode: image
containerfile: Containerfile
`)
	writeFile(t, root, "packages/base/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
families: [debian]
outputs:
  app:
    path: /out/app
containerfile: Containerfile
`)
	return root
}

func TestBaseImageTargetValidation(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(t *testing.T, root string)
		want   []string
	}{
		{
			name: "package not selected",
			mutate: func(t *testing.T, root string) {
				patchBundle(t, root, strings.Replace(mustRead(t, root, "bundle.yaml"), "package: base", "package: ghost", 1))
			},
			want: []string{`package "ghost" is not selected`},
		},
		{
			name: "package not image output",
			mutate: func(t *testing.T, root string) {
				writeFile(t, root, "packages/base/INFO.yaml", `schema: 1
name: base
version: "1"
families: [debian-seed]
outputs:
  image:
    path: /out/image
containerfile: Containerfile
`)
			},
			want: []string{`must have output_type "image"`},
		},
		{
			name: "missing output",
			mutate: func(t *testing.T, root string) {
				bundle := strings.Replace(mustRead(t, root, "bundle.yaml"), "output: image", "output: missing", 1)
				patchBundle(t, root, bundle)
			},
			want: []string{`has no output "missing"`},
		},
		{
			name: "incompatible with seed target",
			mutate: func(t *testing.T, root string) {
				writeFile(t, root, "packages/base/INFO.yaml", `schema: 1
name: base
version: "1"
output_type: image
families: [arch]
outputs:
  image:
    mode: image
containerfile: Containerfile
`)
			},
			want: []string{`is not compatible with target "seed"`},
		},
		{
			name: "undefined seed target",
			mutate: func(t *testing.T, root string) {
				bundle := strings.Replace(mustRead(t, root, "bundle.yaml"), "target: seed", "target: ghost", 1)
				patchBundle(t, root, bundle)
			},
			want: []string{`target "ghost" is not defined`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := baseImageBundle(t)
			tc.mutate(t, root)
			assertPlanError(t, root, tc.want...)
		})
	}
}

func TestBaseImageTargetCycle(t *testing.T) {
	root := baseImageBundle(t)
	patchBundle(t, root, `schema: 1
default_target: seed
targets:
  seed:
    platform: linux/amd64
    family: debian-seed
    base:
      package: base
      output: image
      target: somethingos
  somethingos:
    platform: linux/amd64
    family: debian
    base:
      package: base
      output: image
      target: seed
repositories:
  local:
    packages:
      - name: base
      - name: app
    type: local
    path: packages
`)
	writeFile(t, root, "packages/base/INFO.yaml", `schema: 1
name: base
version: "1"
output_type: image
outputs:
  image:
    mode: image
containerfile: Containerfile
`)
	assertPlanError(t, root, "target base chain forms a cycle")
}

func TestImageOutputCannotBeBuildDependency(t *testing.T) {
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
      - name: base
      - name: app
    type: local
    path: packages
`)
	writeFile(t, root, "packages/base/INFO.yaml", `schema: 1
name: base
version: "1"
output_type: image
outputs:
  image:
    mode: image
containerfile: Containerfile
`)
	writeFile(t, root, "packages/base/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
outputs:
  app:
    path: /out/app
build_dependencies:
  - package: base
    outputs: [image]
containerfile: Containerfile
`)
	assertPlanError(t, root, `output "image" has mode "image" and cannot be used as a build dependency`)
}

func mustRead(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

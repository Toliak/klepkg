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

const minimalBundleForResolve = `schema: 1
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
`

func defaultBundle(t *testing.T, extra ...string) string {
	t.Helper()
	root := t.TempDir()
	sections := []string{`schema: 1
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
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/app/Containerfile", "FROM scratch\n")
	return root
}

func patchBundle(t *testing.T, root string, content string) {
	t.Helper()
	writeFile(t, root, "bundle.yaml", content)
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

func TestUnknownSection(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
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
bogus: true`)
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("expected error for unknown section")
	}
}

func TestUnknownBuildEnvironmentField(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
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
		t.Fatal("expected error for unknown build environment field")
	}
}

func TestMissingDerivedDefaultTarget(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/arm64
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
`)
	assertPlanError(t, root, `default_target "linux/arm64" is not available`)
}

func TestSelectedPackageMissingFromRepository(t *testing.T) {
	root := defaultBundle(t)
	if err := os.RemoveAll(filepath.Join(root, "packages", "app")); err != nil {
		t.Fatal(err)
	}
	assertPlanError(t, root, `selected package "local:app"`, "INFO.yaml")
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
}

func TestDependencyPackageIsNotSelectedAutomatically(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
build_dependencies:
  - package: lib
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	assertPlanError(t, root, `package "local:app"`, `dependency package "lib" resolves to local package "lib"`)
}

func TestEmptyPackageSelection(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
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
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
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
build_dependencies:
  - package: lib
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
build_dependencies:
  - package: app
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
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
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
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
build_dependencies:
  - package: lib
    outputs: [missing]
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	if _, err := LoadPlan(root); err == nil {
		t.Fatal("expected error for missing dependency output")
	}
}

func TestPackagePathSymlinkEscape(t *testing.T) {
	root := defaultBundle(t)
	outside := t.TempDir()
	if err := os.RemoveAll(filepath.Join(root, "packages", "app")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "packages", "github"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "packages", "github", "app")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  local:
    packages:
      - name: app
        path: github/app
    type: local
    path: packages
`)
	assertPlanError(t, root, `package "app"`, "escapes the repository root via a symlink")
}

func TestRepositoryPathEscape(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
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
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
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
	info := `schema: 1
name: %s
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`
	writeFile(t, root, "repo-a/libsomething/INFO.yaml", strings.Replace(info, "%s", "libsomething", 1))
	writeFile(t, root, "repo-a/libsomething/Containerfile", "FROM scratch\n")
	writeFile(t, root, "repo-b/libsomething/INFO.yaml", strings.Replace(info, "%s", "libsomething", 1))
	writeFile(t, root, "repo-b/libsomething/Containerfile", "FROM scratch\n")
	for _, name := range []string{"myapp", "otherapp"} {
		writeFile(t, root, "repo-b/"+name+"/INFO.yaml", `schema: 1
name: `+name+`
version: 1.0.0
build_dependencies:
  - package: libsomething
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
		writeFile(t, root, "repo-b/"+name+"/Containerfile", "FROM scratch\n")
	}
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	myapp := plan.Nodes[model.NodeID("repo-b", "myapp", "linux/amd64", "debian-amd64")]
	if myapp == nil || len(myapp.Dependencies) != 1 {
		t.Fatalf("unexpected myapp dependencies: %#v", myapp)
	}
	dep := myapp.Dependencies[0]
	if dep.DependencyName != "libsomething" || dep.Repository != "repo-a" {
		t.Fatalf("myapp dependency = %#v, want repo-a/libsomething", dep)
	}
	other := plan.Nodes[model.NodeID("repo-b", "otherapp", "linux/amd64", "debian-amd64")]
	if other == nil || len(other.Dependencies) != 1 {
		t.Fatalf("unexpected otherapp dependencies: %#v", other)
	}
	if other.Dependencies[0].Repository != "repo-b" || other.Dependencies[0].LocalName != "libsomething-b" {
		t.Fatalf("otherapp dependency = %#v, want repo-b/libsomething-b", other.Dependencies[0])
	}
}

func TestLocalNameCollision(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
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
	assertPlanError(t, root, `local package name "app" collides between "repo-a:app" and "repo-b:app"`)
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

func TestSecretBecomesBuildSecretRef(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/ARG.yaml", `schema: 1
args:
  TOKEN:
    type: secret
    required: true
`)
	writeFile(t, root, ".klepkg/secrets/app/TOKEN", "topsecret")
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	node := plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")]
	if node == nil {
		t.Fatal("missing app node")
	}
	if _, ok := node.Args["TOKEN"]; ok {
		t.Fatalf("secret leaked into build args: %#v", node.Args)
	}
	ref, ok := node.Secrets["TOKEN"]
	if !ok {
		t.Fatalf("missing secret ref: %#v", node.Secrets)
	}
	if ref.Path != ".klepkg/secrets/app/TOKEN" || !ref.Required || !ref.Present {
		t.Fatalf("secret ref = %#v", ref)
	}
	for _, warning := range plan.Warnings {
		if strings.Contains(warning, "uses build secrets") {
			t.Fatalf("unexpected warning for rootfs package: %s", warning)
		}
	}
}

func TestMissingRequiredSecretFails(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/ARG.yaml", `schema: 1
args:
  TOKEN:
    type: secret
    required: true
`)
	assertPlanError(t, root, `variable "app/TOKEN"`, "required")
}

func TestImageOutputWithSecretWarns(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
output_type: image
outputs:
  image:
    mode: image
    name: app
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/app/ARG.yaml", `schema: 1
args:
  TOKEN:
    type: secret
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 1 {
		t.Fatalf("warnings = %#v", plan.Warnings)
	}
	warning := plan.Warnings[0]
	for _, want := range []string{"INFO.yaml", `image package "app"`, "uses build secrets", "OCI archive"} {
		if !strings.Contains(warning, want) {
			t.Fatalf("warning %q missing %q", warning, want)
		}
	}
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
	node := plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")]
	if node == nil {
		t.Fatal("missing app node")
	}
	if node.Args["VERSION"] != "2.0" || node.Args["URL"] != "https://example/2.0/artifact" {
		t.Fatalf("resolved args = %#v", node.Args)
	}
}

func TestBuildEnvironmentBaseExpansionUsesBundleConfigValue(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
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
	node := plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")]
	if node.BaseImage != "docker.io/library/debian@sha256:abc" {
		t.Fatalf("base image = %q", node.BaseImage)
	}
}

func TestDerivedTargetsAndBuildEnvironmentVariants(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian@sha256:amd64
  debian-arm64:
    build_platform: linux/arm64
    family: debian
    base_image: docker.io/library/debian@sha256:arm64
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
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64, linux/arm64]
    build_platforms: [linux/amd64, linux/arm64]
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Nodes) != 4 {
		t.Fatalf("got %d nodes, want 4", len(plan.Nodes))
	}
	cross := plan.Nodes[model.NodeID("local", "app", "linux/arm64", "debian-amd64")]
	if cross == nil {
		t.Fatalf("missing cross node: %#v", plan.Nodes)
	}
	if cross.Target != "linux/arm64" || cross.BuildPlatform != "linux/amd64" || cross.BuildEnvironment != "debian-amd64" {
		t.Fatalf("unexpected cross node: %#v", cross)
	}
	if cross.Args["KLEPKG_ARTIFACT_ARCH"] != "arm64" || cross.Args["KLEPKG_BUILD_ARCH"] != "amd64" {
		t.Fatalf("reserved args = %#v", cross.Args)
	}
	if cross.Args["KLEPKG_ARTIFACT_PLATFORM"] != "linux/arm64" || cross.Args["KLEPKG_BUILD_PLATFORM"] != "linux/amd64" {
		t.Fatalf("reserved platform args = %#v", cross.Args)
	}
}

func TestPackageIncompatibleWithAllBuildEnvironments(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  arch-amd64:
    build_platform: linux/amd64
    family: arch
    base_image: img
repositories:
  local:
    packages:
      - name: app
    type: local
    path: packages
`)
	assertPlanError(t, root, `package "local:app" is not compatible with any enabled build environment`)
}

func TestDependencyVariantMismatch(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
  arm64:
    build_platform: linux/arm64
    family: debian
    base_image: img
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
build_dependencies:
  - package: lib
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64, linux/arm64]
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	assertPlanError(t, root, `dependency "local:lib" is not compatible with target "linux/amd64" and build environment "arm64"`)
}

func TestExplicitContainerfileSelectionPerVariant(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/native.Containerfile", "FROM scratch AS native\n")
	writeFile(t, root, "packages/app/cross.Containerfile", "FROM scratch AS cross\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: native.Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
  - file: cross.Containerfile
    family: debian
    artifact_platforms: [linux/arm64]
    build_platforms: [linux/amd64]
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Base(plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")].Containerfile); got != "native.Containerfile" {
		t.Fatalf("native containerfile = %q", got)
	}
	if got := filepath.Base(plan.Nodes[model.NodeID("local", "app", "linux/arm64", "debian-amd64")].Containerfile); got != "cross.Containerfile" {
		t.Fatalf("cross containerfile = %q", got)
	}
}

func TestImageOutputRequiresMatchingBuildPlatform(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/arm64
build_environments:
  builder:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  local:
    packages:
      - name: image
    type: local
    path: packages
`)
	writeFile(t, root, "packages/image/INFO.yaml", `schema: 1
name: image
version: 1.0.0
output_type: image
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/arm64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/image/Containerfile", "FROM scratch\n")
	assertPlanError(t, root, "image outputs require artifact platform to equal build platform")
}

func TestPackageBuiltBaseImage(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  seed:
    build_platform: linux/amd64
    family: debian-seed
    base_image: docker.io/library/debian:latest
  derived:
    build_platform: linux/amd64
    family: debian
    base:
      package: mybase
      source_environment: seed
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
outputs:
  image:
    mode: image
    name: base-image
containerfiles:
  - file: Containerfile
    family: debian-seed
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/base-image/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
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
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	baseID := model.NodeID("local", "base-image", "linux/amd64", "seed")
	appID := model.NodeID("local", "app", "linux/amd64", "derived")
	base := plan.Nodes[baseID]
	app := plan.Nodes[appID]
	if base == nil || app == nil {
		t.Fatalf("missing nodes: %#v", plan.Nodes)
	}
	if base.OutputType != model.OutputTypeImage {
		t.Fatalf("base output type = %q", base.OutputType)
	}
	if _, ok := base.Outputs["image"]; !ok {
		t.Fatalf("image output missing: %#v", base.Outputs)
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

func TestBaseEnvironmentValidation(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  seed:
    build_platform: linux/amd64
    family: debian-seed
    base_image: img
  derived:
    build_platform: linux/amd64
    family: debian
    base:
      package: ghost
      source_environment: seed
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
    name: base
containerfiles:
  - file: Containerfile
    family: debian-seed
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/base/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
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
`)
	assertPlanError(t, root, `package "ghost" is not selected`)
}

func TestBaseEnvironmentPlatformMismatch(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  seed:
    build_platform: linux/arm64
    family: debian-seed
    base_image: img
  derived:
    build_platform: linux/amd64
    family: debian
    base:
      package: base
      source_environment: seed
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
    name: base
containerfiles:
  - file: Containerfile
    family: debian-seed
    artifact_platforms: [linux/arm64]
    build_platforms: [linux/arm64]
`)
	writeFile(t, root, "packages/base/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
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
`)
	assertPlanError(t, root, "source environment", "has build_platform")
}

func TestBaseEnvironmentCycle(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  one:
    build_platform: linux/amd64
    family: debian
    base:
      package: base
      source_environment: two
  two:
    build_platform: linux/amd64
    family: debian
    base:
      package: base
      source_environment: one
repositories:
  local:
    packages:
      - name: base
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
    name: base
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/base/Containerfile", "FROM scratch\n")
	assertPlanError(t, root, "build environment base chain forms a cycle")
}

func TestImageOutputCannotBeBuildDependency(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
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
    name: base
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/base/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
build_dependencies:
  - package: base
    outputs: [image]
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	assertPlanError(t, root, `output "image" has mode "image" and cannot be used as a build dependency`)
}

func TestEnvironmentAllowlistsAndCrossEnvironmentDependency(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  stock:
    build_platform: linux/amd64
    family: debian
    base_image: img
  custom:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  local:
    type: local
    path: packages
    environments: [stock]
    packages:
      - name: lib
      - name: app
        environments: [custom]
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
build_dependencies:
  - package: lib
    allow_cross_environment: true
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	appID := model.NodeID("local", "app", "linux/amd64", "custom")
	libID := model.NodeID("local", "lib", "linux/amd64", "stock")
	if len(plan.Nodes) != 2 || plan.Nodes[appID] == nil || plan.Nodes[libID] == nil {
		t.Fatalf("unexpected nodes: %#v", plan.Nodes)
	}
	if len(plan.Nodes[appID].Dependencies) != 1 || plan.Nodes[appID].Dependencies[0].NodeID != libID {
		t.Fatalf("cross-environment dependency = %#v, want %s", plan.Nodes[appID].Dependencies, libID)
	}
	if len(plan.Order) != 2 || plan.Order[0] != libID || plan.Order[1] != appID {
		t.Fatalf("unexpected build order: %v", plan.Order)
	}
}

func TestCrossEnvironmentDependencyRequiresOptIn(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  stock:
    build_platform: linux/amd64
    family: debian
    base_image: img
  custom:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  local:
    type: local
    path: packages
    environments: [stock]
    packages:
      - name: lib
      - name: app
        environments: [custom]
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
build_dependencies:
  - package: lib
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	assertPlanError(t, root, `dependency "local:lib" is not compatible with target "linux/amd64" and build environment "custom"`, "allow_cross_environment")
}

func TestCrossEnvironmentDependencyPrefersSameEnvironment(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  stock:
    build_platform: linux/amd64
    family: debian
    base_image: img
  custom:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: lib
        environments: [stock, custom]
      - name: app
        environments: [custom]
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
build_dependencies:
  - package: lib
    allow_cross_environment: true
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	appID := model.NodeID("local", "app", "linux/amd64", "custom")
	libCustomID := model.NodeID("local", "lib", "linux/amd64", "custom")
	if len(plan.Nodes[appID].Dependencies) != 1 || plan.Nodes[appID].Dependencies[0].NodeID != libCustomID {
		t.Fatalf("dependency = %#v, want %s", plan.Nodes[appID].Dependencies, libCustomID)
	}
}

func TestCrossEnvironmentDependencyAmbiguous(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  stock-one:
    build_platform: linux/amd64
    family: debian
    base_image: img
  stock-two:
    build_platform: linux/amd64
    family: debian
    base_image: img
  custom:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  local:
    type: local
    path: packages
    environments: [stock-one, stock-two]
    packages:
      - name: lib
      - name: app
        environments: [custom]
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
build_dependencies:
  - package: lib
    allow_cross_environment: true
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	assertPlanError(t, root, `dependency "local:lib" is ambiguous across build environments`, "stock-one", "stock-two")
}

func TestUnknownAllowedBuildEnvironment(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  local:
    type: local
    path: packages
    environments: [ghost]
    packages:
      - name: app
`)
	assertPlanError(t, root, `package "local:app" environment "ghost" is not defined in build_environments`)
}

func TestBaseImagePackageMustAllowSourceEnvironment(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  seed:
    build_platform: linux/amd64
    family: debian
    base_image: img
  derived:
    build_platform: linux/amd64
    family: debian
    base:
      package: base-image
      source_environment: seed
repositories:
  local:
    type: local
    path: packages
    environments: [derived]
    packages:
      - name: base-image
`)
	writeFile(t, root, "packages/base-image/INFO.yaml", `schema: 1
name: base-image
version: "1"
output_type: image
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/base-image/Containerfile", "FROM scratch\n")
	assertPlanError(t, root, `package "local:base-image" is not allowed in source environment "seed"`)
}

func TestOutputPlaceholdersExpandPerNodeAndIntoDependencies(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
      - name: lib
`)
	writeFile(t, root, "packages/lib/INFO.yaml", `schema: 1
name: lib
version: 1.0.0
outputs:
  data:
    path: /out/lib-${KLEPKG_ARTIFACT_ARCH}.txt
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64, linux/arm64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/lib/Containerfile", "FROM scratch\n")
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: 1.0.0
build_dependencies:
  - package: lib
outputs:
  data:
    path: /out/${KLEPKG_ARTIFACT_ARCH}/app.txt
    filename: app-${KLEPKG_ARTIFACT_ARCH}.txt
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64, linux/arm64]
    build_platforms: [linux/amd64]
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	amd64 := plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")]
	arm64 := plan.Nodes[model.NodeID("local", "app", "linux/arm64", "debian-amd64")]
	if amd64 == nil || arm64 == nil {
		t.Fatalf("missing nodes: %#v", plan.Nodes)
	}
	if got := amd64.Outputs["data"]; got.Path != "/out/amd64/app.txt" || got.Filename != "app-amd64.txt" {
		t.Fatalf("amd64 output = %#v", got)
	}
	if got := arm64.Outputs["data"]; got.Path != "/out/arm64/app.txt" || got.Filename != "app-arm64.txt" {
		t.Fatalf("arm64 output = %#v", got)
	}
	if len(amd64.Dependencies) != 1 || amd64.Dependencies[0].Filename != "lib-amd64.txt" {
		t.Fatalf("amd64 dependency = %#v", amd64.Dependencies)
	}
	if len(arm64.Dependencies) != 1 || arm64.Dependencies[0].Filename != "lib-arm64.txt" {
		t.Fatalf("arm64 dependency = %#v", arm64.Dependencies)
	}
}

func TestPlanUsesConfiguredPaths(t *testing.T) {
	root := defaultBundle(t)
	body := strings.Replace(minimalBundleForResolve,
		"default_target: linux/amd64\n",
		"default_target: linux/amd64\npaths:\n  build: work/build\n  out: artifacts\n  dist: release\n", 1)
	patchBundle(t, root, body)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatalf("LoadPlan: %v", err)
	}
	if plan.BuildDir != "work/build" || plan.OutDir != "artifacts" || plan.DistDir != "release" {
		t.Fatalf("plan paths = %q/%q/%q", plan.BuildDir, plan.OutDir, plan.DistDir)
	}
}

func TestPackageVersionAndExportFilenameResolveFromArg(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/ARG.yaml", `schema: 1
args:
  VERSION:
    default: v1.0.0
`)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: ${VERSION}
revision: "7"
outputs:
  data:
    path: /out/data.txt
    filename: data.txt
    export_filename: app-${KLEPKG_PACKAGE_VERSION}-${KLEPKG_ARTIFACT_ARCH}.txt
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "bundle-config.yaml", `schema: 1
values:
  app/VERSION: v2.0.0
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	node := plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")]
	if node == nil {
		t.Fatal("missing app node")
	}
	if node.PackageVersion != "v2.0.0" || node.PackageRevision != "7" {
		t.Fatalf("package version/revision = %q/%q", node.PackageVersion, node.PackageRevision)
	}
	if got := node.Outputs["data"]; got.Filename != "data.txt" || got.ExportFilename != "app-v2.0.0-amd64.txt" {
		t.Fatalf("expanded output = %#v", got)
	}
	if node.Args["VERSION"] != "v2.0.0" {
		t.Fatalf("build arg VERSION = %q", node.Args["VERSION"])
	}
	if plan.DistDir != "dist" {
		t.Fatalf("dist dir = %q", plan.DistDir)
	}
}

func TestPackageVersionResolutionErrors(t *testing.T) {
	cases := []struct {
		name   string
		arg    string
		info   string
		config string
		want   string
	}{
		{
			name: "missing arg",
			info: `schema: 1
name: app
version: ${MISSING}
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: "version: undefined variable",
		},
		{
			name: "empty arg",
			arg: `schema: 1
args:
  VERSION:
    default: ""
`,
			info: `schema: 1
name: app
version: ${VERSION}
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: "resolves to an empty value",
		},
		{
			name: "secret arg",
			arg: `schema: 1
args:
  VERSION:
    type: secret
`,
			info: `schema: 1
name: app
version: ${VERSION}
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			config: `schema: 1
values: {}
`,
			want: "secret variable",
		},
		{
			name: "qualified reference",
			info: `schema: 1
name: app
version: ${other/VERSION}
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: "same package",
		},
		{
			name: "unsafe resolved version",
			arg: `schema: 1
args:
  VERSION:
    default: "bad/version"
`,
			info: `schema: 1
name: app
version: ${VERSION}
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: "unsupported characters",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := defaultBundle(t)
			if tc.arg != "" {
				writeFile(t, root, "packages/app/ARG.yaml", tc.arg)
			}
			writeFile(t, root, "packages/app/INFO.yaml", tc.info)
			if tc.config != "" {
				writeFile(t, root, "bundle-config.yaml", tc.config)
			} else if tc.name == "secret arg" {
				writeFile(t, root, ".klepkg/secrets/app/VERSION", "topsecret")
			}
			assertPlanError(t, root, tc.want)
		})
	}
}

func TestOCIExportResolvesConcatenatedReference(t *testing.T) {
	root := defaultBundle(t)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: "1.2.3"
output_type: image
outputs:
  image:
    mode: image
    name: my-image
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	patchBundle(t, root, strings.Replace(minimalBundleForResolve, "repositories:", `oci_export:
  enabled: true
  prefix: "localhost/"
repositories:`, 1))
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.OCIExportEnabled || plan.OCIPrefix != "localhost/" {
		t.Fatalf("plan OCI export = %v %q", plan.OCIExportEnabled, plan.OCIPrefix)
	}
	node := plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")]
	if node == nil {
		t.Fatalf("missing node: %#v", plan.Nodes)
	}
	if node.OCIReference != "localhost/my-image:1.2.3" {
		t.Fatalf("OCI reference = %q", node.OCIReference)
	}
	if strings.Contains(node.OCIReference, "latest") || strings.Contains(node.OCIReference, "amd64") {
		t.Fatalf("unexpected OCI reference suffix: %q", node.OCIReference)
	}

	root = defaultBundle(t)
	writeFile(t, root, "packages/app/INFO.yaml", `schema: 1
name: app
version: "1.2.3"
output_type: image
outputs:
  image:
    mode: image
    name: my-image
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	patchBundle(t, root, strings.Replace(minimalBundleForResolve, "repositories:", `oci_export:
  enabled: true
  prefix: "registry.example.com/team-"
repositories:`, 1))
	plan, err = LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	node = plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")]
	if node == nil || node.OCIReference != "registry.example.com/team-my-image:1.2.3" {
		t.Fatalf("concatenated OCI reference = %#v", node)
	}
}

func TestOCIExportDisabledAndRootfsIgnored(t *testing.T) {
	root := defaultBundle(t)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if plan.OCIExportEnabled || plan.OCIPrefix != "" {
		t.Fatalf("plan OCI export = %v %q", plan.OCIExportEnabled, plan.OCIPrefix)
	}
	if node := plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")]; node == nil || node.OCIReference != "" {
		t.Fatalf("rootfs node OCI reference = %#v", node)
	}

	root = defaultBundle(t)
	patchBundle(t, root, strings.Replace(minimalBundleForResolve, "repositories:", `oci_export:
  enabled: true
  prefix: "localhost/"
repositories:`, 1))
	plan, err = LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if node := plan.Nodes[model.NodeID("local", "app", "linux/amd64", "debian-amd64")]; node == nil || node.OCIReference != "" {
		t.Fatalf("rootfs node OCI reference = %#v", node)
	}
}

func TestOCIExportValidationErrors(t *testing.T) {
	bundleWithOCI := func(prefix string) string {
		return strings.Replace(minimalBundleForResolve, "repositories:", "oci_export:\n  enabled: true\n  prefix: "+prefix+"\nrepositories:", 1)
	}
	imageInfo := func(name, version string) string {
		return `schema: 1
name: app
version: "` + version + `"
output_type: image
outputs:
  image:
    mode: image
    name: ` + name + `
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`
	}

	t.Run("invalid tag", func(t *testing.T) {
		root := defaultBundle(t)
		writeFile(t, root, "packages/app/INFO.yaml", imageInfo("app-image", "1.2.3+build"))
		patchBundle(t, root, bundleWithOCI(`"localhost/"`))
		assertPlanError(t, root, "version", "OCI tag")
	})
	t.Run("invalid repository", func(t *testing.T) {
		root := defaultBundle(t)
		writeFile(t, root, "packages/app/INFO.yaml", imageInfo("app-image", "1.2.3"))
		patchBundle(t, root, bundleWithOCI(`"localhost/Upper-"`))
		assertPlanError(t, root, "invalid OCI repository")
	})
	t.Run("duplicate reference across packages", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "bundle.yaml", `schema: 1
default_target: linux/amd64
oci_export:
  enabled: true
  prefix: "localhost/"
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian:latest
repositories:
  local:
    packages:
      - name: app
      - name: other
    type: local
    path: packages
`)
		writeFile(t, root, "repositories.lock", "schema: 1\nrepositories: {}\n")
		writeFile(t, root, "packages/app/INFO.yaml", imageInfo("shared-image", "1.2.3"))
		writeFile(t, root, "packages/app/Containerfile", "FROM scratch\n")
		writeFile(t, root, "packages/other/INFO.yaml", strings.Replace(imageInfo("shared-image", "1.2.3"), "name: app", "name: other", 1))
		writeFile(t, root, "packages/other/Containerfile", "FROM scratch\n")
		assertPlanError(t, root, "duplicate OCI image reference", "localhost/shared-image:1.2.3")
	})
}

func TestPackageExportedFlagResolves(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian:latest
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
      - name: helper
        exported: false
`)
	writeComposedPackage(t, root, "packages/helper", "helper", "")
	writeComposedPackage(t, root, "packages/app", "app", `build_dependencies:
  - package: helper
outputs:
  data:
    path: /out/data
`)
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	appID := model.NodeID("local", "app", "linux/amd64", "debian-amd64")
	helperID := model.NodeID("local", "helper", "linux/amd64", "debian-amd64")
	if !plan.Nodes[appID].Exported {
		t.Fatal("app should default to exported")
	}
	if plan.Nodes[helperID].Exported {
		t.Fatal("helper should not be exported")
	}
}

func TestUnexportedImagePackageHasNoOCIReference(t *testing.T) {
	root := defaultBundle(t)
	patchBundle(t, root, `schema: 1
default_target: linux/amd64
oci_export:
  enabled: true
  prefix: localhost/
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian:latest
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
      - name: internal
        exported: false
`)
	writeFile(t, root, "packages/internal/INFO.yaml", `schema: 1
name: internal
version: 1.0.0
output_type: image
outputs:
  image:
    mode: image
    name: internal-image
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "packages/internal/Containerfile", "FROM scratch\n")
	plan, err := LoadPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	id := model.NodeID("local", "internal", "linux/amd64", "debian-amd64")
	if got := plan.Nodes[id].OCIReference; got != "" {
		t.Fatalf("unexported image OCI reference = %q, want empty", got)
	}
}

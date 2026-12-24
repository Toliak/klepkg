package resolve

import "testing"

func writeComposedPackage(t *testing.T, root, rel, name, extra string) {
	t.Helper()
	info := `schema: 1
name: ` + name + `
version: "1"
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`
	if extra != "" {
		info = `schema: 1
name: ` + name + `
version: "1"
` + extra + `containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`
	}
	writeFile(t, root, rel+"/INFO.yaml", info)
	writeFile(t, root, rel+"/Containerfile", "FROM scratch\n")
}

func writeRootWithApp(t *testing.T, root string) {
	t.Helper()
	writeFile(t, root, "bundle.yaml", `schema: 1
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
`)
	writeFile(t, root, "repositories.lock", "schema: 1\nrepositories: {}\n")
	writeComposedPackage(t, root, "packages/app", "app", "")
}

func TestComposedGitBundleRequiresLock(t *testing.T) {
	root := t.TempDir()
	writeRootWithApp(t, root)
	writeFile(t, root, "bundle.yaml", `schema: 1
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
bundles:
  child:
    type: git
    url: https://example.invalid/child.git
    ref: HEAD
    packages:
      - name: lib
        local_name: child-lib
`)
	assertPlanError(t, root, `git bundle "child" has no lock entry`)
}

func TestComposedPackageDependencyMustBeImported(t *testing.T) {
	root := t.TempDir()
	writeRootWithApp(t, root)
	writeFile(t, root, "child/bundle.yaml", `schema: 1
default_target: linux/amd64
build_environments:
  seed:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  packages:
    type: local
    path: packages
    packages:
      - name: lib
      - name: app
`)
	writeComposedPackage(t, root, "child/packages/lib", "lib", "")
	writeComposedPackage(t, root, "child/packages/app", "app", `build_dependencies:
  - package: lib
outputs:
  data:
    path: /out/data
`)
	writeFile(t, root, "bundle.yaml", `schema: 1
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
bundles:
  child:
    type: local
    path: child
    packages:
      - name: app
        local_name: child-app
`)
	assertPlanError(t, root, `dependency package "lib"`, "not imported")
}

func TestComposedPackageAllowedEnvironmentsMustBeImported(t *testing.T) {
	root := t.TempDir()
	writeRootWithApp(t, root)
	writeFile(t, root, "child/bundle.yaml", `schema: 1
default_target: linux/amd64
build_environments:
  seed:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  packages:
    type: local
    path: packages
    environments: [seed]
    packages:
      - name: lib
`)
	writeComposedPackage(t, root, "child/packages/lib", "lib", "")
	writeFile(t, root, "bundle.yaml", `schema: 1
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
bundles:
  child:
    type: local
    path: child
    packages:
      - name: lib
        local_name: child-lib
`)
	assertPlanError(t, root, `imported package "lib" has no imported allowed build environment`)
}

func TestComposedEnvironmentBaseReferencesMustBeImported(t *testing.T) {
	root := t.TempDir()
	writeRootWithApp(t, root)
	writeFile(t, root, "child/bundle.yaml", `schema: 1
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
      package: image
      source_environment: seed
repositories:
  packages:
    type: local
    path: packages
    packages:
      - name: image
`)
	writeFile(t, root, "child/packages/image/INFO.yaml", `schema: 1
name: image
version: "1"
output_type: image
outputs:
  image:
    mode: image
    name: image
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`)
	writeFile(t, root, "child/packages/image/Containerfile", "FROM scratch\n")
	writeFile(t, root, "bundle.yaml", `schema: 1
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
bundles:
  child:
    type: local
    path: child
    environments:
      - name: derived
        local_name: child-derived
`)
	assertPlanError(t, root, `environment "derived" base package "image" is not imported`)
}

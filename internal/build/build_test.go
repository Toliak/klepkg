package build

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/toliak/klepkg/internal/diag"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/optional"
)

func makeTestPackage(t *testing.T, root, name string) (string, string) {
	t.Helper()
	dir := filepath.Join(root, "packages", name)
	if err := os.MkdirAll(filepath.Join(dir, "overlay"), 0o755); err != nil {
		t.Fatal(err)
	}
	containerfile := filepath.Join(dir, "Containerfile")
	if err := os.WriteFile(containerfile, []byte("FROM ${BASE_IMAGE}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "INFO.yaml"), []byte("name: "+name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ARG.yaml"), []byte("args: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "overlay", "marker"), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, containerfile
}

func newTestPlan(t *testing.T, root string) *model.Plan {
	t.Helper()
	baseDir, baseContainerfile := makeTestPackage(t, root, "base")
	appDir, appContainerfile := makeTestPackage(t, root, "app")
	baseID := model.NodeID("local", "base", "linux/amd64", "debian-amd64")
	appID := model.NodeID("local", "app", "linux/amd64", "debian-amd64")
	base := &model.Node{
		ID:               baseID,
		Repository:       "local",
		Package:          "base",
		LocalName:        "base",
		PackageVersion:   "1.0",
		PackageRevision:  "1",
		PackageDir:       baseDir,
		Target:           "linux/amd64",
		BuildEnvironment: "debian-amd64",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		BaseImage:        "docker.io/library/debian@sha256:abc",
		Exported:         true,
		Containerfile:    baseContainerfile,
		Args: map[string]string{
			"BASE_IMAGE":            "docker.io/library/debian@sha256:abc",
			"KLEPKG_BUILD_PLATFORM": "linux/amd64",
			"FOO":                   "bar",
		},
		Outputs: map[string]model.Output{
			"lib": {Path: "/out/lib.txt", Mode: model.OutputModeRaw, Filename: "lib.txt"},
			"src": {Path: "/out/src.tar.gz", Mode: model.OutputModeRaw, Filename: "src.tar.gz"},
		},
	}
	app := &model.Node{
		ID:               appID,
		Repository:       "local",
		Package:          "app",
		LocalName:        "app",
		PackageVersion:   "1.0",
		PackageRevision:  "1",
		PackageDir:       appDir,
		Target:           "linux/amd64",
		BuildEnvironment: "debian-amd64",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		BaseImage:        "docker.io/library/debian@sha256:abc",
		Exported:         true,
		Containerfile:    appContainerfile,
		Args:             map[string]string{"BASE_IMAGE": "docker.io/library/debian@sha256:abc"},
		Outputs: map[string]model.Output{
			"bin": {Path: "/out/bin.txt", Mode: model.OutputModeRaw, Filename: "bin.txt"},
		},
		Dependencies: []model.ArtifactRef{
			{NodeID: baseID, DependencyName: "base", Repository: "local", Package: "base", LocalName: "base", Artifact: "lib", Mode: model.OutputModeRaw, Filename: "lib.txt"},
			{NodeID: baseID, DependencyName: "base", Repository: "local", Package: "base", LocalName: "base", Artifact: "src", Mode: model.OutputModeRaw, Filename: "src.tar.gz"},
		},
	}
	return &model.Plan{
		Root:          root,
		DefaultTarget: "linux/amd64",
		BuildDir:      "build",
		OutDir:        "out",
		DistDir:       "dist",
		Nodes:         map[string]*model.Node{baseID: base, appID: app},
		Order:         []string{baseID, appID},
	}
}

func writeFakePodman(t *testing.T, root string) (string, string) {
	t.Helper()
	bindir := filepath.Join(root, "bin")
	if err := os.MkdirAll(bindir, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "podman.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> ` + log + `
case "${1:-}" in
load)
	if [ -n "${KLEPKG_FAKE_PODMAN_FAIL_LOAD:-}" ]; then exit 9; fi
	exit 0
	;;
tag|image)
	exit 0
	;;
save)
	prev=''
	for a in "$@"; do
		if [ "$prev" = 1 ]; then
			printf 'oci-%s' "$(date +%s%N)" > "$a"
			exit 0
		fi
		prev=''
		if [ "$a" = -o ]; then prev=1; fi
	done
	exit 1
	;;
esac
out=''
cf=''
prev=''
for a in "$@"; do
	if [ "$prev" = 1 ]; then cf=$a; fi
	prev=''
	if [ "$a" = -f ]; then prev=1; fi
	case "$a" in
	type=local,dest=*) out=${a#type=local,dest=} ;;
	esac
done
if [ -z "$out" ]; then
	exit 0
fi
case "$cf" in
*/base/*)
	if grep -q '# fail' "$cf"; then exit 7; fi
	mkdir -p "$out/out"
	if grep -q '# missing' "$cf"; then
		exit 0
	fi
	if grep -q '# changed' "$cf"; then
		printf 'lib2\n' > "$out/out/lib.txt"
	else
		printf 'lib\n' > "$out/out/lib.txt"
	fi
	printf 'src\n' > "$out/out/src.tar.gz"
	;;
*/app/*)
	mkdir -p "$out/out"
	printf 'bin\n' > "$out/out/bin.txt"
	;;
*/imagebase/*)
	;;
*/imageapp/*)
	mkdir -p "$out/out"
	printf 'data\n' > "$out/out/data.txt"
	;;
*secret*)
	mkdir -p "$out/out"
	printf 'secret\n' > "$out/out/secret.txt"
	;;
*)
	exit 2
	;;
esac
`
	path := filepath.Join(bindir, "podman")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bindir+":"+os.Getenv("PATH"))
	return bindir, log
}

func clearLog(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func testStampInfo(t *testing.T, root, name string) (time.Time, string) {
	t.Helper()
	stamp := filepath.Join(root, "build", "linux-amd64", "debian-amd64", name, ".stamp")
	info, err := os.Stat(stamp)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(stamp)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime(), string(data)
}

func runTestBuild(t *testing.T, plan *model.Plan, opts Options) {
	t.Helper()
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Build(plan, opts); err != nil {
		log, _ := os.ReadFile(filepath.Join(plan.Root, "podman.log"))
		t.Fatalf("build failed: %v\npodman log:\n%s", err, log)
	}
}

func TestBuildNoOpDependencyAndStampInvalidation(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := newTestPlan(t, root)
	_, log := writeFakePodman(t, root)

	runTestBuild(t, plan, Options{Target: "linux/amd64"})
	baseTime, _ := testStampInfo(t, root, "base")
	appTime, _ := testStampInfo(t, root, "app")
	clearLog(t, log)
	runTestBuild(t, plan, Options{Target: "linux/amd64"})
	if got := readLog(t, log); got != "" {
		t.Fatalf("no-op build invoked podman:\n%s", got)
	}
	if got, _ := testStampInfo(t, root, "base"); !got.Equal(baseTime) {
		t.Fatal("no-op build modified base stamp")
	}
	if got, _ := testStampInfo(t, root, "app"); !got.Equal(appTime) {
		t.Fatal("no-op build modified app stamp")
	}

	base := plan.Nodes[plan.Order[0]]
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(base.Containerfile, later, later); err != nil {
		t.Fatal(err)
	}
	runTestBuild(t, plan, Options{Target: "linux/amd64"})
	if got := readLog(t, log); got != "" {
		t.Fatalf("mtime-only change invoked podman:\n%s", got)
	}

	if err := os.WriteFile(base.Containerfile, []byte("FROM ${BASE_IMAGE}\n# recipe-only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clearLog(t, log)
	runTestBuild(t, plan, Options{Target: "linux/amd64"})
	newBase, _ := testStampInfo(t, root, "base")
	newApp, _ := testStampInfo(t, root, "app")
	if !newBase.After(baseTime) {
		t.Fatal("changed base recipe did not rebuild base")
	}
	if !newApp.Equal(appTime) {
		t.Fatal("unchanged dependency output rebuilt app")
	}
	if got := readLog(t, log); !strings.Contains(got, "/base/Containerfile") || strings.Contains(got, "/app/Containerfile") {
		t.Fatalf("recipe-only change rebuilt wrong nodes:\n%s", got)
	}

	if err := os.WriteFile(base.Containerfile, []byte("FROM ${BASE_IMAGE}\n# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clearLog(t, log)
	runTestBuild(t, plan, Options{Target: "linux/amd64"})
	changedBase, _ := testStampInfo(t, root, "base")
	changedApp, _ := testStampInfo(t, root, "app")
	if !changedBase.After(newBase) || !changedApp.After(newApp) {
		t.Fatal("changed dependency artifact did not rebuild base and app")
	}
	if got := readLog(t, log); !strings.Contains(got, "/base/Containerfile") || !strings.Contains(got, "/app/Containerfile") {
		t.Fatalf("changed dependency artifact rebuilt wrong nodes:\n%s", got)
	}

	baseOut := filepath.Join(root, "out", "linux-amd64", "debian-amd64", "base", "lib", "lib.txt")
	if err := os.WriteFile(baseOut, []byte("damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	clearLog(t, log)
	runTestBuild(t, plan, Options{Target: "linux/amd64"})
	if got, _ := testStampInfo(t, root, "base"); !got.After(changedBase) {
		t.Fatal("damaged output did not rebuild base")
	}
	if got, _ := testStampInfo(t, root, "app"); !got.Equal(changedApp) {
		t.Fatal("rebuilt dependency with unchanged key rebuilt app")
	}

	baseStamp := filepath.Join(root, "build", "linux-amd64", "debian-amd64", "base", ".stamp")
	if err := os.WriteFile(baseStamp, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clearLog(t, log)
	runTestBuild(t, plan, Options{Target: "linux/amd64"})
	if _, data := testStampInfo(t, root, "base"); !strings.Contains(data, "schema=2\nkey=") {
		t.Fatalf("legacy stamp was not replaced: %s", data)
	}
	if got, _ := testStampInfo(t, root, "app"); !got.Equal(changedApp) {
		t.Fatal("legacy base stamp invalidation rebuilt app")
	}
}

func TestBuildFailureCleansStampAndPreservesPublishedOutput(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := newTestPlan(t, root)
	writeFakePodman(t, root)
	runTestBuild(t, plan, Options{Package: "base"})
	output := filepath.Join(root, "out", "linux-amd64", "debian-amd64", "base", "lib", "lib.txt")
	base := plan.Nodes[plan.Order[0]]
	original, err := os.ReadFile(base.Containerfile)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(base.Containerfile, append(original, []byte("# fail\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Build(plan, Options{Package: "base"}); err == nil {
		t.Fatal("failing build unexpectedly succeeded")
	}
	if _, err := os.Stat(filepath.Join(root, "build", "linux-amd64", "debian-amd64", "base", ".stamp")); !os.IsNotExist(err) {
		t.Fatalf("failed build left stamp: %v", err)
	}
	if got, err := os.ReadFile(output); err != nil || string(got) != "lib\n" {
		t.Fatalf("failed build damaged published output: %q, %v", got, err)
	}

	if err := os.WriteFile(base.Containerfile, []byte("FROM ${BASE_IMAGE}\n# missing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = ex.Build(plan, Options{Package: "base"})
	if err == nil || !strings.Contains(err.Error(), "missing declared output: lib") {
		t.Fatalf("missing output error = %v", err)
	}
	if got, err := os.ReadFile(output); err != nil || string(got) != "lib\n" {
		t.Fatalf("missing-output build damaged published output: %q, %v", got, err)
	}
}

func TestBuildSecretsDoNotEnterArgumentsOrManifests(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := newTestPlan(t, root)
	base := plan.Nodes[plan.Order[0]]
	baseID := base.ID
	secretDir, secretCF := makeTestPackage(t, root, "secretpkg")
	base.PackageDir = secretDir
	base.Containerfile = secretCF
	base.Outputs = map[string]model.Output{
		"secret": {Path: "/out/secret.txt", Mode: model.OutputModeRaw, Filename: "secret.txt"},
	}
	base.Dependencies = nil
	base.Secrets = map[string]model.SecretRef{
		"TOKEN": {Path: ".klepkg/secrets/base/TOKEN", Required: true, Present: true},
	}
	plan.Nodes = map[string]*model.Node{baseID: base}
	plan.Order = []string{baseID}
	secretPath := filepath.Join(root, ".klepkg", "secrets", "base", "TOKEN")
	if err := os.MkdirAll(filepath.Dir(secretPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretPath, []byte("s3cr3t"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, log := writeFakePodman(t, root)
	var stdout, stderr bytes.Buffer
	ex := Executor{Stdout: &stdout, Stderr: &stderr}
	if err := ex.Build(plan, Options{Package: "base"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readLog(t, log), "s3cr3t") || strings.Contains(stdout.String()+stderr.String(), "s3cr3t") {
		t.Fatal("secret value leaked into Podman arguments or output")
	}
	manifest, err := os.ReadFile(filepath.Join(root, "out", "linux-amd64", "debian-amd64", "base", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(manifest), "s3cr3t") {
		t.Fatal("secret value leaked into manifest")
	}
	if err := os.Remove(secretPath); err != nil {
		t.Fatal(err)
	}
	if err := ex.Build(plan, Options{Package: "base"}); err == nil || !strings.Contains(err.Error(), "missing required secret: TOKEN") {
		t.Fatalf("missing required secret error = %v", err)
	}
}

func TestDistPublishesAndReplaces(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := newTestPlan(t, root)
	writeFakePodman(t, root)
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Dist(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"lib.txt": "lib\n", "src.tar.gz": "src\n", "bin.txt": "bin\n"} {
		got, err := os.ReadFile(filepath.Join(root, "dist", name))
		if err != nil || string(got) != want {
			t.Fatalf("dist/%s = %q, %v", name, got, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "dist", "stale"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ex.Dist(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "stale")); !os.IsNotExist(err) {
		t.Fatalf("replace left stale file: %v", err)
	}
	if err := ex.Dist(plan, Options{Target: "linux/arm64"}); err == nil || !strings.Contains(err.Error(), "unknown target") {
		t.Fatalf("unknown target dist error = %v", err)
	}
}

func TestPlanIsReadOnlyAndSelectsGraph(t *testing.T) {
	root := t.TempDir()
	plan := newTestPlan(t, root)
	var out bytes.Buffer
	ex := Executor{Stdout: &out, Stderr: &bytes.Buffer{}}
	if err := ex.Plan(plan, Options{Package: "app", Target: "linux/amd64"}); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"node local:base@linux/amd64@debian-amd64",
		"node local:app@linux/amd64@debian-amd64",
		"--build-context deps_base=",
		"--output type=local,dest=",
		"artifacts:",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("plan output missing %q:\n%s", want, text)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "build")); !os.IsNotExist(err) {
		t.Fatalf("plan created build state: %v", err)
	}
}

func TestCleanRemovesConfiguredAndGeneratedPaths(t *testing.T) {
	root := t.TempDir()
	bundle := `schema: 1
default_target: linux/amd64
paths:
  build: work/build
  out: artifacts
  dist: release
build_environments:
  e:
    build_platform: linux/amd64
    family: alpine
    base_image: docker.io/library/alpine:3
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: x
`
	if err := os.WriteFile(filepath.Join(root, "bundle.yaml"), []byte(bundle), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"work/build", "artifacts", "release", ".klepkg/generated", ".klepkg/tool", ".klepkg/secrets", ".klepkg/repos"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name, "marker"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Clean(root); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"work/build", "artifacts", "release", ".klepkg/generated"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("clean left %s: %v", name, err)
		}
	}
	for _, name := range []string{".klepkg/tool", ".klepkg/secrets", ".klepkg/repos"} {
		if _, err := os.Stat(filepath.Join(root, name, "marker")); err != nil {
			t.Fatalf("clean removed state %s: %v", name, err)
		}
	}
}

func TestChooseEnvironment(t *testing.T) {
	mk := func(env, platform string) *nodeData {
		return &nodeData{Node: &model.Node{BuildEnvironment: env, BuildPlatform: platform}}
	}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("requires linux amd64 or arm64 host")
	}
	host := "linux/" + runtime.GOARCH
	got, err := chooseEnvironment([]*nodeData{mk("native", host), mk("other", "linux/other")}, "")
	if err != nil || got.Node.BuildEnvironment != "native" {
		t.Fatalf("unique native = %v, %v", got, err)
	}
	got, err = chooseEnvironment([]*nodeData{mk("native", host), mk("other", "linux/other")}, "other")
	if err != nil || got.Node.BuildEnvironment != "other" {
		t.Fatalf("explicit = %v, %v", got, err)
	}
	if _, err := chooseEnvironment([]*nodeData{mk("native", host)}, "missing"); err == nil || !strings.Contains(err.Error(), "is not allowed for this package/target") {
		t.Fatalf("disallowed error = %v", err)
	}
	if _, err := chooseEnvironment([]*nodeData{mk("other", "linux/other")}, ""); err == nil {
		t.Fatal("missing host match succeeded")
	}
	if _, err := chooseEnvironment([]*nodeData{mk("one", host), mk("two", host)}, ""); err == nil {
		t.Fatal("ambiguous host match succeeded")
	}
}

func imageOnlyPlan(t *testing.T, root string) *model.Plan {
	t.Helper()
	dir, containerfile := makeTestPackage(t, root, "base")
	baseID := model.NodeID("local", "base", "linux/amd64", "debian-amd64")
	base := &model.Node{
		ID:               baseID,
		Repository:       "local",
		Package:          "base",
		LocalName:        "base",
		PackageDir:       dir,
		PackageVersion:   "1.0",
		PackageRevision:  "1",
		Target:           "linux/amd64",
		BuildEnvironment: "debian-amd64",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		BaseImage:        "docker.io/library/debian@sha256:abc",
		Exported:         true,
		OutputType:       model.OutputTypeImage,
		Containerfile:    containerfile,
		Args:             map[string]string{"BASE_IMAGE": "docker.io/library/debian@sha256:abc"},
		Outputs: map[string]model.Output{
			"image": {Mode: model.OutputModeImage, Name: "base-image", ExportFilename: "base-1.0.0.oci.tar"},
		},
		OCIReference: "localhost/base-image:1.0.0",
	}
	return &model.Plan{
		Root:             root,
		DefaultTarget:    "linux/amd64",
		BuildDir:         "build",
		OutDir:           "out",
		DistDir:          "dist",
		OCIExportEnabled: true,
		OCIPrefix:        "localhost/",
		Nodes:            map[string]*model.Node{baseID: base},
		Order:            []string{baseID},
	}
}

func TestBuildDoesNotExportOCI(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := imageOnlyPlan(t, root)
	_, log := writeFakePodman(t, root)
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Build(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	got := readLog(t, log)
	for _, unwanted := range []string{"load -i ", "\ntag "} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("build unexpectedly performed OCI export %q:\n%s", unwanted, got)
		}
	}
	if strings.Contains(got, "localhost/base-image:1.0.0") {
		t.Fatalf("build unexpectedly referenced final OCI tag:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(root, "out", "linux-amd64", "debian-amd64", "base", "image.oci.tar")); err != nil {
		t.Fatal(err)
	}
}

func TestDistExportsOCIOnNoOp(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := imageOnlyPlan(t, root)
	_, log := writeFakePodman(t, root)
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Dist(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "base-1.0.0.oci.tar")); err != nil {
		t.Fatal(err)
	}
	clearLog(t, log)
	if err := ex.Dist(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	got := readLog(t, log)
	tempTag := "localhost/klepkg-linux-amd64-debian-amd64-base:image"
	finalRef := "localhost/base-image:1.0.0"
	for _, want := range []string{"load -i ", "tag " + tempTag + " " + finalRef, "image rm " + tempTag} {
		if !strings.Contains(got, want) {
			t.Fatalf("no-op OCI export log missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "build --platform") {
		t.Fatalf("no-op dist invoked podman build:\n%s", got)
	}
}

func TestDistOCIFailurePreservesDist(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := imageOnlyPlan(t, root)
	writeFakePodman(t, root)
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Dist(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(root, "dist", "sentinel")
	if err := os.WriteFile(sentinel, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, "dist", "base-1.0.0.oci.tar")
	before, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KLEPKG_FAKE_PODMAN_FAIL_LOAD", "1")
	if err := ex.Dist(plan, Options{}); err == nil || !strings.Contains(err.Error(), "load OCI archive") {
		t.Fatalf("failed OCI export error = %v", err)
	}
	if got, err := os.ReadFile(sentinel); err != nil || string(got) != "keep" {
		t.Fatalf("failed OCI export replaced dist sentinel: %q, %v", got, err)
	}
	if got, err := os.ReadFile(archive); err != nil || !bytes.Equal(got, before) {
		t.Fatalf("failed OCI export changed dist archive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "build", "linux-amd64", "debian-amd64", "base", ".stamp")); err != nil {
		t.Fatalf("failed OCI export removed build stamp: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "dist.tmp")); !os.IsNotExist(err) {
		t.Fatalf("failed OCI export left dist.tmp: %v", err)
	}
}

func imageConsumerPlan(t *testing.T, root string) (*model.Plan, string) {
	t.Helper()
	baseDir, baseCF := makeTestPackage(t, root, "imagebase")
	appDir, appCF := makeTestPackage(t, root, "imageapp")
	baseID := model.NodeID("local", "imagebase", "linux/amd64", "seed-env")
	appID := model.NodeID("local", "imageapp", "linux/arm64", "production-env")
	base := &model.Node{
		ID:               baseID,
		Repository:       "local",
		Package:          "imagebase",
		LocalName:        "imagebase",
		PackageDir:       baseDir,
		PackageVersion:   "1.0",
		PackageRevision:  "1",
		Target:           "linux/amd64",
		BuildEnvironment: "seed-env",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		BaseImage:        "docker.io/library/debian@sha256:abc",
		Exported:         true,
		OutputType:       model.OutputTypeImage,
		Containerfile:    baseCF,
		Args:             map[string]string{"BASE_IMAGE": "docker.io/library/debian@sha256:abc"},
		Outputs: map[string]model.Output{
			"image": {Mode: model.OutputModeImage, ExportFilename: "imagebase.oci.tar"},
		},
	}
	app := &model.Node{
		ID:               appID,
		Repository:       "local",
		Package:          "imageapp",
		LocalName:        "imageapp",
		PackageDir:       appDir,
		PackageVersion:   "1.0",
		PackageRevision:  "1",
		Target:           "linux/arm64",
		BuildEnvironment: "production-env",
		BuildPlatform:    "linux/amd64",
		Family:           "debian",
		Exported:         true,
		OutputType:       model.OutputTypeRootfs,
		Containerfile:    appCF,
		Outputs: map[string]model.Output{
			"data": {Path: "/out/data.txt", Mode: model.OutputModeRaw},
		},
		BaseImageSource: optional.Some(model.BaseImageSource{
			NodeID:     baseID,
			Repository: "local",
			Package:    "imagebase",
			LocalName:  "imagebase",
			Artifact:   "image",
		}),
	}
	return &model.Plan{
		Root:          root,
		DefaultTarget: "linux/arm64",
		BuildDir:      "build",
		OutDir:        "out",
		DistDir:       "dist",
		Nodes:         map[string]*model.Node{baseID: base, appID: app},
		Order:         []string{baseID, appID},
	}, baseCF
}

func TestImageBaseUsesBuildKeyNotArchiveBytes(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan, baseCF := imageConsumerPlan(t, root)
	_, log := writeFakePodman(t, root)
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	run := func() {
		t.Helper()
		if err := ex.Build(plan, Options{}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	baseStamp := filepath.Join(root, "build", "linux-amd64", "seed-env", "imagebase", ".stamp")
	appStamp := filepath.Join(root, "build", "linux-arm64", "production-env", "imageapp", ".stamp")
	archive := filepath.Join(root, "out", "linux-amd64", "seed-env", "imagebase", "image.oci.tar")
	baseBefore, _ := os.Stat(baseStamp)
	appBefore, _ := os.Stat(appStamp)
	archiveBefore, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, []byte("damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	clearLog(t, log)
	run()
	baseAfter, _ := os.Stat(baseStamp)
	appAfter, _ := os.Stat(appStamp)
	archiveAfter, _ := os.ReadFile(archive)
	if !baseAfter.ModTime().After(baseBefore.ModTime()) {
		t.Fatal("damaged image archive did not rebuild base")
	}
	if bytes.Equal(archiveBefore, archiveAfter) {
		t.Fatal("image rebuild did not change archive bytes")
	}
	if !appAfter.ModTime().Equal(appBefore.ModTime()) {
		t.Fatal("different archive bytes invalidated consumer")
	}
	if strings.Contains(readLog(t, log), "/imageapp/Containerfile") {
		t.Fatal("consumer rebuilt for unchanged base build key")
	}
	if err := os.WriteFile(baseCF, []byte("FROM ${BASE_IMAGE}\n# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run()
	baseChanged, _ := os.Stat(baseStamp)
	appChanged, _ := os.Stat(appStamp)
	if !baseChanged.ModTime().After(baseAfter.ModTime()) || !appChanged.ModTime().After(appAfter.ModTime()) {
		t.Fatal("changed image build key did not rebuild base and consumer")
	}
}

func TestDistOmitsUnexportedPackageButBuildsDependency(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := newTestPlan(t, root)
	baseID := model.NodeID("local", "base", "linux/amd64", "debian-amd64")
	plan.Nodes[baseID].Exported = false
	writeFakePodman(t, root)
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Dist(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "dist", "bin.txt")); err != nil || string(got) != "bin\n" {
		t.Fatalf("dist/bin.txt = %q, %v", got, err)
	}
	for _, name := range []string{"lib.txt", "src.tar.gz"} {
		if _, err := os.Stat(filepath.Join(root, "dist", name)); !os.IsNotExist(err) {
			t.Fatalf("unexported package artifact %s present in dist: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "build", "linux-amd64", "debian-amd64", "base", ".stamp")); err != nil {
		t.Fatalf("unexported dependency was not built: %v", err)
	}
	if err := ex.Build(plan, Options{Package: "base"}); err != nil {
		t.Fatalf("explicit build of unexported package failed: %v", err)
	}
	var out bytes.Buffer
	ex.Stdout = &out
	if err := ex.Plan(plan, Options{Package: "base"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "exported: false") || !strings.Contains(out.String(), "(not exported)") {
		t.Fatalf("plan output does not mark package unexported:\n%s", out.String())
	}
}

func TestDistOmitsUnexportedImageOCIExport(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := imageOnlyPlan(t, root)
	baseID := model.NodeID("local", "base", "linux/amd64", "debian-amd64")
	plan.Nodes[baseID].Exported = false
	_, log := writeFakePodman(t, root)
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Dist(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "dist", "base-1.0.0.oci.tar")); !os.IsNotExist(err) {
		t.Fatalf("unexported image archive present in dist: %v", err)
	}
	got := readLog(t, log)
	if strings.Contains(got, "load -i ") || strings.Contains(got, "\ntag ") {
		t.Fatalf("unexported image was exported to OCI storage:\n%s", got)
	}
	if err := ex.Build(plan, Options{}); err != nil {
		t.Fatalf("explicit build of unexported image failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "out", "linux-amd64", "debian-amd64", "base", "image.oci.tar")); err != nil {
		t.Fatalf("unexported image structured artifact missing: %v", err)
	}
}

func TestAcceptStaleCacheKeepsBaseImageConsumersCached(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan, _ := imageConsumerPlan(t, root)
	_, log := writeFakePodman(t, root)
	var stdout, stderr bytes.Buffer
	ex := Executor{Stdout: &stdout, Stderr: &stderr}
	if err := ex.Build(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	baseID := model.NodeID("local", "imagebase", "linux/amd64", "seed-env")
	baseStamp := filepath.Join(root, "build", "linux-amd64", "seed-env", "imagebase", ".stamp")
	appStamp := filepath.Join(root, "build", "linux-arm64", "production-env", "imageapp", ".stamp")
	baseBefore, err := os.ReadFile(baseStamp)
	if err != nil {
		t.Fatal(err)
	}
	appBefore, err := os.ReadFile(appStamp)
	if err != nil {
		t.Fatal(err)
	}
	baseInfoBefore, err := os.Stat(baseStamp)
	if err != nil {
		t.Fatal(err)
	}
	appInfoBefore, err := os.Stat(appStamp)
	if err != nil {
		t.Fatal(err)
	}

	plan.Nodes[baseID].PackageRevision = "2"
	clearLog(t, log)
	stdout.Reset()
	stderr.Reset()
	if err := ex.Build(plan, Options{AcceptStaleCache: []string{"imagebase"}}); err != nil {
		t.Fatalf("stale cached build failed: %v", err)
	}
	if got := readLog(t, log); got != "" {
		t.Fatalf("stale cached build invoked podman:\n%s", got)
	}
	if got, _ := os.ReadFile(baseStamp); !bytes.Equal(got, baseBefore) {
		t.Fatal("stale cached base stamp changed")
	}
	if got, _ := os.ReadFile(appStamp); !bytes.Equal(got, appBefore) {
		t.Fatal("stale cached consumer stamp changed")
	}
	baseInfoAfter, _ := os.Stat(baseStamp)
	appInfoAfter, _ := os.Stat(appStamp)
	if !baseInfoAfter.ModTime().Equal(baseInfoBefore.ModTime()) {
		t.Fatal("stale cached base stamp was rewritten")
	}
	if !appInfoAfter.ModTime().Equal(appInfoBefore.ModTime()) {
		t.Fatal("stale cached consumer stamp was rewritten")
	}
	if !strings.Contains(stderr.String(), "accepting stale cached result for local:imagebase@linux/amd64@seed-env") {
		t.Fatalf("stale cached warning missing: %q", stderr.String())
	}

	ex.LogLevel = diag.LevelError
	stderr.Reset()
	if err := ex.Build(plan, Options{AcceptStaleCache: []string{"imagebase"}}); err != nil {
		t.Fatalf("stale cached build with log level error failed: %v", err)
	}
	if strings.Contains(stderr.String(), "accepting stale cached result") {
		t.Fatalf("stale cached warning was not suppressed at error level: %q", stderr.String())
	}
	ex.LogLevel = diag.LevelInfo

	clearLog(t, log)
	stderr.Reset()
	if err := ex.Build(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	got := readLog(t, log)
	if !strings.Contains(got, "/imagebase/Containerfile") || !strings.Contains(got, "/imageapp/Containerfile") {
		t.Fatalf("normal build after revision change did not rebuild base and consumer:\n%s", got)
	}
}

func TestAcceptStaleCacheRejectsInvalidCachedResult(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	tests := []struct {
		name   string
		damage func(t *testing.T, root string)
	}{
		{
			name: "damaged output",
			damage: func(t *testing.T, root string) {
				t.Helper()
				archive := filepath.Join(root, "out", "linux-amd64", "seed-env", "imagebase", "image.oci.tar")
				if err := os.WriteFile(archive, []byte("damaged"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "missing stamp",
			damage: func(t *testing.T, root string) {
				t.Helper()
				stamp := filepath.Join(root, "build", "linux-amd64", "seed-env", "imagebase", ".stamp")
				if err := os.Remove(stamp); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			plan, _ := imageConsumerPlan(t, root)
			_, log := writeFakePodman(t, root)
			ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
			if err := ex.Build(plan, Options{}); err != nil {
				t.Fatal(err)
			}
			baseID := model.NodeID("local", "imagebase", "linux/amd64", "seed-env")
			plan.Nodes[baseID].PackageRevision = "2"
			tc.damage(t, root)
			clearLog(t, log)
			err := ex.Build(plan, Options{AcceptStaleCache: []string{"imagebase"}})
			if err == nil || !strings.Contains(err.Error(), `no valid cached result for package "imagebase"`) {
				t.Fatalf("invalid stale cache error = %v", err)
			}
			if got := readLog(t, log); got != "" {
				t.Fatalf("invalid stale cache invoked podman:\n%s", got)
			}
		})
	}
}

func TestAcceptStaleCacheValidatesSelectionAndShowsInPlan(t *testing.T) {
	root := t.TempDir()
	plan := newTestPlan(t, root)
	_, log := writeFakePodman(t, root)
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Build(plan, Options{Package: "base", AcceptStaleCache: []string{"app"}}); err == nil || !strings.Contains(err.Error(), `package "app" is not in the selected build`) {
		t.Fatalf("unselected stale package error = %v", err)
	}
	if err := ex.Build(plan, Options{Package: "base", AcceptStaleCache: []string{""}}); err == nil || !strings.Contains(err.Error(), "package name must not be empty") {
		t.Fatalf("empty stale package error = %v", err)
	}
	if got := readLog(t, log); got != "" {
		t.Fatalf("invalid stale selection invoked podman:\n%s", got)
	}
	var out bytes.Buffer
	ex.Stdout = &out
	if err := ex.Plan(plan, Options{Package: "base", AcceptStaleCache: []string{"base"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "accept stale cache: true") {
		t.Fatalf("plan omits stale cache selection:\n%s", out.String())
	}
}

func TestDistAcceptStaleCacheReusesCachedOutputs(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("fixture selects linux/amd64")
	}
	root := t.TempDir()
	plan := newTestPlan(t, root)
	_, log := writeFakePodman(t, root)
	ex := Executor{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := ex.Dist(plan, Options{}); err != nil {
		t.Fatal(err)
	}
	baseID := model.NodeID("local", "base", "linux/amd64", "debian-amd64")
	plan.Nodes[baseID].PackageRevision = "2"
	clearLog(t, log)
	if err := ex.Dist(plan, Options{AcceptStaleCache: []string{"base"}}); err != nil {
		t.Fatalf("stale cached dist failed: %v", err)
	}
	if got := readLog(t, log); got != "" {
		t.Fatalf("stale cached dist invoked podman:\n%s", got)
	}
	if got, err := os.ReadFile(filepath.Join(root, "dist", "bin.txt")); err != nil || string(got) != "bin\n" {
		t.Fatalf("stale cached dist output = %q, %v", got, err)
	}
}

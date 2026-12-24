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

func TestExpandPackageResolvesOnlySamePackageNonSecrets(t *testing.T) {
	defs := []model.Variable{
		{ID: "app/VERSION", Package: "app", Name: "VERSION", Type: VarTypeString, Default: "v1.0.0", SourcePath: "arg"},
		{ID: "app/TOKEN", Package: "app", Name: "TOKEN", Type: VarTypeSecret, SourcePath: "arg"},
	}
	rc, err := ResolveConfiguration(defs, map[string]string{"app/VERSION": "v2.0.0"}, map[string]string{}, "config", "secrets")
	if err != nil {
		t.Fatal(err)
	}
	got, err := rc.ExpandPackage("app", "${VERSION}")
	if err != nil || got != "v2.0.0" {
		t.Fatalf("ExpandPackage = %q, %v", got, err)
	}
	if got, err := rc.ExpandPackage("app", "literal"); err != nil || got != "literal" {
		t.Fatalf("literal ExpandPackage = %q, %v", got, err)
	}
	for _, template := range []string{"${MISSING}", "${other/VERSION}", "${TOKEN}"} {
		if _, err := rc.ExpandPackage("app", template); err == nil {
			t.Errorf("ExpandPackage(%q) succeeded, want error", template)
		}
	}
}

func TestSelectContainerfileEscape(t *testing.T) {
	dir := t.TempDir()
	info := &model.PackageInfo{
		Name: "app",
		Containerfiles: []model.ContainerfileSelector{{
			File:              "../escape.Containerfile",
			Family:            "debian",
			ArtifactPlatforms: []string{"linux/amd64"},
			BuildPlatforms:    []string{"linux/amd64"},
		}},
	}
	if _, err := SelectContainerfile(dir, info, "debian", "linux/amd64", "linux/amd64"); err == nil {
		t.Fatal("expected error for escaping Containerfile")
	}
}

func TestValidateContainerfileSelectorsCollision(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Containerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info := &model.PackageInfo{
		Name: "app",
		Containerfiles: []model.ContainerfileSelector{
			{
				File:              "Containerfile",
				Family:            "debian",
				ArtifactPlatforms: []string{"linux/amd64", "linux/arm64"},
				BuildPlatforms:    []string{"linux/amd64"},
			},
			{
				File:              "Containerfile",
				Family:            "debian",
				ArtifactPlatforms: []string{"linux/arm64"},
				BuildPlatforms:    []string{"linux/amd64"},
			},
		},
	}
	err := validateContainerfileSelectors(dir, info)
	if err == nil || !strings.Contains(err.Error(), "collides") || !strings.Contains(err.Error(), "linux/arm64") {
		t.Fatalf("expected collision error, got %v", err)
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

func TestLoadArgFileReservedKlepkgPrefix(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ARG.yaml"), []byte(`schema: 1
args:
  KLEPKG_ARTIFACT_ARCH:
    default: amd64
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadArgFile(dir); err == nil || !strings.Contains(err.Error(), "reserved KLEPKG_ prefix") {
		t.Fatalf("expected reserved prefix error, got %v", err)
	}
}

func TestLoadPackageRejectsImplicitRootfsOutput(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Containerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "INFO.yaml"), []byte(`schema: 1
name: app
version: "1"
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPackageInfo(dir, "app"); err == nil || !strings.Contains(err.Error(), "outputs") {
		t.Fatalf("expected missing outputs error, got %v", err)
	}
}

func TestExpandOutputsPlaceholdersAndRejectBadTemplates(t *testing.T) {
	outputs := map[string]model.Output{
		"data": {Path: "/out/${KLEPKG_ARTIFACT_ARCH}/file.txt", Mode: model.OutputModeRaw, Filename: "file-${KLEPKG_ARTIFACT_ARCH}.txt"},
	}
	expanded, err := ExpandOutputs(outputs, map[string]string{
		"KLEPKG_ARTIFACT_ARCH": "arm64",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := expanded["data"]
	if got.Path != "/out/arm64/file.txt" || got.Filename != "file-arm64.txt" {
		t.Fatalf("expanded output = %#v", got)
	}
	bad := map[string]model.Output{
		"data": {Path: "/out/${UNKNOWN}/file", Mode: model.OutputModeRaw},
	}
	if _, err := validateOutputs("INFO.yaml", bad, model.OutputTypeRootfs, "app"); err == nil || !strings.Contains(err.Error(), "UNKNOWN") {
		t.Fatalf("expected unknown placeholder error, got %v", err)
	}
	bad = map[string]model.Output{
		"data": {Path: "/out/file", Mode: model.OutputModeRaw, Filename: "${KLEPKG_ARTIFACT_PLATFORM}"},
	}
	if _, err := validateOutputs("INFO.yaml", bad, model.OutputTypeRootfs, "app"); err != nil {
		t.Fatalf("template should load: %v", err)
	}
	if _, err := ExpandOutputs(bad, map[string]string{"KLEPKG_ARTIFACT_PLATFORM": "linux/arm64"}); err == nil || !strings.Contains(err.Error(), "filename") {
		t.Fatalf("expected expanded filename error, got %v", err)
	}
	bad = map[string]model.Output{
		"data": {Path: "/out/../${KLEPKG_ARTIFACT_ARCH}", Mode: model.OutputModeRaw},
	}
	if _, err := validateOutputs("INFO.yaml", bad, model.OutputTypeRootfs, "app"); err == nil || !strings.Contains(err.Error(), "clean") {
		t.Fatalf("expected template path escape error, got %v", err)
	}
}

func TestExpandOutputsExportFilenameUsesVersionAndPlatform(t *testing.T) {
	outputs := map[string]model.Output{
		"data": {
			Path:           "/out/file.txt",
			Mode:           model.OutputModeRaw,
			Filename:       "file.txt",
			ExportFilename: "app-${KLEPKG_PACKAGE_VERSION}-${KLEPKG_ARTIFACT_ARCH}.txt",
		},
	}
	expanded, err := ExpandOutputs(outputs, map[string]string{
		"KLEPKG_PACKAGE_VERSION": "v1.2.3",
		"KLEPKG_ARTIFACT_ARCH":   "arm64",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := expanded["data"]
	if got.Filename != "file.txt" || got.ExportFilename != "app-v1.2.3-arm64.txt" {
		t.Fatalf("expanded output = %#v", got)
	}
	versionInFilename := map[string]model.Output{
		"data": {Path: "/out/file", Mode: model.OutputModeRaw, Filename: "${KLEPKG_PACKAGE_VERSION}"},
	}
	if _, err := ExpandOutputs(versionInFilename, map[string]string{"KLEPKG_PACKAGE_VERSION": "v1"}); err == nil {
		t.Fatal("filename accepted the export-only version placeholder")
	}
	bad := map[string]model.Output{
		"data": {Path: "/out/file", Mode: model.OutputModeRaw, ExportFilename: "../escape-${KLEPKG_PACKAGE_VERSION}"},
	}
	if _, err := validateOutputs("INFO.yaml", bad, model.OutputTypeRootfs, "app"); err == nil {
		t.Fatal("validateOutputs accepted escaping export_filename template")
	}
	badImage := map[string]model.Output{
		"image": {Mode: model.OutputModeImage, Name: "image", ExportFilename: "image-${KLEPKG_PACKAGE_VERSION}.oci.tar"},
	}
	if _, err := validateOutputs("INFO.yaml", badImage, model.OutputTypeImage, "app"); err != nil {
		t.Fatalf("image export_filename rejected: %v", err)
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

func TestLoadArgFileRejectsUnknownField(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ARG.yaml"), []byte(`schema: 1
args:
  A:
    type: string
    unexpected: true
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadArgFile(dir); err == nil || !strings.Contains(err.Error(), `unknown field "unexpected"`) {
		t.Fatalf("expected unknown field error, got %v", err)
	}
}

func TestLoadValuesFileRejectsSchemaViolations(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "unknown field", body: "schema: 1\nvalues: {}\nextra: true\n", want: `unknown field "extra"`},
		{name: "invalid key", body: "schema: 1\nvalues:\n  'bad name': x\n", want: `unknown field "bad name"`},
		{name: "non-string value", body: "schema: 1\nvalues:\n  PORT: 8080\n", want: "values.PORT"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bundle-config.yaml")
			if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadValuesFile(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestLoadSecretValuesReadsExactBytes(t *testing.T) {
	root := t.TempDir()
	path := SecretFilePath(root, "app", "TOKEN")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("line1\nline2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	values, err := LoadSecretValues(root)
	if err != nil {
		t.Fatal(err)
	}
	if values["app/TOKEN"] != "line1\nline2\n" {
		t.Fatalf("secret = %q", values["app/TOKEN"])
	}
}

func TestLoadSecretValuesRejectsMalformedStore(t *testing.T) {
	t.Run("plain file", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(SecretsDir(root), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(SecretsDir(root), "loose"), []byte("123456"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadSecretValues(root)
		if err == nil || strings.Contains(err.Error(), "123456") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("nested directory", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(SecretsDir(root), "app", "nested"), 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := LoadSecretValues(root)
		if err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("missing store", func(t *testing.T) {
		values, err := LoadSecretValues(t.TempDir())
		if err != nil || len(values) != 0 {
			t.Fatalf("values = %v, err = %v", values, err)
		}
	})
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

func TestSelectContainerfileExplicitSelection(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("FROM scratch\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info := &model.PackageInfo{
		Name: "app",
		Containerfiles: []model.ContainerfileSelector{
			{
				File:              "a",
				Family:            "debian",
				ArtifactPlatforms: []string{"linux/amd64"},
				BuildPlatforms:    []string{"linux/amd64"},
			},
			{
				File:              "b",
				Family:            "debian",
				ArtifactPlatforms: []string{"linux/arm64"},
				BuildPlatforms:    []string{"linux/amd64"},
			},
		},
	}
	got, err := SelectContainerfile(dir, info, "debian", "linux/amd64", "linux/amd64")
	if err != nil || filepath.Base(got) != "a" {
		t.Fatalf("amd64 selection = %q, %v", got, err)
	}
	got, err = SelectContainerfile(dir, info, "debian", "linux/arm64", "linux/amd64")
	if err != nil || filepath.Base(got) != "b" {
		t.Fatalf("arm64 selection = %q, %v", got, err)
	}
	if _, err := SelectContainerfile(dir, info, "debian", "darwin/arm64", "linux/amd64"); err == nil {
		t.Fatal("expected error for unconfigured variant")
	}
}

func TestBundlePathDefaultsAndValidation(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, minimalBundle)
	b, err := LoadDeclarative(root)
	if err != nil {
		t.Fatalf("LoadDeclarative defaults: %v", err)
	}
	if b.Config.Paths.Build != "build" || b.Config.Paths.Out != "out" || b.Config.Paths.Dist != "dist" {
		t.Fatalf("default paths = %+v, want build/out/dist", b.Config.Paths)
	}

	valid := t.TempDir()
	writeBundle(t, valid, strings.Replace(minimalBundle,
		"default_target: linux/amd64\n",
		"default_target: linux/amd64\npaths:\n  build: work/build\n  out: artifacts\n  dist: release\n", 1))
	b, err = LoadDeclarative(valid)
	if err != nil {
		t.Fatalf("LoadDeclarative custom paths: %v", err)
	}
	if b.Config.Paths.Build != "work/build" || b.Config.Paths.Out != "artifacts" || b.Config.Paths.Dist != "release" {
		t.Fatalf("custom paths = %+v", b.Config.Paths)
	}
}

func TestBundlePathValidationRejectsUnsafePaths(t *testing.T) {
	cases := []struct {
		name  string
		paths string
		setup func(t *testing.T, root string)
		want  string
	}{
		{
			name:  "overlapping",
			paths: "  build: work\n  out: work/out\n",
			want:  "must be distinct and non-overlapping",
		},
		{
			name:  "dist overlaps out",
			paths: "  build: work\n  out: artifacts\n  dist: artifacts/dist\n",
			want:  "paths.out",
		},
		{
			name:  "equal",
			paths: "  build: work\n  out: work\n",
			want:  "must be distinct and non-overlapping",
		},
		{
			name:  "reserved state",
			paths: "  build: .klepkg\n  out: artifacts\n",
			want:  "paths.build",
		},
		{
			name:  "reserved wrapper",
			paths: "  build: klepkgw\n  out: artifacts\n",
			want:  "conflicts with reserved bundle path",
		},
		{
			name:  "overlaps reserved source directory",
			paths: "  build: packages/work\n  out: artifacts\n",
			want:  "conflicts with reserved bundle path",
		},
		{
			name:  "overlaps local repository",
			paths: "  build: sources/work\n  out: artifacts\n",
			setup: func(t *testing.T, root string) {
				t.Helper()
				data, err := os.ReadFile(filepath.Join(root, BundleFileName))
				if err != nil {
					t.Fatal(err)
				}
				writeBundle(t, root, strings.Replace(string(data), "path: packages", "path: sources", 1))
			},
			want: "overlaps configured bundle input path",
		},
		{
			name:  "escapes root",
			paths: "  build: ../outside\n  out: artifacts\n",
			want:  "paths.build",
		},
		{
			name:  "symlink escape",
			paths: "  build: build\n  out: escaped\n",
			setup: func(t *testing.T, root string) {
				t.Helper()
				outside := t.TempDir()
				if err := os.Symlink(outside, filepath.Join(root, "escaped")); err != nil {
					t.Fatal(err)
				}
			},
			want: "escapes the bundle root via a symlink",
		},
		{
			name:  "existing file",
			paths: "  build: build\n  out: artifacts\n",
			setup: func(t *testing.T, root string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, "artifacts"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			want: "conflicts with non-directory path component",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeBundle(t, root, strings.Replace(minimalBundle,
				"default_target: linux/amd64\n",
				"default_target: linux/amd64\npaths:\n"+tc.paths, 1))
			if tc.setup != nil {
				tc.setup(t, root)
			}
			_, err := LoadDeclarative(root)
			if err == nil {
				t.Fatal("LoadDeclarative accepted unsafe paths")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestValidateOutputsImageNameDefaultsOnlyForImplicitImage(t *testing.T) {
	implicit, err := validateOutputs("INFO.yaml", nil, model.OutputTypeImage, "app-image")
	if err != nil {
		t.Fatal(err)
	}
	if got := implicit["app-image"]; got.Name != "app-image" || !got.Implicit || got.Mode != model.OutputModeImage {
		t.Fatalf("implicit image output = %#v", got)
	}
	if _, err := validateOutputs("INFO.yaml", map[string]model.Output{
		"image": {Mode: model.OutputModeImage},
	}, model.OutputTypeImage, "app"); err == nil || !strings.Contains(err.Error(), "require a name") {
		t.Fatalf("explicit image without name error = %v", err)
	}
	if _, err := validateOutputs("INFO.yaml", map[string]model.Output{
		"data": {Path: "/out/data", Name: "app"},
	}, model.OutputTypeRootfs, "app"); err == nil || !strings.Contains(err.Error(), "only valid on image outputs") {
		t.Fatalf("rootfs output with name error = %v", err)
	}
}

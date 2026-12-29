package configure

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const defaultBundleSkeleton = `schema: 1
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
`

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeBundle(t *testing.T, root, argsBody string) {
	t.Helper()
	writeFile(t, filepath.Join(root, "bundle.yaml"), defaultBundleSkeleton)
	writeFile(t, filepath.Join(root, "repositories.lock"), "schema: 1\nrepositories: {}\n")
	if argsBody == "" {
		argsBody = "schema: 1\nargs: {}\n"
	}
	if !strings.HasPrefix(argsBody, "schema:") {
		argsBody = "schema: 1\n" + argsBody
	}
	writeFile(t, filepath.Join(root, "packages", "app", "ARG.yaml"), argsBody)
}

func TestRunRejectsBadDefinitions(t *testing.T) {
	bundleCases := []struct {
		name string
		body string
	}{
		{"unknown field", defaultBundleSkeleton + "extra: true\n"},
		{"unsupported schema", strings.Replace(defaultBundleSkeleton, "schema: 1", "schema: 2", 1)},
	}
	for _, tc := range bundleCases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeBundle(t, root, "")
			writeFile(t, filepath.Join(root, "bundle.yaml"), tc.body)
			if err := Run(Options{Root: root, Defaults: true, Output: io.Discard}); err == nil {
				t.Fatal("expected error")
			}
		})
	}

	argCases := []struct {
		name string
		body string
	}{
		{"invalid name", "args:\n  'bad name':\n    type: string\n"},
		{"duplicate name", "args:\n  A:\n    type: string\n  A:\n    type: string\n"},
		{"unsupported type", "args:\n  A:\n    type: number\n"},
		{"empty enum", "args:\n  A:\n    type: enum\n    enum: []\n"},
		{"invalid regex", "args:\n  A:\n    type: string\n    validate: '['\n"},
		{"duplicate choice", "args:\n  A:\n    type: string\n    choices:\n      - name: x\n        value: a\n      - name: x\n        value: b\n"},
	}
	for _, tc := range argCases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeBundle(t, root, "schema: 1\n"+tc.body)
			if err := Run(Options{Root: root, Defaults: true, Output: io.Discard}); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestRunRequiredMissing(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  TOKEN:\n    type: string\n    required: true\n")

	err := Run(Options{Root: root, Defaults: true, Output: io.Discard})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("error should name the variable: %v", err)
	}
	if !strings.Contains(err.Error(), "ARG.yaml") {
		t.Fatalf("error should name the file: %v", err)
	}
}

func TestRunInvalidValues(t *testing.T) {
	cases := []struct {
		name   string
		argDef string
		answer string
	}{
		{
			name:   "choice",
			argDef: "args:\n  MODE:\n    type: string\n    choices:\n      - name: a\n        value: one\n    allow_custom: false\n",
			answer: "app/MODE: c\n",
		},
		{
			name:   "enum",
			argDef: "args:\n  MODE:\n    type: enum\n    enum: [a, b]\n",
			answer: "app/MODE: c\n",
		},
		{
			name:   "regex",
			argDef: "args:\n  PORT:\n    type: string\n    validate: '^[0-9]+$'\n",
			answer: "app/PORT: abc\n",
		},
		{
			name:   "bool",
			argDef: "args:\n  FLAG:\n    type: bool\n",
			answer: "app/FLAG: maybe\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeBundle(t, root, tc.argDef)
			answers := filepath.Join(root, "answers.yaml")
			writeFile(t, answers, tc.answer)

			err := Run(Options{Root: root, Defaults: true, Answers: answers})
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), "ARG.yaml") {
				t.Fatalf("error should name the definition file: %v", err)
			}
		})
	}
}

func TestRunChoiceResolvesToValueAndAllowsCustom(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, `args:
  VERSION:
    type: string
    choices:
      - name: v1
        value: "1.0"
  CUSTOM:
    type: string
    choices:
      - name: v1
        value: "1.0"
`)
	answers := filepath.Join(root, "answers.yaml")
	writeFile(t, answers, "app/VERSION: v1\napp/CUSTOM: raw-value\n")

	if err := Run(Options{Root: root, Defaults: true, Answers: answers}); err != nil {
		t.Fatal(err)
	}
	values, err := LoadValues(root)
	if err != nil {
		t.Fatal(err)
	}
	if values["app/VERSION"] != "1.0" {
		t.Fatalf("choice did not resolve to value: %#v", values)
	}
	if values["app/CUSTOM"] != "raw-value" {
		t.Fatalf("custom value was not accepted: %#v", values)
	}
}

func TestRunRejectsUnknownAnswer(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  A:\n    type: string\n")
	answers := filepath.Join(root, "answers.yaml")
	writeFile(t, answers, "app/B: value\n")

	err := Run(Options{Root: root, Defaults: true, Answers: answers})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "app/B") || !strings.Contains(err.Error(), "answers.yaml") {
		t.Fatalf("error should name the unknown variable and file: %v", err)
	}
}

func TestRunKeepsSecretsSeparate(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  USER:\n    type: string\n  TOKEN:\n    type: secret\n")
	t.Setenv("KLEPKG_APP__USER", "alice")
	t.Setenv("KLEPKG_APP__TOKEN", "s3cr3t")

	if err := Run(Options{Root: root, Defaults: true, Output: io.Discard}); err != nil {
		t.Fatal(err)
	}

	configData, err := os.ReadFile(configPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(configData), "s3cr3t") || strings.Contains(string(configData), "TOKEN") {
		t.Fatalf("non-secret file must not contain secrets: %s", configData)
	}
	if !strings.Contains(string(configData), "alice") {
		t.Fatalf("non-secret file should contain the plain value: %s", configData)
	}
	if filepath.Base(configPath(root)) != "bundle-config.yaml" {
		t.Fatalf("unexpected config path %s", configPath(root))
	}

	info, err := os.Stat(secretPath(root, "app/TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("secret file mode = %o, want 0600", perm)
	}
	dirInfo, err := os.Stat(secretsDir(root))
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("secret dir mode = %o, want 0700", perm)
	}
	secretData, err := os.ReadFile(secretPath(root, "app/TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	if string(secretData) != "s3cr3t" {
		t.Fatalf("secret content = %q", secretData)
	}

	values, err := LoadValues(root)
	if err != nil {
		t.Fatal(err)
	}
	if values["app/USER"] != "alice" || values["app/TOKEN"] != "s3cr3t" {
		t.Fatalf("LoadValues = %v", values)
	}
}

func TestRunSkipsSecretsFileWhenUnused(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  USER:\n    type: string\n")
	t.Setenv("KLEPKG_APP__USER", "alice")

	if err := Run(Options{Root: root, Defaults: true, Output: io.Discard}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(secretsDir(root)); !os.IsNotExist(err) {
		t.Fatalf("secrets directory should not exist, stat error = %v", err)
	}
}

func TestRunRemovesStaleSecretFiles(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  TOKEN:\n    type: secret\n")
	writeFile(t, secretPath(root, "app/TOKEN"), "old-token")
	writeFile(t, secretPath(root, "app/STALE"), "stale")

	if err := Run(Options{Root: root, Input: strings.NewReader("new-token\n"), Output: io.Discard}); err != nil {
		t.Fatal(err)
	}
	values, err := LoadValues(root)
	if err != nil {
		t.Fatal(err)
	}
	if values["app/TOKEN"] != "new-token" {
		t.Fatalf("TOKEN = %q", values["app/TOKEN"])
	}
	if _, ok := values["app/STALE"]; ok {
		t.Fatalf("stale secret was not removed: %#v", values)
	}
	if _, err := os.Stat(secretPath(root, "app/STALE")); !os.IsNotExist(err) {
		t.Fatalf("stale secret file still exists: %v", err)
	}
}

func TestRunPreservesExpressionAndBundleValues(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  A:\n    type: string\n  B:\n    type: string\n    default: shared\n")
	writeFile(t, filepath.Join(root, "bundle-config.yaml"), `schema: 1
values:
  RELEASE: "v2"
  app/A: "${app/B}"
  app/B: "${RELEASE}"
`)
	if err := Run(Options{Root: root, Defaults: true, Output: io.Discard}); err != nil {
		t.Fatal(err)
	}
	configData, err := os.ReadFile(configPath(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"RELEASE", "${app/B}", "${RELEASE}"} {
		if !strings.Contains(string(configData), want) {
			t.Fatalf("configure did not preserve %q: %s", want, configData)
		}
	}
}

func TestInteractivePromptShowsScopedPath(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  VERSION:\n    prompt: app version\n    type: string\n    default: \"1.0\"\n  MODE:\n    type: string\n    default: fast\n")

	var output bytes.Buffer
	if err := Run(Options{Root: root, Input: strings.NewReader("\n\n"), Output: &output}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"app/VERSION — app version [1.0]:", "app/MODE [fast]:"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("output missing %q: %s", want, output.String())
		}
	}
}

func TestInteractiveSecretIsNotEchoed(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  TOKEN:\n    prompt: API token\n    type: secret\n")

	var output bytes.Buffer
	if err := Run(Options{Root: root, Input: strings.NewReader("hunter2\n"), Output: &output}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "hunter2") {
		t.Fatalf("secret value was echoed: %s", output.String())
	}
	if !strings.Contains(output.String(), "app/TOKEN — API token: ") {
		t.Fatalf("prompt missing scoped path and description: %s", output.String())
	}

	output.Reset()
	if err := Run(Options{Root: root, Input: strings.NewReader("\n"), Output: &output}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "hunter2") {
		t.Fatalf("secret value was echoed: %s", output.String())
	}
	if !strings.Contains(output.String(), "app/TOKEN — API token [set]: ") {
		t.Fatalf("prompt missing set marker: %s", output.String())
	}

	values, err := LoadValues(root)
	if err != nil {
		t.Fatal(err)
	}
	if values["app/TOKEN"] != "hunter2" {
		t.Fatalf("TOKEN = %q", values["app/TOKEN"])
	}
}

var _ = fmt.Sprintf

func TestRunPreservesGitCredentialStore(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  USER:\n    type: string\n")
	t.Setenv("KLEPKG_APP__USER", "alice")
	writeFile(t, secretPath(root, "app/TOKEN"), "old-token")
	credentialDir := filepath.Join(secretsDir(root), "_git", "entry")
	writeFile(t, filepath.Join(credentialDir, "secret"), "git-secret")
	writeFile(t, filepath.Join(credentialDir, "method"), "token")
	writeFile(t, filepath.Join(credentialDir, "source"), "https://example.com/repo.git")
	writeFile(t, filepath.Join(credentialDir, "username"), "oauth2")

	if err := Run(Options{Root: root, Defaults: true, Output: io.Discard}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(credentialDir, "secret")); err != nil {
		t.Fatalf("configure removed git credential: %v", err)
	}
	if _, err := os.Stat(secretPath(root, "app/TOKEN")); !os.IsNotExist(err) {
		t.Fatalf("stale package secret was not removed: %v", err)
	}
	values, err := LoadValues(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := values["_git/entry/secret"]; ok {
		t.Fatalf("git credential leaked into package values: %#v", values)
	}
}

func TestRunRemovesSecretsDirectoryWhenOnlyEmpty(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, "args:\n  USER:\n    type: string\n")
	t.Setenv("KLEPKG_APP__USER", "alice")
	if err := Run(Options{Root: root, Defaults: true, Output: io.Discard}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(secretsDir(root)); !os.IsNotExist(err) {
		t.Fatalf("secrets directory should not exist: %v", err)
	}
}

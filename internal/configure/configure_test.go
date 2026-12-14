package configure

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeConfigure(t *testing.T, root, body string) {
	t.Helper()
	writeFile(t, filepath.Join(root, "configure.yaml"), body)
}

func TestRunRejectsBadDefinitions(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"unknown field", "schema: 1\nvariables: []\nextra: true\n"},
		{"unsupported schema", "schema: 2\nvariables: []\n"},
		{"empty name", "schema: 1\nvariables:\n  - name: ''\n    type: string\n"},
		{"duplicate name", "schema: 1\nvariables:\n  - name: A\n    type: string\n  - name: A\n    type: string\n"},
		{"unsupported type", "schema: 1\nvariables:\n  - name: A\n    type: number\n"},
		{"empty enum", "schema: 1\nvariables:\n  - name: A\n    type: enum\n    enum: []\n"},
		{"invalid regex", "schema: 1\nvariables:\n  - name: A\n    type: string\n    validation: '['\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeConfigure(t, root, tc.body)
			if err := Run(Options{Root: root, Defaults: true, Output: io.Discard}); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestRunRequiredMissing(t *testing.T) {
	root := t.TempDir()
	writeConfigure(t, root, "schema: 1\nvariables:\n  - name: TOKEN\n    type: string\n    required: true\n")

	err := Run(Options{Root: root, Defaults: true, Output: io.Discard})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("error should name the variable: %v", err)
	}
	if !strings.Contains(err.Error(), "configure.yaml") {
		t.Fatalf("error should name the file: %v", err)
	}
}

func TestRunInvalidValues(t *testing.T) {
	cases := []struct {
		name      string
		configure string
		answer    string
	}{
		{
			name:      "enum",
			configure: "schema: 1\nvariables:\n  - name: MODE\n    type: enum\n    enum: [a, b]\n",
			answer:    "MODE: c\n",
		},
		{
			name:      "regex",
			configure: "schema: 1\nvariables:\n  - name: PORT\n    type: string\n    validation: '^[0-9]+$'\n",
			answer:    "PORT: abc\n",
		},
		{
			name:      "bool",
			configure: "schema: 1\nvariables:\n  - name: FLAG\n    type: bool\n",
			answer:    "FLAG: maybe\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeConfigure(t, root, tc.configure)
			answers := filepath.Join(root, "answers.yaml")
			writeFile(t, answers, tc.answer)

			err := Run(Options{Root: root, Defaults: true, Answers: answers})
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), "configure.yaml") {
				t.Fatalf("error should name the file: %v", err)
			}
		})
	}
}

func TestRunRejectsUnknownAnswer(t *testing.T) {
	root := t.TempDir()
	writeConfigure(t, root, "schema: 1\nvariables:\n  - name: A\n    type: string\n")
	answers := filepath.Join(root, "answers.yaml")
	writeFile(t, answers, "B: value\n")

	err := Run(Options{Root: root, Defaults: true, Answers: answers})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "B") || !strings.Contains(err.Error(), "answers.yaml") {
		t.Fatalf("error should name the unknown variable and file: %v", err)
	}
}

func TestRunKeepsSecretsSeparate(t *testing.T) {
	root := t.TempDir()
	writeConfigure(t, root, "schema: 1\nvariables:\n  - name: USER\n    type: string\n  - name: TOKEN\n    type: secret\n")
	t.Setenv("KLEPKG_USER", "alice")
	t.Setenv("KLEPKG_TOKEN", "s3cr3t")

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

	info, err := os.Stat(secretsPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("secrets file mode = %o, want 0600", perm)
	}

	values, err := LoadValues(root)
	if err != nil {
		t.Fatal(err)
	}
	if values["USER"] != "alice" || values["TOKEN"] != "s3cr3t" {
		t.Fatalf("LoadValues = %v", values)
	}
}

func TestRunSkipsSecretsFileWhenUnused(t *testing.T) {
	root := t.TempDir()
	writeConfigure(t, root, "schema: 1\nvariables:\n  - name: USER\n    type: string\n")
	t.Setenv("KLEPKG_USER", "alice")

	if err := Run(Options{Root: root, Defaults: true, Output: io.Discard}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(secretsPath(root)); !os.IsNotExist(err) {
		t.Fatalf("secrets file should not exist, stat error = %v", err)
	}
}

func TestInteractiveSecretIsNotEchoed(t *testing.T) {
	root := t.TempDir()
	writeConfigure(t, root, "schema: 1\nvariables:\n  - name: TOKEN\n    type: secret\n")

	var output bytes.Buffer
	if err := Run(Options{Root: root, Input: strings.NewReader("hunter2\n"), Output: &output}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "hunter2") {
		t.Fatalf("secret value was echoed: %s", output.String())
	}

	values, err := LoadValues(root)
	if err != nil {
		t.Fatal(err)
	}
	if values["TOKEN"] != "hunter2" {
		t.Fatalf("TOKEN = %q", values["TOKEN"])
	}
}

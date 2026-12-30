package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toliak/klepkg/internal/diag"
	"github.com/toliak/klepkg/internal/schema"
)

func TestInitDoesNotCreateConfiguration(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "packages"), 0o755); err != nil {
		t.Fatalf("create packages directory: %v", err)
	}
	bundle := "schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  debian-amd64:\n    build_platform: linux/amd64\n    family: debian\n    base_image: docker.io/library/debian:latest\nrepositories:\n  packages:\n    type: local\n    path: packages\n\n"
	if err := os.WriteFile(filepath.Join(root, "bundle.yaml"), []byte(bundle), 0o644); err != nil {
		t.Fatalf("write bundle.yaml: %v", err)
	}

	var stdout, stderr bytes.Buffer
	runner := Runner{
		Stdout: &stdout,
		Stderr: &stderr,
		Stdin:  strings.NewReader(""),
	}
	if code := runner.Run([]string{"init", "--root", root}); code != ExitOK {
		t.Fatalf("init exit = %d, stderr = %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".klepkg", "secrets")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("init created configuration state: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "repositories.lock")); err != nil {
		t.Fatalf("init did not write repositories.lock: %v", err)
	}
}

func TestSchemaPrintsEmbeddedSchema(t *testing.T) {
	var stdout, stderr bytes.Buffer
	runner := Runner{Stdout: &stdout, Stderr: &stderr}
	if code := runner.Run([]string{"schema"}); code != ExitOK {
		t.Fatalf("schema exit = %d, stderr = %s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("schema wrote to stderr: %s", stderr.String())
	}
	if !bytes.Equal(stdout.Bytes(), schema.BundleSchemaJSON()) {
		t.Fatal("schema output does not match the embedded schema")
	}

	stdout.Reset()
	stderr.Reset()
	if code := runner.Run([]string{"schema", "info"}); code != ExitOK {
		t.Fatalf("schema info exit = %d, stderr = %s", code, stderr.String())
	}
	if !bytes.Equal(stdout.Bytes(), schema.InfoSchemaJSON()) {
		t.Fatal("schema info output does not match the embedded schema")
	}

	stdout.Reset()
	stderr.Reset()
	if code := runner.Run([]string{"schema", "arg"}); code != ExitOK {
		t.Fatalf("schema arg exit = %d, stderr = %s", code, stderr.String())
	}
	if !bytes.Equal(stdout.Bytes(), schema.ArgSchemaJSON()) {
		t.Fatal("schema arg output does not match the embedded schema")
	}

	stdout.Reset()
	stderr.Reset()
	if code := runner.Run([]string{"schema", "bundle-config"}); code != ExitOK {
		t.Fatalf("schema bundle-config exit = %d, stderr = %s", code, stderr.String())
	}
	if !bytes.Equal(stdout.Bytes(), schema.BundleConfigSchemaJSON()) {
		t.Fatal("schema bundle-config output does not match the embedded schema")
	}

	stdout.Reset()
	stderr.Reset()
	if code := runner.Run([]string{"schema", "extra"}); code != ExitUsage {
		t.Fatalf("schema extra argument exit = %d, want %d", code, ExitUsage)
	}
	if !strings.Contains(stderr.String(), "bundle, info, arg, or bundle-config") {
		t.Fatalf("schema extra stderr = %q", stderr.String())
	}
}

func TestFlagParserAcceptStaleCacheRepeatable(t *testing.T) {
	fs := newFlagParser("build", &bytes.Buffer{})
	if err := fs.parse([]string{
		"--accept-stale-cache", "base",
		"--accept-stale-cache=seed-image",
	}); err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	opts := fs.buildOptions()
	if len(opts.AcceptStaleCache) != 2 || opts.AcceptStaleCache[0] != "base" || opts.AcceptStaleCache[1] != "seed-image" {
		t.Fatalf("AcceptStaleCache = %#v", opts.AcceptStaleCache)
	}
}

func TestConfigureInterruptedExitCode(t *testing.T) {
	root := t.TempDir()
	bundle := "schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  debian-amd64:\n    build_platform: linux/amd64\n    family: debian\n    base_image: docker.io/library/debian:latest\nrepositories:\n  packages:\n    type: local\n    path: packages\n    packages:\n      - name: app\n"
	if err := os.MkdirAll(filepath.Join(root, "packages", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bundle.yaml"), []byte(bundle), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "repositories.lock"), []byte("schema: 1\nrepositories: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "packages", "app", "ARG.yaml"), []byte("schema: 1\nargs:\n  A:\n    type: string\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	runner := Runner{
		Context: ctx,
		Stdout:  &stdout,
		Stderr:  &stderr,
		Stdin:   strings.NewReader(""),
	}
	if code := runner.Run([]string{"configure", "--root", root}); code != ExitInterrupted {
		t.Fatalf("configure exit = %d, want %d; stderr = %s", code, ExitInterrupted, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("interrupted configure wrote to stderr: %s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(root, "bundle-config.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted configure wrote bundle-config.yaml: %v", err)
	}
}

func TestLogLevelInvalid(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		args    []string
		message string
	}{
		{name: "environment", env: "loud", args: []string{"schema"}, message: "KLEPKG_LOG_LEVEL"},
		{name: "leading", args: []string{"--log-level", "loud", "schema"}, message: "--log-level"},
		{name: "leading equals", args: []string{"--log-level=loud", "schema"}, message: "--log-level"},
		{name: "trailing", args: []string{"schema", "--log-level", "loud"}, message: "invalid log level"},
		{name: "missing value", args: []string{"--log-level"}, message: "requires a value"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("KLEPKG_LOG_LEVEL", test.env)
			var stdout, stderr bytes.Buffer
			runner := Runner{Stdout: &stdout, Stderr: &stderr}
			if code := runner.Run(test.args); code != ExitUsage {
				t.Fatalf("Run(%v) = %d, want %d; stderr = %s", test.args, code, ExitUsage, stderr.String())
			}
			if !strings.Contains(stderr.String(), test.message) {
				t.Fatalf("Run(%v) stderr = %q, want %q", test.args, stderr.String(), test.message)
			}
		})
	}
}

func TestLogLevelPrecedence(t *testing.T) {
	t.Setenv("KLEPKG_LOG_LEVEL", "debug")
	level, rest, err := initialLogLevel([]string{"--log-level", "warn", "check"})
	if err != nil {
		t.Fatal(err)
	}
	if level != diag.LevelWarn || len(rest) != 1 || rest[0] != "check" {
		t.Fatalf("initialLogLevel = %v, %v", level, rest)
	}

	level, rest, err = initialLogLevel([]string{"--log-level=error", "--log-level", "info", "check", "--log-level", "debug"})
	if err != nil {
		t.Fatal(err)
	}
	if level != diag.LevelInfo || len(rest) != 3 || rest[0] != "check" {
		t.Fatalf("initialLogLevel repeated = %v, %v", level, rest)
	}

	fs := newFlagParser("check", &bytes.Buffer{})
	if err := fs.parse([]string{"--log-level", "error"}); err != nil {
		t.Fatal(err)
	}
	if got := (Runner{LogLevel: level}).withLogLevel(fs); got.LogLevel != diag.LevelError {
		t.Fatalf("trailing log level = %v, want %v", got.LogLevel, diag.LevelError)
	}

	fs = newFlagParser("check", &bytes.Buffer{})
	if err := fs.parse(nil); err != nil {
		t.Fatal(err)
	}
	if got := (Runner{LogLevel: level}).withLogLevel(fs); got.LogLevel != level {
		t.Fatalf("fallback log level = %v, want %v", got.LogLevel, level)
	}
}

func TestSecurityWarningsBypassLogLevel(t *testing.T) {
	t.Setenv("KLEPKG_LOG_LEVEL", "")
	var stderr bytes.Buffer
	runner := Runner{Stderr: &stderr, LogLevel: diag.LevelError}
	runner.printWarnings([]string{"image package secret-image uses build secrets"})
	if !strings.Contains(stderr.String(), "warning: image package secret-image uses build secrets") {
		t.Fatalf("security warning suppressed: %q", stderr.String())
	}
}

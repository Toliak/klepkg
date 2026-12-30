package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

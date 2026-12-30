package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompletionZsh(t *testing.T) {
	var stdout, stderr bytes.Buffer
	runner := Runner{Stdout: &stdout, Stderr: &stderr}
	if code := runner.Run([]string{"completion", "zsh"}); code != ExitOK {
		t.Fatalf("completion exit = %d, stderr = %s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("completion wrote to stderr: %s", stderr.String())
	}
	script := stdout.String()
	if !strings.HasPrefix(script, "#compdef klepkg klepkgw\n") {
		t.Fatalf("completion does not register klepkg and klepkgw: %q", script[:min(len(script), 80)])
	}
	for _, spec := range commandSpecs() {
		if !strings.Contains(script, "'"+spec.Name+":") {
			t.Errorf("completion is missing command %q", spec.Name)
		}
		for _, flag := range spec.Flags {
			if !strings.Contains(script, "--"+flag.Name) {
				t.Errorf("completion is missing --%s for %s", flag.Name, spec.Name)
			}
		}
	}
	if !strings.Contains(script, "'*--accept-stale-cache=[") {
		t.Fatal("completion does not mark --accept-stale-cache as repeatable")
	}
	for _, marker := range []string{
		"helper=$bundle_dir/.klepkg/tool/klepkg",
		"__complete --root",
		"--log-level=[",
		"(error warn info debug)",
		"_klepkg_package()",
		"_klepkg_target()",
		"_klepkg_environment()",
	} {
		if !strings.Contains(script, marker) {
			t.Errorf("completion is missing %q", marker)
		}
	}

	zsh := lookZsh(t)
	path := filepath.Join(t.TempDir(), "_klepkg")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(zsh, "-n", path).CombinedOutput(); err != nil {
		t.Fatalf("zsh -n failed: %v\n%s", err, output)
	}
}

func TestCompletionRejectsInvalidShell(t *testing.T) {
	tests := [][]string{
		{"completion"},
		{"completion", "bash"},
		{"completion", "zsh", "extra"},
	}
	for _, args := range tests {
		var stdout, stderr bytes.Buffer
		runner := Runner{Stdout: &stdout, Stderr: &stderr}
		if code := runner.Run(args); code != ExitUsage {
			t.Errorf("Run(%v) = %d, want %d", args, code, ExitUsage)
		}
		if stdout.Len() != 0 {
			t.Errorf("Run(%v) wrote to stdout: %s", args, stdout.String())
		}
		if !strings.Contains(stderr.String(), "klepkg completion:") {
			t.Errorf("Run(%v) stderr = %q", args, stderr.String())
		}
	}
}

func TestCompleteHiddenHelper(t *testing.T) {
	var stdout, stderr bytes.Buffer
	runner := Runner{Stdout: &stdout, Stderr: &stderr}
	if code := runner.Run([]string{"__complete", "--root", t.TempDir(), "package"}); code != ExitOK {
		t.Fatalf("__complete exit = %d", code)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("__complete output = %q, stderr = %q", stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := runner.Run([]string{"__complete", "--root", t.TempDir(), "package", "extra"}); code != ExitOK {
		t.Fatalf("__complete extra exit = %d", code)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("__complete extra output = %q, stderr = %q", stdout.String(), stderr.String())
	}
}

func TestZshRuntimeDynamicValues(t *testing.T) {
	zsh := lookZsh(t)
	script := zshCompletionScript(commandSpecs())
	runtimeText, _, ok := strings.Cut(script, "\nlocal -a _klepkg_commands")
	if !ok {
		t.Fatal("generated completion has no command section")
	}
	dir := t.TempDir()
	runtimePath := filepath.Join(dir, "runtime.zsh")
	harnessPath := filepath.Join(dir, "harness.zsh")
	if err := os.WriteFile(runtimePath, []byte(runtimeText+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	harness := `source "$1"
_wanted() { shift 3; "$@" }
compadd() {
  local ref=$2
  local -a vals
  vals=("${(@P)ref}")
  print -rl -- "${vals[@]}"
}
words=(plan --package '')
typeset -A opt_args
if [[ -n $3 ]]; then
  opt_args=(--root "$3")
fi
_klepkg_invocation=$2
_klepkg_package
`
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("direct", func(t *testing.T) {
		logPath := filepath.Join(dir, "direct.log")
		helper := fakeHelper(t, dir, "direct-klepkg", "alpha", "beta")
		output, err := runZshHarness(t, zsh, harnessPath, runtimePath, helper, "/bundle", logPath)
		if err != nil {
			t.Fatalf("harness: %v", err)
		}
		if output != "alpha\nbeta\n" {
			t.Fatalf("candidates = %q", output)
		}
		assertFile(t, logPath, "__complete\n--root\n/bundle\npackage\n")
	})

	t.Run("wrapper uses cached tool", func(t *testing.T) {
		bundle := filepath.Join(dir, "wrapper-bundle")
		if err := os.MkdirAll(filepath.Join(bundle, ".klepkg", "tool"), 0o755); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(bundle, "wrapper-ran")
		wrapper := fakeWrapper(t, bundle, marker)
		cached := fakeHelper(t, filepath.Join(bundle, ".klepkg", "tool"), "klepkg", "wrapped")
		logPath := filepath.Join(dir, "wrapper.log")
		output, err := runZshHarness(t, zsh, harnessPath, runtimePath, wrapper, "", logPath, "KLEPKG_TEST_MARKER="+marker)
		if err != nil {
			t.Fatalf("harness: %v", err)
		}
		if output != "wrapped\n" {
			t.Fatalf("candidates = %q", output)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("completion invoked the wrapper: %v", err)
		}
		assertFile(t, logPath, "__complete\n--root\n"+bundle+"\npackage\n")

		output, err = runZshHarness(t, zsh, harnessPath, runtimePath, wrapper, "sub", logPath, "KLEPKG_TEST_MARKER="+marker)
		if err != nil {
			t.Fatalf("harness relative root: %v", err)
		}
		if output != "wrapped\n" {
			t.Fatalf("relative root candidates = %q", output)
		}
		assertFile(t, logPath, "__complete\n--root\n"+filepath.Join(bundle, "sub")+"\npackage\n")

		if err := os.Remove(cached); err != nil {
			t.Fatal(err)
		}
		output, err = runZshHarness(t, zsh, harnessPath, runtimePath, wrapper, "", logPath, "KLEPKG_TEST_MARKER="+marker)
		if err != nil {
			t.Fatalf("harness missing cache: %v", err)
		}
		if output != "" {
			t.Fatalf("missing cache candidates = %q", output)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("completion invoked the wrapper without a cached tool: %v", err)
		}
	})
}

func fakeWrapper(t *testing.T, dir, marker string) string {
	t.Helper()
	path := filepath.Join(dir, "klepkgw")
	content := "#!/bin/sh\n: > '" + strings.ReplaceAll(marker, "'", `'\''`) + "'\nexit 99\n"
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func lookZsh(t *testing.T) string {
	t.Helper()
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	return zsh
}

func fakeHelper(t *testing.T, dir, name string, output ...string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	content := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$KLEPKG_TEST_LOG\"\n"
	for _, line := range output {
		content += "printf '%s\\n' '" + strings.ReplaceAll(line, "'", `'\''`) + "'\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func runZshHarness(t *testing.T, zsh, harness, runtime, invocation, root, logPath string, extraEnv ...string) (string, error) {
	t.Helper()
	command := exec.Command(zsh, "-f", harness, runtime, invocation, root)
	command.Env = append(os.Environ(), "KLEPKG_TEST_LOG="+logPath)
	command.Env = append(command.Env, extraEnv...)
	output, err := command.CombinedOutput()
	return string(output), err
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("%s = %q, want %q", path, data, want)
	}
}

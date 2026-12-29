package initpkg

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-billy/v6/osfs"
	"github.com/go-git/go-git/v6/backend"
	"github.com/go-git/go-git/v6/plumbing/transport"

	"github.com/toliak/klepkg/internal/credential"
)

func authGitServer(t *testing.T, root, user, secret string) *httptest.Server {
	t.Helper()
	b := backend.New(transport.NewFilesystemLoader(osfs.New(root), false))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotSecret, ok := r.BasicAuth()
		if !ok || gotUser != user || gotSecret != secret {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		b.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func authBundleYAML(repoURL string) string {
	return "schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  debian-amd64:\n    build_platform: linux/amd64\n    family: debian\n    base_image: docker.io/library/debian:latest\nrepositories:\n  demo:\n    type: git\n    url: \"" + repoURL + "\"\n    ref: HEAD\n\n"
}

func TestRunPromptsForMissingCredentials(t *testing.T) {
	cases := []struct {
		name       string
		method     string
		wantMethod string
	}{
		{"token", "1", credential.MethodToken},
		{"basic", "2", credential.MethodBasic},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			src := filepath.Join(parent, "demo")
			repo := initRepo(t, src)
			commitFile(t, repo, src, "one\n", "one")
			srv := authGitServer(t, parent, "alice", "s3cret-token")

			root := t.TempDir()
			writeTestFile(t, filepath.Join(root, "bundle.yaml"), authBundleYAML(srv.URL+"/demo"))
			var output bytes.Buffer
			input := strings.NewReader(tc.method + "\nalice\ns3cret-token\n")
			if err := Run(root, false, input, &output); err != nil {
				t.Fatalf("init with prompted credentials: %v", err)
			}
			if !strings.Contains(output.String(), "requires authentication") {
				t.Fatalf("prompt output missing auth notice: %s", output.String())
			}
			if strings.Contains(output.String(), "s3cret-token") {
				t.Fatalf("secret was echoed in output: %s", output.String())
			}
			lockData, err := os.ReadFile(filepath.Join(root, "repositories.lock"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(lockData), "s3cret-token") || strings.Contains(string(lockData), "alice") {
				t.Fatalf("credentials leaked into lock: %s", lockData)
			}
			got, err := os.ReadFile(filepath.Join(root, ".klepkg", "repos", "demo", "file.txt"))
			if err != nil || string(got) != "one\n" {
				t.Fatalf("checkout content = %q, %v", got, err)
			}
			stored, ok, err := credential.Load(root, srv.URL+"/demo")
			if err != nil || !ok {
				t.Fatalf("stored credential = %#v, %v, %v", stored, ok, err)
			}
			if stored.Method != tc.wantMethod || stored.Username != "alice" || stored.Secret != "s3cret-token" {
				t.Fatalf("stored credential = %#v", stored)
			}
			info, err := os.Stat(filepath.Join(credential.Dir(root, srv.URL+"/demo"), "secret"))
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Fatalf("credential secret mode = %o, want 0600", perm)
			}

			if err := os.RemoveAll(filepath.Join(root, ".klepkg", "repos")); err != nil {
				t.Fatal(err)
			}
			output.Reset()
			if err := Run(root, false, strings.NewReader(""), &output); err != nil {
				t.Fatalf("re-init with stored credentials: %v", err)
			}
			if strings.Contains(output.String(), "requires authentication") {
				t.Fatalf("stored credential triggered another prompt: %s", output.String())
			}
			got, err = os.ReadFile(filepath.Join(root, ".klepkg", "repos", "demo", "file.txt"))
			if err != nil || string(got) != "one\n" {
				t.Fatalf("re-init checkout content = %q, %v", got, err)
			}
		})
	}
}

func TestRunFailsWithoutCredentialInput(t *testing.T) {
	parent := t.TempDir()
	src := filepath.Join(parent, "demo")
	repo := initRepo(t, src)
	commitFile(t, repo, src, "one\n", "one")
	srv := authGitServer(t, parent, "alice", "s3cret-token")

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bundle.yaml"), authBundleYAML(srv.URL+"/demo"))
	var output bytes.Buffer
	err := Run(root, false, strings.NewReader(""), &output)
	if err == nil || !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("expected authentication error, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "repositories.lock")); !os.IsNotExist(statErr) {
		t.Fatalf("failed auth wrote a lock: %v", statErr)
	}
}

func TestRunDoesNotStoreRejectedCredentials(t *testing.T) {
	parent := t.TempDir()
	src := filepath.Join(parent, "demo")
	repo := initRepo(t, src)
	commitFile(t, repo, src, "one\n", "one")
	srv := authGitServer(t, parent, "alice", "s3cret-token")

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bundle.yaml"), authBundleYAML(srv.URL+"/demo"))
	var output bytes.Buffer
	err := Run(root, false, strings.NewReader("1\nalice\nwrong-secret\n"), &output)
	if err == nil {
		t.Fatal("expected rejected credentials to fail")
	}
	if strings.Contains(err.Error(), "wrong-secret") {
		t.Fatalf("entered secret leaked in error: %v", err)
	}
	if _, ok, loadErr := credential.Load(root, srv.URL+"/demo"); loadErr != nil || ok {
		t.Fatalf("rejected credentials were stored: ok=%v err=%v", ok, loadErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, "repositories.lock")); !os.IsNotExist(statErr) {
		t.Fatalf("failed auth wrote a lock: %v", statErr)
	}
}

func TestRunReplacesRejectedStoredCredential(t *testing.T) {
	parent := t.TempDir()
	src := filepath.Join(parent, "demo")
	repo := initRepo(t, src)
	commitFile(t, repo, src, "one\n", "one")
	srv := authGitServer(t, parent, "alice", "new-secret")

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bundle.yaml"), authBundleYAML(srv.URL+"/demo"))
	if err := credential.Save(root, srv.URL+"/demo", credential.Credential{
		Method: credential.MethodToken, Username: "alice", Secret: "old-secret",
	}); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := Run(root, false, strings.NewReader("1\nalice\nnew-secret\n"), &output); err != nil {
		t.Fatalf("init with replacement credentials: %v", err)
	}
	if !strings.Contains(output.String(), "stored credentials were rejected") {
		t.Fatalf("prompt did not explain rejected stored credentials: %s", output.String())
	}
	stored, ok, err := credential.Load(root, srv.URL+"/demo")
	if err != nil || !ok || stored.Secret != "new-secret" {
		t.Fatalf("stored replacement credential = %#v, ok=%v, err=%v", stored, ok, err)
	}
}

func TestRunRejectsCredentialURL(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bundle.yaml"),
		authBundleYAML("https://alice:s3cr3t@example.com/demo.git"))
	err := Run(root, false, strings.NewReader(""), &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected credential URL rejection")
	}
	if strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "alice") {
		t.Fatalf("credential URL leaked in error: %v", err)
	}
}

func TestRunDiscoversAuthForComposedBundle(t *testing.T) {
	parent := t.TempDir()
	pkgDir := filepath.Join(parent, "pkg")
	pkgRepo := initRepo(t, pkgDir)
	commitFile(t, pkgRepo, pkgDir, "pkg one\n", "pkg")
	childDir := filepath.Join(parent, "child")
	childRepo := initRepo(t, childDir)
	childBundle := "schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  alpine:\n    build_platform: linux/amd64\n    family: alpine\n    base_image: img\nrepositories:\n  pkgs:\n    type: git\n    url: \"" + "PLACEHOLDER" + "\"\n    ref: HEAD\n    packages:\n      - name: app\n"
	commitPath(t, childRepo, childDir, "bundle.yaml", childBundle, "child")
	srv := authGitServer(t, parent, "alice", "s3cret-token")
	// Rewrite the child bundle with the server URL, then update the child commit.
	childBundle = strings.Replace(childBundle, "PLACEHOLDER", srv.URL+"/pkg", 1)
	commitPath(t, childRepo, childDir, "bundle.yaml", childBundle, "child with url")

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bundle.yaml"),
		"schema: 1\ndefault_target: linux/amd64\nbuild_environments:\n  alpine:\n    build_platform: linux/amd64\n    family: alpine\n    base_image: img\nrepositories: {}\nbundles:\n  child:\n    type: git\n    url: \""+srv.URL+"/child\"\n    ref: HEAD\n    packages:\n      - name: app\n")
	input := strings.NewReader("1\nalice\ns3cret-token\n1\nalice\ns3cret-token\n")
	if err := Run(root, false, input, &bytes.Buffer{}); err != nil {
		t.Fatalf("composed init with auth: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(root, ".klepkg", "repos", ".klepkg", "bundles", "child", "repos", "pkgs", "file.txt")); err != nil || string(got) != "pkg one\n" {
		t.Fatalf("nested checkout = %q, %v", got, err)
	}
	if _, ok, err := credential.Load(root, srv.URL+"/pkg"); err != nil || !ok {
		t.Fatalf("nested repo credential missing: ok=%v err=%v", ok, err)
	}
}

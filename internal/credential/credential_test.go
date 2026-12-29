package credential

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	root := t.TempDir()
	source := "https://example.com/team/packages.git"
	want := Credential{Method: MethodToken, Username: "oauth2", Secret: "s3cret"}
	if err := Save(root, source, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(root, source)
	if err != nil || !ok {
		t.Fatalf("Load: ok=%v err=%v", ok, err)
	}
	if got != want {
		t.Fatalf("credential = %#v, want %#v", got, want)
	}
	secretPath := filepath.Join(Dir(root, source), "secret")
	info, err := os.Stat(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("secret mode = %o, want 0600", perm)
	}
	dirInfo, err := os.Stat(filepath.Dir(secretPath))
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("credential dir mode = %o, want 0700", perm)
	}
}

func TestLoadMissing(t *testing.T) {
	got, ok, err := Load(t.TempDir(), "https://example.com/repo.git")
	if err != nil || ok || got != (Credential{}) {
		t.Fatalf("Load missing = %#v, ok=%v, err=%v", got, ok, err)
	}
}

func TestLoadRejectsIncompleteOrUnknownEntries(t *testing.T) {
	root := t.TempDir()
	source := "https://example.com/repo.git"
	if err := Save(root, source, Credential{Method: MethodBasic, Username: "u", Secret: "p"}); err != nil {
		t.Fatal(err)
	}
	dir := Dir(root, source)
	if err := os.WriteFile(filepath.Join(dir, "extra"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(root, source); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Fatalf("expected unexpected entry error, got %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "extra")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "secret")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(root, source); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("expected incomplete entry error, got %v", err)
	}
}

func TestSaveValidatesCredential(t *testing.T) {
	root := t.TempDir()
	for _, c := range []Credential{
		{Method: "ssh", Username: "u", Secret: "s"},
		{Method: MethodToken, Username: "", Secret: "s"},
		{Method: MethodBasic, Username: "u", Secret: ""},
	} {
		if err := Save(root, "https://example.com/repo.git", c); err == nil {
			t.Errorf("Save accepted invalid credential %#v", c)
		}
	}
}

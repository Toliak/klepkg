package layout

import (
	"path"
	"path/filepath"
)

const (
	StateDir          = ".klepkg"
	ToolDirName       = "tool"
	SecretsDirName    = "secrets"
	GitSecretsDirName = "_git"
	ReposDirName      = "repos"
	GeneratedDirName  = "generated"

	DefaultBuildDir = "build"
	DefaultOutDir   = "out"
	DefaultDistDir  = "dist"
)

// ToolDir returns the ignored directory that holds the downloaded tool.
func ToolDir(root string) string {
	return filepath.Join(root, StateDir, ToolDirName)
}

// SecretsDir returns the ignored root of the top-level secret store.
func SecretsDir(root string) string {
	return filepath.Join(root, StateDir, SecretsDirName)
}

// SecretRelativePath returns the bundle-root-relative path for one secret.
func SecretRelativePath(localPackage, arg string) string {
	return path.Join(StateDir, SecretsDirName, localPackage, arg)
}

// GitSecretsDir returns the ignored namespace for git repository credentials.
func GitSecretsDir(root string) string {
	return filepath.Join(SecretsDir(root), GitSecretsDirName)
}

// ReposDir returns the ignored root of materialized external repositories.
func ReposDir(root string) string {
	return filepath.Join(root, StateDir, ReposDirName)
}

// GeneratedDir returns the legacy generated build directory removed by clean.
func GeneratedDir(root string) string {
	return filepath.Join(root, StateDir, GeneratedDirName)
}

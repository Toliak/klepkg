package model

const (
	SchemaVersion = 1

	OutputModeArchive = "archive"
	OutputModeRaw     = "raw"
)

type Bundle struct {
	Schema        int      `yaml:"schema"`
	ToolVersion   string   `yaml:"tool_version"`
	DefaultTarget string   `yaml:"default_target"`
	Packages      []string `yaml:"packages"`
	Targets       []string `yaml:"targets"`
}

type TargetsFile struct {
	Schema  int               `yaml:"schema"`
	Targets map[string]Target `yaml:"targets"`
}

type Target struct {
	Platform  string `yaml:"platform"`
	BaseImage string `yaml:"base_image"`
}

type RepositoriesFile struct {
	Schema       int                   `yaml:"schema"`
	Repositories map[string]Repository `yaml:"repositories"`
}

type Repository struct {
	Type string `yaml:"type"`
	Path string `yaml:"path"`
	URL  string `yaml:"url"`
	Ref  string `yaml:"ref"`
}

type LockFile struct {
	Schema       int                         `yaml:"schema"`
	Repositories map[string]LockedRepository `yaml:"repositories"`
}

type LockedRepository struct {
	Source string `yaml:"source"`
	Ref    string `yaml:"ref"`
	Commit string `yaml:"commit"`
}

type ConfigureFile struct {
	Schema    int        `yaml:"schema"`
	Variables []Variable `yaml:"variables"`
}

type Variable struct {
	Name       string   `yaml:"name"`
	Prompt     string   `yaml:"prompt"`
	Type       string   `yaml:"type"`
	Default    string   `yaml:"default"`
	Required   bool     `yaml:"required"`
	Validation string   `yaml:"validation"`
	Enum       []string `yaml:"enum"`
	Scope      string   `yaml:"scope"`
}

type ConfigFile struct {
	Schema int               `yaml:"schema"`
	Values map[string]string `yaml:"values"`
}

type PackageInfo struct {
	Schema            int               `yaml:"schema"`
	Name              string            `yaml:"name"`
	Version           string            `yaml:"version"`
	Revision          string            `yaml:"revision"`
	Outputs           map[string]Output `yaml:"outputs"`
	BuildDependencies []BuildDependency `yaml:"build_dependencies"`
	Containerfile     string            `yaml:"containerfile"`
	Containerfiles    map[string]string `yaml:"containerfiles"`
}

type Output struct {
	Path     string `yaml:"path"`
	Mode     string `yaml:"mode"`
	Filename string `yaml:"filename"`
}

type BuildDependency struct {
	Repository string   `yaml:"repository"`
	Package    string   `yaml:"package"`
	Outputs    []string `yaml:"outputs"`
	Version    string   `yaml:"version"`
}

type ArgFile struct {
	Schema int                `yaml:"schema"`
	Args   map[string]ArgSpec `yaml:"args"`
}

type ArgSpec struct {
	Default  string `yaml:"default"`
	Required bool   `yaml:"required"`
	Validate string `yaml:"validate"`
}

type Plan struct {
	DefaultTarget string
	Nodes         map[string]*Node
	Order         []string
}

type Node struct {
	ID              string
	Repository      string
	Package         string
	PackageVersion  string
	PackageRevision string
	PackageDir      string
	Target          string
	Platform        string
	BaseImage       string
	Containerfile   string
	Args            map[string]string
	Outputs         map[string]Output
	Dependencies    []ArtifactRef
}

type ArtifactRef struct {
	NodeID     string
	Repository string
	Package    string
	Artifact   string
	Mode       string
	Filename   string
}

func NodeID(repository, pkg, target string) string {
	return repository + ":" + pkg + "@" + target
}

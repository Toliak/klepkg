package model

import "github.com/toliak/klepkg/internal/optional"

const (
	SchemaVersion = 1

	OutputModeArchive = "archive"
	OutputModeRaw     = "raw"
	OutputModeImage   = "image"

	OutputTypeRootfs = "rootfs"
	OutputTypeImage  = "image"
)

// Bundle is the single declarative bundle configuration.
type Bundle struct {
	Schema        int                   `yaml:"schema"`
	DefaultTarget string                `yaml:"default_target"`
	Targets       map[string]Target     `yaml:"targets"`
	Repositories  map[string]Repository `yaml:"repositories"`
}

type Target struct {
	Platform  string                     `yaml:"platform"`
	Family    string                     `yaml:"family"`
	BaseImage string                     `yaml:"base_image"`
	Base      optional.Optional[BaseRef] `yaml:"base"`
}

type BaseRef struct {
	Package string `yaml:"package"`
	Output  string `yaml:"output"`
	Target  string `yaml:"target"`
}

type Repository struct {
	Type               string            `yaml:"type"`
	Path               string            `yaml:"path"`
	URL                string            `yaml:"url"`
	Ref                string            `yaml:"ref"`
	Packages           []BundlePackage   `yaml:"packages"`
	RenameDependencies map[string]string `yaml:"rename_dependencies"`
}

type BundlePackage struct {
	Name               string            `yaml:"name"`
	LocalName          string            `yaml:"local_name"`
	RenameDependencies map[string]string `yaml:"rename_dependencies"`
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

type Choice struct {
	Name  string `yaml:"name" json:"name"`
	Value string `yaml:"value" json:"value"`
}

type Variable struct {
	ID          string
	Package     string
	Name        string
	Prompt      string
	Type        string
	Default     string
	Required    bool
	Validate    string
	Enum        []string
	Choices     []Choice
	AllowCustom bool
	SourcePath  string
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
	OutputType        string            `yaml:"output_type"`
	Outputs           map[string]Output `yaml:"outputs"`
	BuildDependencies []BuildDependency `yaml:"build_dependencies"`
	Containerfile     string            `yaml:"containerfile"`
	Containerfiles    map[string]string `yaml:"containerfiles"`
	Families          []string          `yaml:"families"`
	Platforms         []string          `yaml:"platforms"`
}

type Output struct {
	Path     string `yaml:"path"`
	Mode     string `yaml:"mode"`
	Filename string `yaml:"filename"`
}

type BuildDependency struct {
	Package string   `yaml:"package"`
	Outputs []string `yaml:"outputs"`
	Version string   `yaml:"version"`
}

type ArgFile struct {
	Schema int                `yaml:"schema"`
	Args   map[string]ArgSpec `yaml:"args"`
}

type ArgSpec struct {
	Prompt      string                  `yaml:"prompt"`
	Type        string                  `yaml:"type"`
	Default     string                  `yaml:"default"`
	Required    bool                    `yaml:"required"`
	Validate    string                  `yaml:"validate"`
	Enum        []string                `yaml:"enum"`
	Choices     []Choice                `yaml:"choices"`
	AllowCustom optional.Optional[bool] `yaml:"allow_custom"`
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
	LocalName       string
	PackageVersion  string
	PackageRevision string
	PackageDir      string
	Target          string
	Platform        string
	BaseImage       string
	BaseImageSource optional.Optional[BaseImageSource]
	OutputType      string
	Containerfile   string
	Args            map[string]string
	Outputs         map[string]Output
	Dependencies    []ArtifactRef
}

type BaseImageSource struct {
	NodeID     string
	Repository string
	Package    string
	LocalName  string
	Artifact   string
}

type ArtifactRef struct {
	NodeID         string
	DependencyName string
	Repository     string
	Package        string
	LocalName      string
	Artifact       string
	Mode           string
	Filename       string
}

func NodeID(repository, pkg, target string) string {
	return repository + ":" + pkg + "@" + target
}

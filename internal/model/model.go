package model

import "github.com/toliak/klepkg/internal/optional"

const (
	SchemaVersion = 1

	OutputModeRaw   = "raw"
	OutputModeImage = "image"

	OutputTypeRootfs = "rootfs"
	OutputTypeImage  = "image"
)

// Bundle is the single declarative bundle configuration.
type Bundle struct {
	Schema            int                         `yaml:"schema"`
	DefaultTarget     string                      `yaml:"default_target"`
	Paths             BundlePaths                 `yaml:"paths"`
	BuildEnvironments map[string]BuildEnvironment `yaml:"build_environments"`
	OCIExport         OCIExport                   `yaml:"oci_export"`
	Repositories      map[string]Repository       `yaml:"repositories"`
	Bundles           map[string]BundleRef        `yaml:"bundles"`
}

type BundlePaths struct {
	Build string `yaml:"build"`
	Out   string `yaml:"out"`
	Dist  string `yaml:"dist"`
}

type OCIExport struct {
	Enabled bool   `yaml:"enabled"`
	Prefix  string `yaml:"prefix"`
}

type BundleRef struct {
	Type         string                    `yaml:"type"`
	Path         string                    `yaml:"path"`
	URL          string                    `yaml:"url"`
	Ref          string                    `yaml:"ref"`
	Packages     []BundlePackageImport     `yaml:"packages"`
	Environments []BundleEnvironmentImport `yaml:"environments"`
}

type BundlePackageImport struct {
	Name      string                  `yaml:"name"`
	LocalName string                  `yaml:"local_name"`
	Exported  optional.Optional[bool] `yaml:"exported"`
}

type BundleEnvironmentImport struct {
	Name      string `yaml:"name"`
	LocalName string `yaml:"local_name"`
}

type BuildEnvironment struct {
	BuildPlatform string                     `yaml:"build_platform"`
	Family        string                     `yaml:"family"`
	BaseImage     string                     `yaml:"base_image"`
	Base          optional.Optional[BaseRef] `yaml:"base"`
}

type BaseRef struct {
	Package           string `yaml:"package"`
	SourceEnvironment string `yaml:"source_environment"`
}

type Repository struct {
	Type               string            `yaml:"type"`
	Path               string            `yaml:"path"`
	URL                string            `yaml:"url"`
	Ref                string            `yaml:"ref"`
	Environments       []string          `yaml:"environments"`
	Packages           []BundlePackage   `yaml:"packages"`
	RenameDependencies map[string]string `yaml:"rename_dependencies"`
}

type BundlePackage struct {
	Name               string                  `yaml:"name"`
	Path               string                  `yaml:"path"`
	LocalName          string                  `yaml:"local_name"`
	Environments       []string                `yaml:"environments"`
	RenameDependencies map[string]string       `yaml:"rename_dependencies"`
	Exported           optional.Optional[bool] `yaml:"exported"`
}

type LockFile struct {
	Schema       int                         `yaml:"schema"`
	Repositories map[string]LockedRepository `yaml:"repositories"`
	Bundles      map[string]LockedBundle     `yaml:"bundles,omitempty"`
}

type LockedBundle struct {
	Source       string                      `yaml:"source,omitempty"`
	Ref          string                      `yaml:"ref,omitempty"`
	Commit       string                      `yaml:"commit,omitempty"`
	Repositories map[string]LockedRepository `yaml:"repositories,omitempty"`
	Bundles      map[string]LockedBundle     `yaml:"bundles,omitempty"`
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
	Schema            int                     `yaml:"schema"`
	Name              string                  `yaml:"name"`
	Version           string                  `yaml:"version"`
	Revision          string                  `yaml:"revision"`
	OutputType        string                  `yaml:"output_type"`
	Outputs           map[string]Output       `yaml:"outputs"`
	BuildDependencies []BuildDependency       `yaml:"build_dependencies"`
	Containerfiles    []ContainerfileSelector `yaml:"containerfiles"`
}

type ContainerfileSelector struct {
	File              string   `yaml:"file"`
	Family            string   `yaml:"family"`
	ArtifactPlatforms []string `yaml:"artifact_platforms"`
	BuildPlatforms    []string `yaml:"build_platforms"`
}

type Output struct {
	Path           string `yaml:"path"`
	Mode           string `yaml:"mode"`
	Name           string `yaml:"name"`
	Filename       string `yaml:"filename"`
	ExportFilename string `yaml:"export_filename"`
	Implicit       bool   `yaml:"-"`
}

type BuildDependency struct {
	Package               string   `yaml:"package"`
	Outputs               []string `yaml:"outputs"`
	Version               string   `yaml:"version"`
	AllowCrossEnvironment bool     `yaml:"allow_cross_environment"`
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
	Root             string
	DefaultTarget    string
	BuildDir         string
	OutDir           string
	DistDir          string
	OCIExportEnabled bool
	OCIPrefix        string
	Nodes            map[string]*Node
	Order            []string
	PrereqFiles      []string
	Warnings         []string
}

type Node struct {
	ID               string
	Repository       string
	Package          string
	LocalName        string
	PackageVersion   string
	PackageRevision  string
	PackageDir       string
	Target           string
	BuildEnvironment string
	BuildPlatform    string
	Family           string
	BaseImage        string
	BaseImageSource  optional.Optional[BaseImageSource]
	Exported         bool
	OutputType       string
	Containerfile    string
	Args             map[string]string
	Secrets          map[string]SecretRef
	Outputs          map[string]Output
	OCIReference     string
	Dependencies     []ArtifactRef
}

type SecretRef struct {
	Path     string
	Required bool
	Present  bool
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

func NodeID(repository, pkg, target, buildEnvironment string) string {
	return repository + ":" + pkg + "@" + target + "@" + buildEnvironment
}

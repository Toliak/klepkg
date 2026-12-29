package graph

// Graph is the renderer-neutral view of a selected build plan.
type Graph struct {
	Targets []Target
	Nodes   []Node
	Edges   []Edge
}

type Target struct {
	Platform  string
	Artifacts []TargetArtifact
}

type TargetArtifact struct {
	NodeID     string
	Package    string
	Artifact   string
	ExportName string
	Mode       string
}

type Node struct {
	ID               string
	Repository       string
	Package          string
	LocalName        string
	Target           string
	BuildEnvironment string
	BuildPlatform    string
	OutputType       string
	Artifacts        []Artifact
	Root             bool
	OCIReference     string
}

type Artifact struct {
	Name string
	Mode string
}

type EdgeKind string

const (
	EdgeArtifact  EdgeKind = "artifact"
	EdgeBaseImage EdgeKind = "base-image"
)

type Edge struct {
	From             string
	To               string
	Kind             EdgeKind
	Artifact         string
	Alias            string
	CrossEnvironment bool
}

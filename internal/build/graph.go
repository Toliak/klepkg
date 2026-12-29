package build

import (
	"fmt"
	"sort"

	"github.com/toliak/klepkg/internal/graph"
)

func planGraph(sel *selection) (*graph.Graph, error) {
	selected := make(map[string]*nodeData, len(sel.Nodes))
	for _, nd := range sel.Nodes {
		selected[nd.Node.ID] = nd
	}
	roots := make(map[string]bool, len(sel.Roots))
	for _, root := range sel.Roots {
		roots[root.Node.ID] = true
	}

	nodes := make([]*nodeData, 0, len(sel.Nodes))
	nodes = append(nodes, sel.Nodes...)
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Node.ID < nodes[j].Node.ID })

	targetSet := map[string]bool{}
	for _, nd := range nodes {
		targetSet[nd.Node.Target] = true
	}
	platforms := make([]string, 0, len(targetSet))
	for platform := range targetSet {
		platforms = append(platforms, platform)
	}
	sort.Strings(platforms)

	targetArtifacts := map[string][]graph.TargetArtifact{}
	for _, root := range sel.Roots {
		target := root.Node.Target
		for _, artifact := range root.Artifacts {
			targetArtifacts[target] = append(targetArtifacts[target], graph.TargetArtifact{
				NodeID:     root.Node.ID,
				Package:    root.Node.LocalName,
				Artifact:   artifact.Name,
				ExportName: artifact.ExportName,
				Mode:       artifact.Mode,
			})
		}
	}

	view := &graph.Graph{
		Targets: make([]graph.Target, 0, len(platforms)),
		Nodes:   make([]graph.Node, 0, len(nodes)),
	}
	for _, platform := range platforms {
		artifacts := targetArtifacts[platform]
		sort.Slice(artifacts, func(i, j int) bool {
			if artifacts[i].Package != artifacts[j].Package {
				return artifacts[i].Package < artifacts[j].Package
			}
			if artifacts[i].Artifact != artifacts[j].Artifact {
				return artifacts[i].Artifact < artifacts[j].Artifact
			}
			return artifacts[i].NodeID < artifacts[j].NodeID
		})
		view.Targets = append(view.Targets, graph.Target{
			Platform:  platform,
			Artifacts: artifacts,
		})
	}

	for _, nd := range nodes {
		artifacts := make([]graph.Artifact, 0, len(nd.Artifacts))
		for _, artifact := range nd.Artifacts {
			artifacts = append(artifacts, graph.Artifact{
				Name: artifact.Name,
				Mode: artifact.Mode,
			})
		}
		view.Nodes = append(view.Nodes, graph.Node{
			ID:               nd.Node.ID,
			Repository:       nd.Node.Repository,
			Package:          nd.Node.Package,
			LocalName:        nd.Node.LocalName,
			Target:           nd.Node.Target,
			BuildEnvironment: nd.Node.BuildEnvironment,
			BuildPlatform:    nd.Node.BuildPlatform,
			OutputType:       nd.Node.OutputType,
			Artifacts:        artifacts,
			Root:             roots[nd.Node.ID],
			OCIReference:     nd.Node.OCIReference,
		})
	}

	edges := map[graph.Edge]bool{}
	for _, nd := range nodes {
		for _, dep := range nd.Deps {
			provider := selected[dep.Ref.NodeID]
			if provider == nil {
				return nil, fmt.Errorf("build: selected graph edge references unknown node %q", dep.Ref.NodeID)
			}
			alias := ""
			if dep.Dependency != provider.Node.LocalName {
				alias = dep.Dependency
			}
			edges[graph.Edge{
				From:             provider.Node.ID,
				To:               nd.Node.ID,
				Kind:             graph.EdgeArtifact,
				Artifact:         dep.Ref.Artifact,
				Alias:            alias,
				CrossEnvironment: provider.Node.BuildEnvironment != nd.Node.BuildEnvironment,
			}] = true
		}
		if nd.Node.BaseImageSource.IsPresent() {
			source := nd.Node.BaseImageSource.Value()
			provider := selected[source.NodeID]
			if provider == nil {
				return nil, fmt.Errorf("build: selected graph base-image edge references unknown node %q", source.NodeID)
			}
			edges[graph.Edge{
				From:             source.NodeID,
				To:               nd.Node.ID,
				Kind:             graph.EdgeBaseImage,
				Artifact:         source.Artifact,
				CrossEnvironment: provider.Node.BuildEnvironment != nd.Node.BuildEnvironment,
			}] = true
		}
	}
	view.Edges = make([]graph.Edge, 0, len(edges))
	for edge := range edges {
		view.Edges = append(view.Edges, edge)
	}
	sort.Slice(view.Edges, func(i, j int) bool {
		a, b := view.Edges[i], view.Edges[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Artifact != b.Artifact {
			return a.Artifact < b.Artifact
		}
		if a.Alias != b.Alias {
			return a.Alias < b.Alias
		}
		return !a.CrossEnvironment && b.CrossEnvironment
	})
	return view, nil
}

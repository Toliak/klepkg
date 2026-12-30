package build

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/toliak/klepkg/internal/graph"
	"github.com/toliak/klepkg/internal/model"
)

func (e Executor) Plan(plan *model.Plan, opts Options) error {
	prepared, err := preparePlan(plan)
	if err != nil {
		return err
	}
	sel, err := selectBuild(prepared, opts)
	if err != nil {
		return err
	}
	if opts.Graph != "" {
		view, err := planGraph(sel)
		if err != nil {
			return err
		}
		if err := graph.WriteSVG(opts.Graph, view); err != nil {
			return err
		}
	}
	out := e.out()
	fmt.Fprintf(out, "build plan: %d node(s)\n", len(sel.Nodes))
	for _, nd := range sel.Nodes {
		writeNodePlan(out, nd, sel.AcceptStale[nd.Node.ID])
	}
	for _, root := range sel.Roots {
		if !root.Node.Exported || root.Node.OCIReference == "" || len(root.Artifacts) != 1 {
			continue
		}
		fmt.Fprintf(out, "dist oci export:\n  podman load -i %s\n  podman tag %s %s\n",
			quotePlanArg(root.Pub+"/"+root.Artifacts[0].PublishedRel),
			quotePlanArg(root.ImageTag),
			quotePlanArg(root.Node.OCIReference),
		)
	}
	return nil
}

func writeNodePlan(w io.Writer, nd *nodeData, acceptStale bool) {
	node := nd.Node
	fmt.Fprintf(w, "node %s\n", node.ID)
	fmt.Fprintf(w, "  package: %s (source %s:%s)\n", node.LocalName, node.Repository, node.Package)
	fmt.Fprintf(w, "  target: %s\n", node.Target)
	fmt.Fprintf(w, "  build environment: %s (build platform %s)\n", node.BuildEnvironment, node.BuildPlatform)
	fmt.Fprintf(w, "  output type: %s\n", node.OutputType)
	if !node.Exported {
		fmt.Fprintln(w, "  exported: false")
	}
	if acceptStale {
		fmt.Fprintln(w, "  accept stale cache: true")
	}
	fmt.Fprintf(w, "  containerfile: %s\n", nd.Containerfile)
	fmt.Fprintf(w, "  work: %s\n", nd.Work)
	fmt.Fprintf(w, "  output: %s\n", nd.Pub)
	if len(nd.Artifacts) > 0 {
		fmt.Fprintln(w, "  artifacts:")
		for _, artifact := range nd.Artifacts {
			if node.Exported {
				fmt.Fprintf(w, "    %s: %s -> %s (export %s)\n", artifact.Name, artifact.Mode, artifact.PublishedRel, artifact.ExportName)
			} else {
				fmt.Fprintf(w, "    %s: %s -> %s (not exported)\n", artifact.Name, artifact.Mode, artifact.PublishedRel)
			}
		}
	}
	if len(nd.Deps) > 0 {
		fmt.Fprintln(w, "  dependencies:")
		for _, dep := range nd.Deps {
			fmt.Fprintf(w, "    %s: %s from node %s artifact %s\n", dep.Dependency, dep.PublishedRel, dep.Ref.NodeID, dep.Ref.Artifact)
		}
	}
	if len(nd.Secrets) > 0 {
		fmt.Fprintln(w, "  secrets:")
		for _, secret := range nd.Secrets {
			kind := "optional"
			if secret.Required {
				kind = "required"
			}
			fmt.Fprintf(w, "    %s (%s, file %s)\n", secret.Name, kind, secret.Path)
		}
	}
	fmt.Fprintf(w, "  build command: %s\n", strings.Join(plannedBuildArgs(nd), " "))
	if nd.Node.OCIReference != "" && len(nd.Artifacts) == 1 {
		fmt.Fprintf(w, "  oci reference: %s\n", nd.Node.OCIReference)
	}
}

func plannedBuildArgs(nd *nodeData) []string {
	baseImage := nd.Node.BaseImage
	if nd.BaseImageArchive != "" {
		baseImage = nd.BaseImageTag
	}
	args := []string{"podman", "build", "--platform", quotePlanArg(nd.Node.BuildPlatform), "--build-arg", quotePlanArg("BASE_IMAGE=" + baseImage)}
	names := make([]string, 0, len(nd.Node.Args))
	for name := range nd.Node.Args {
		if name != "BASE_IMAGE" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		args = append(args, "--build-arg", quotePlanArg(name+"="+nd.Node.Args[name]))
	}
	for _, context := range nd.Contexts {
		args = append(args, "--build-context", quotePlanArg(context.Alias+"="+context.Dir))
	}
	if len(nd.Secrets) > 0 {
		args = append(args, "--build-context", quotePlanArg("klepkg_secrets="+nd.Work+"/.tmp/secret-context"))
	}
	contextPath := "<empty temp context>"
	if nd.OverlayDir != "" {
		if info, err := os.Stat(nd.OverlayDir); err == nil && info.IsDir() {
			contextPath = quotePlanArg(nd.OverlayDir)
		}
	}
	if nd.Node.OutputType == model.OutputTypeImage {
		args = append(args, "-t", quotePlanArg(nd.ImageTag), "-f", quotePlanArg(nd.Containerfile), contextPath)
	} else {
		args = append(args, "--output", quotePlanArg("type=local,dest="+nd.Work+"/.tmp/export"), "-f", quotePlanArg(nd.Containerfile), contextPath)
	}
	return args
}

func quotePlanArg(value string) string {
	if value == "" || strings.ContainsAny(value, " \t\r\n'\"\\$`") {
		return strconv.Quote(value)
	}
	return value
}

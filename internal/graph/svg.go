package graph

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const svgStyle = `
text { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace; fill: #0f172a; }
.title { font-size: 18px; font-weight: 700; }
.subtitle { font-size: 11px; fill: #475569; }
.lane-title { font-size: 15px; font-weight: 700; }
.lane-artifacts { font-size: 11px; fill: #334155; }
.card-title { font-size: 15px; font-weight: 700; }
.card-meta { font-size: 11px; fill: #475569; }
.card-artifact { font-size: 12px; fill: #0f172a; }
.card-empty { font-size: 11px; fill: #64748b; font-style: italic; }
.card-oci { font-size: 10px; fill: #475569; }
.chip-text { font-size: 9.5px; font-weight: 700; letter-spacing: .4px; }
.edge-artifact { fill: none; stroke: #475569; stroke-width: 1.6; }
.edge-base { fill: none; stroke: #7c3aed; stroke-width: 1.8; stroke-dasharray: 6 4; }
.edge-label { font-size: 10.5px; fill: #334155; paint-order: stroke; stroke: #ffffff; stroke-width: 4px; stroke-linejoin: round; }
.legend-text { font-size: 11px; fill: #334155; }
`

func RenderSVG(g *Graph) ([]byte, error) {
	sc, err := buildScene(g)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s" role="img" aria-labelledby="graph-title graph-description">`+"\n",
		formatNumber(sc.width), formatNumber(sc.height), formatNumber(sc.width), formatNumber(sc.height))
	b.WriteString("  <title id=\"graph-title\">klepkg build plan</title>\n")
	fmt.Fprintf(&b, "  <desc id=\"graph-description\">Dependency graph of the selected build plan with %d build node(s) across %d target(s). Requested packages are marked as target artifact roots; arrows show artifact and base-image dependencies.</desc>\n",
		len(sc.cards), len(sc.lanes))
	b.WriteString("  <defs>\n")
	b.WriteString("    <marker id=\"arrow-artifact\" markerWidth=\"9\" markerHeight=\"9\" refX=\"8.5\" refY=\"4.5\" orient=\"auto\" markerUnits=\"userSpaceOnUse\"><path d=\"M0,0 L9,4.5 L0,9 Z\" fill=\"#475569\"/></marker>\n")
	b.WriteString("    <marker id=\"arrow-base\" markerWidth=\"9\" markerHeight=\"9\" refX=\"8.5\" refY=\"4.5\" orient=\"auto\" markerUnits=\"userSpaceOnUse\"><path d=\"M0,0 L9,4.5 L0,9 Z\" fill=\"#7c3aed\"/></marker>\n")
	b.WriteString("    <style>")
	b.WriteString(svgStyle)
	b.WriteString("</style>\n")
	b.WriteString("  </defs>\n")
	fmt.Fprintf(&b, `  <rect x="0" y="0" width="%s" height="%s" fill="#ffffff"/>`+"\n", formatNumber(sc.width), formatNumber(sc.height))
	fmt.Fprintf(&b, `  <text x="%s" y="38" class="title">klepkg build plan</text>`+"\n", formatNumber(canvasMargin))
	fmt.Fprintf(&b, `  <text x="%s" y="59" class="subtitle">%s</text>`+"\n", formatNumber(canvasMargin), escapeXML(sc.subtitle))

	for _, ln := range sc.lanes {
		fmt.Fprintf(&b, `  <rect x="%s" y="%s" width="%s" height="%s" rx="%s" fill="#f8fafc" stroke="#e2e8f0" stroke-width="1"/>`+"\n",
			formatNumber(ln.left), formatNumber(ln.top), formatNumber(ln.width), formatNumber(ln.height), formatNumber(laneCornerRadius))
	}

	for _, r := range sc.routes {
		class := "edge-artifact"
		marker := "arrow-artifact"
		if r.edge.Kind == EdgeBaseImage {
			class = "edge-base"
			marker = "arrow-base"
		}
		fmt.Fprintf(&b, `  <path d="%s" class="%s" marker-end="url(#%s)"/>`+"\n", escapeXML(r.path), class, marker)
	}

	for _, ln := range sc.lanes {
		fmt.Fprintf(&b, `  <rect x="%s" y="%s" width="%s" height="%s" fill="#f8fafc"/>`+"\n",
			formatNumber(ln.left+laneCornerRadius), formatNumber(ln.top+1),
			formatNumber(ln.width-2*laneCornerRadius), formatNumber(ln.headerHeight-1))
		fmt.Fprintf(&b, `  <text x="%s" y="%s" class="lane-title">target %s</text>`+"\n",
			formatNumber(ln.left+lanePadX), formatNumber(ln.top+28), escapeXML(ln.target.Platform))
		for i, line := range ln.headerLines {
			fmt.Fprintf(&b, `  <text x="%s" y="%s" class="lane-artifacts">%s</text>`+"\n",
				formatNumber(ln.left+lanePadX), formatNumber(ln.top+48+float64(i)*16), escapeXML(line))
		}
		fmt.Fprintf(&b, `  <line x1="%s" y1="%s" x2="%s" y2="%s" stroke="#e2e8f0" stroke-width="1"/>`+"\n",
			formatNumber(ln.left+laneCornerRadius), formatNumber(ln.top+ln.headerHeight),
			formatNumber(ln.left+ln.width-laneCornerRadius), formatNumber(ln.top+ln.headerHeight))
	}

	for _, c := range sc.cards {
		drawCard(&b, c)
	}

	for _, r := range sc.routes {
		for i, line := range r.labelLines {
			fmt.Fprintf(&b, `  <text x="%s" y="%s" text-anchor="middle" class="edge-label">%s</text>`+"\n",
				formatNumber(r.labelX), formatNumber(r.labelY+float64(i)*edgeLabelLineHeight), escapeXML(line))
		}
	}

	drawLegend(&b, sc)

	b.WriteString("</svg>\n")
	return []byte(b.String()), nil
}

func drawCard(b *strings.Builder, c *card) {
	fill := "#ffffff"
	stroke := "#cbd5e1"
	strokeWidth := "1.2"
	if c.root {
		fill = "#eff6ff"
		stroke = "#2563eb"
		strokeWidth = "2"
	}
	fmt.Fprintln(b, "  <g>")
	fmt.Fprintf(b, "    <title>%s</title>\n", escapeXML(nodeTooltip(c.node)))
	fmt.Fprintf(b, `    <rect x="%s" y="%s" width="%s" height="%s" rx="10" fill="%s" stroke="%s" stroke-width="%s"/>`+"\n",
		formatNumber(c.x), formatNumber(c.y), formatNumber(c.w), formatNumber(c.h), fill, stroke, strokeWidth)

	top := c.y + cardTopPad
	for _, line := range c.titleLines {
		fmt.Fprintf(b, `    <text x="%s" y="%s" class="card-title">%s</text>`+"\n",
			formatNumber(c.x+cardPadX), formatNumber(top+14), escapeXML(line))
		top += cardTitleLine
	}
	top += 3
	for _, line := range c.metaLines {
		fmt.Fprintf(b, `    <text x="%s" y="%s" class="card-meta">%s</text>`+"\n",
			formatNumber(c.x+cardPadX), formatNumber(top+11), escapeXML(line))
		top += cardMetaLine
	}
	top += 8

	chipX := c.x + cardPadX
	outputType := c.node.OutputType
	if outputType == "" {
		outputType = "rootfs"
	}
	outputLabel := strings.ToUpper(outputType)
	outputFill, outputText := "#e0f2fe", "#075985"
	if outputType == "image" {
		outputFill, outputText = "#ede9fe", "#5b21b6"
	}
	chipX = drawChip(b, chipX, top, outputLabel, outputFill, outputText)
	if c.root {
		drawChip(b, chipX+6, top, "REQUESTED", "#2563eb", "#ffffff")
	}
	top += cardChipHeight + 8

	for _, line := range c.artifactLines {
		class := "card-artifact"
		if c.emptyArtifacts {
			class = "card-empty"
		}
		fmt.Fprintf(b, `    <text x="%s" y="%s" class="%s">%s</text>`+"\n",
			formatNumber(c.x+cardPadX), formatNumber(top+12), class, escapeXML(line))
		top += cardArtifactLine
	}
	if len(c.ociLines) > 0 {
		top += 8
		for _, line := range c.ociLines {
			fmt.Fprintf(b, `    <text x="%s" y="%s" class="card-oci">%s</text>`+"\n",
				formatNumber(c.x+cardPadX), formatNumber(top+9), escapeXML(line))
			top += cardOCILine
		}
	}
	b.WriteString("  </g>\n")
}

func drawChip(b *strings.Builder, x, y float64, label, fill, textFill string) float64 {
	width := textWidth(label, chipFont) + 14
	fmt.Fprintf(b, `    <rect x="%s" y="%s" width="%s" height="%s" rx="9" fill="%s"/>`+"\n",
		formatNumber(x), formatNumber(y), formatNumber(width), formatNumber(18), fill)
	fmt.Fprintf(b, `    <text x="%s" y="%s" class="chip-text" fill="%s">%s</text>`+"\n",
		formatNumber(x+7), formatNumber(y+12.5), textFill, escapeXML(label))
	return x + width
}

func nodeTooltip(node Node) string {
	parts := []string{
		node.ID,
		fmt.Sprintf("package: %s (source %s:%s)", node.LocalName, node.Repository, node.Package),
		"target: " + node.Target,
		fmt.Sprintf("build environment: %s (build platform %s)", node.BuildEnvironment, node.BuildPlatform),
		"output type: " + node.OutputType,
	}
	if len(node.Artifacts) > 0 {
		names := make([]string, 0, len(node.Artifacts))
		for _, artifact := range node.Artifacts {
			names = append(names, artifact.Name)
		}
		parts = append(parts, "artifacts: "+strings.Join(names, ", "))
	}
	if node.Root {
		parts = append(parts, "requested target package: yes")
	} else {
		parts = append(parts, "requested target package: no")
	}
	if node.OCIReference != "" {
		parts = append(parts, "oci reference: "+node.OCIReference)
	}
	return strings.Join(parts, "\n")
}

func drawLegend(b *strings.Builder, sc *scene) {
	for rowIndex, row := range sc.legendRows {
		rowY := sc.legendTop + float64(rowIndex)*legendRowGap
		baseline := rowY + 15
		for _, item := range row.items {
			x := canvasMargin + item.x
			switch item.kind {
			case "root":
				fmt.Fprintf(b, `  <rect x="%s" y="%s" width="22" height="14" rx="4" fill="#eff6ff" stroke="#2563eb" stroke-width="1.5"/>`+"\n",
					formatNumber(x), formatNumber(baseline-11))
				fmt.Fprintf(b, `  <text x="%s" y="%s" class="legend-text">%s</text>`+"\n",
					formatNumber(x+legendSymbolW), formatNumber(baseline), escapeXML(item.text))
			case "node":
				fmt.Fprintf(b, `  <rect x="%s" y="%s" width="22" height="14" rx="4" fill="#ffffff" stroke="#cbd5e1" stroke-width="1.2"/>`+"\n",
					formatNumber(x), formatNumber(baseline-11))
				fmt.Fprintf(b, `  <text x="%s" y="%s" class="legend-text">%s</text>`+"\n",
					formatNumber(x+legendSymbolW), formatNumber(baseline), escapeXML(item.text))
			case "artifact", "base":
				class := "edge-artifact"
				marker := "arrow-artifact"
				if item.kind == "base" {
					class = "edge-base"
					marker = "arrow-base"
				}
				fmt.Fprintf(b, `  <line x1="%s" y1="%s" x2="%s" y2="%s" class="%s" marker-end="url(#%s)"/>`+"\n",
					formatNumber(x), formatNumber(baseline-4), formatNumber(x+20), formatNumber(baseline-4), class, marker)
				fmt.Fprintf(b, `  <text x="%s" y="%s" class="legend-text">%s</text>`+"\n",
					formatNumber(x+legendSymbolW+legendTextGap), formatNumber(baseline), escapeXML(item.text))
			default:
				fmt.Fprintf(b, `  <text x="%s" y="%s" class="legend-text">%s</text>`+"\n",
					formatNumber(x), formatNumber(baseline), escapeXML(item.text))
			}
		}
	}
}

func WriteSVG(path string, g *Graph) error {
	if path == "" {
		return fmt.Errorf("graph: output path must not be empty")
	}
	if !strings.EqualFold(filepath.Ext(path), ".svg") {
		return fmt.Errorf("graph: output path %q must end in .svg; only SVG graphs are supported", path)
	}
	data, err := RenderSVG(g)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("graph: create output %q: %w", path, err)
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("graph: write output %q: %w", path, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("graph: write output %q: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("graph: write output %q: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("graph: replace output %q: %w", path, err)
	}
	renamed = true
	return nil
}

func escapeXML(value string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}

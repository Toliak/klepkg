package graph

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	canvasMargin        = 32.0
	minCanvasInnerWidth = 840.0
	lanesTop            = 88.0
	lanePadX            = 20.0
	laneBodyPadTop      = 12.0
	laneBodyPadBottom   = 18.0
	laneGap             = 30.0
	laneCornerRadius    = 14.0

	cardWidth        = 280.0
	cardPadX         = 16.0
	cardTopPad       = 14.0
	cardBottomPad    = 14.0
	cardGapY         = 22.0
	cardTitleLine    = 18.0
	cardMetaLine     = 14.0
	cardChipHeight   = 20.0
	cardArtifactLine = 15.0
	cardOCILine      = 12.0

	columnGapMin        = 100.0
	columnGapMax        = 260.0
	columnLabelPadding  = 40.0
	edgeLabelMaxChars   = 32
	edgeLabelLineHeight = 13.0
	edgeLabelFontSize   = 10.5

	cardTitleFont   = 15.0
	metaFont        = 11.0
	artifactFont    = 12.0
	ociFont         = 10.0
	laneTextFont    = 11.0
	legendFont      = 11.0
	chipFont        = 9.5
	legendRowGap    = 24.0
	legendItemGap   = 22.0
	legendSymbolW   = 26.0
	legendTextGap   = 8.0
	legendTopOffset = 26.0
)

type card struct {
	node           Node
	root           bool
	x, y, w, h     float64
	rank           int
	titleLines     []string
	metaLines      []string
	artifactLines  []string
	ociLines       []string
	emptyArtifacts bool
}

type lane struct {
	target          Target
	left, top       float64
	width           float64
	headerHeight    float64
	height          float64
	maxColumnHeight float64
	headerLines     []string
	cardsByRank     map[int][]*card
}

type route struct {
	edge        Edge
	from, to    *card
	fromY, toY  float64
	path        string
	labelLines  []string
	labelX      float64
	labelY      float64
	labelHeight float64
}

type legendItem struct {
	kind string
	text string
	x    float64
}

type legendRow struct {
	items []legendItem
}

type scene struct {
	width      float64
	height     float64
	innerWidth float64
	lanes      []*lane
	cards      []*card
	routes     []*route
	legendRows []legendRow
	subtitle   string
	legendTop  float64
}

func buildScene(g *Graph) (*scene, error) {
	if g == nil {
		return nil, fmt.Errorf("graph: graph is nil")
	}
	ranks, err := computeRanks(g)
	if err != nil {
		return nil, err
	}

	lanes := make([]*lane, 0, len(g.Targets))
	lanesByPlatform := make(map[string]*lane, len(g.Targets))
	for _, target := range g.Targets {
		if target.Platform == "" {
			return nil, fmt.Errorf("graph: target platform must not be empty")
		}
		if _, exists := lanesByPlatform[target.Platform]; exists {
			return nil, fmt.Errorf("graph: duplicate target %q", target.Platform)
		}
		ln := &lane{target: target, cardsByRank: map[int][]*card{}}
		lanes = append(lanes, ln)
		lanesByPlatform[target.Platform] = ln
	}

	var cards []*card
	cardsByID := make(map[string]*card, len(g.Nodes))
	for _, node := range g.Nodes {
		ln := lanesByPlatform[node.Target]
		if ln == nil {
			return nil, fmt.Errorf("graph: node %q references unknown target %q", node.ID, node.Target)
		}
		c := measureCard(node, ranks[node.ID])
		cards = append(cards, c)
		cardsByID[node.ID] = c
		ln.cardsByRank[c.rank] = append(ln.cardsByRank[c.rank], c)
	}

	routes, maxLabelWidth, err := prepareRoutes(g.Edges, cardsByID)
	if err != nil {
		return nil, err
	}
	colGap := math.Min(columnGapMax, math.Max(columnGapMin, maxLabelWidth+columnLabelPadding))

	maxRank := 0
	for _, rank := range ranks {
		if rank > maxRank {
			maxRank = rank
		}
	}
	innerWidth := lanePadX*2 + float64(maxRank+1)*cardWidth + float64(maxRank)*colGap
	if innerWidth < minCanvasInnerWidth {
		innerWidth = minCanvasInnerWidth
	}

	headerMaxChars := charCapacity(innerWidth-2*lanePadX, laneTextFont)
	for _, ln := range lanes {
		ln.left = canvasMargin
		ln.width = innerWidth
		ln.headerLines = targetArtifactLines(ln.target, headerMaxChars)
		if len(ln.headerLines) == 0 {
			ln.headerHeight = 44
		} else {
			ln.headerHeight = 62 + float64(len(ln.headerLines)-1)*16
		}
		for rank := 0; rank <= maxRank; rank++ {
			column := ln.cardsByRank[rank]
			sort.Slice(column, func(i, j int) bool {
				a, b := column[i].node, column[j].node
				if a.LocalName != b.LocalName {
					return a.LocalName < b.LocalName
				}
				if a.BuildEnvironment != b.BuildEnvironment {
					return a.BuildEnvironment < b.BuildEnvironment
				}
				return a.ID < b.ID
			})
			height := 0.0
			for i, c := range column {
				if i > 0 {
					height += cardGapY
				}
				height += c.h
			}
			if height > ln.maxColumnHeight {
				ln.maxColumnHeight = height
			}
		}
	}

	top := lanesTop
	for _, ln := range lanes {
		ln.top = top
		ln.height = ln.headerHeight + laneBodyPadTop + ln.maxColumnHeight + laneBodyPadBottom
		top += ln.height + laneGap
	}
	lanesBottom := lanesTop
	if len(lanes) > 0 {
		lanesBottom = top - laneGap
	}

	orderedCards := make([]*card, 0, len(cards))
	for _, ln := range lanes {
		for rank := 0; rank <= maxRank; rank++ {
			y := ln.top + ln.headerHeight + laneBodyPadTop
			x := ln.left + lanePadX + float64(rank)*(cardWidth+colGap)
			for _, c := range ln.cardsByRank[rank] {
				c.x = x
				c.y = y
				y += c.h + cardGapY
				orderedCards = append(orderedCards, c)
			}
		}
	}
	cards = orderedCards

	if err := layoutRoutes(routes, colGap); err != nil {
		return nil, err
	}

	legendRows := buildLegend(innerWidth)
	legendTop := lanesBottom + legendTopOffset
	height := legendTop + float64(len(legendRows))*legendRowGap + canvasMargin

	return &scene{
		width:      2*canvasMargin + innerWidth,
		height:     height,
		innerWidth: innerWidth,
		lanes:      lanes,
		cards:      cards,
		routes:     routes,
		legendRows: legendRows,
		subtitle:   fmt.Sprintf("%d build node(s) across %d target(s)", len(cards), len(lanes)),
		legendTop:  legendTop,
	}, nil
}

func computeRanks(g *Graph) (map[string]int, error) {
	ranks := make(map[string]int, len(g.Nodes))
	indegree := make(map[string]int, len(g.Nodes))
	outgoing := make(map[string][]string, len(g.Edges))

	for _, node := range g.Nodes {
		if node.ID == "" {
			return nil, fmt.Errorf("graph: node id must not be empty")
		}
		if _, exists := ranks[node.ID]; exists {
			return nil, fmt.Errorf("graph: duplicate node %q", node.ID)
		}
		ranks[node.ID] = 0
		indegree[node.ID] = 0
	}
	for _, edge := range g.Edges {
		if _, ok := ranks[edge.From]; !ok {
			return nil, fmt.Errorf("graph: edge references unknown node %q", edge.From)
		}
		if _, ok := ranks[edge.To]; !ok {
			return nil, fmt.Errorf("graph: edge references unknown node %q", edge.To)
		}
		indegree[edge.To]++
		outgoing[edge.From] = append(outgoing[edge.From], edge.To)
	}

	ready := make([]string, 0, len(ranks))
	for id, degree := range indegree {
		if degree == 0 {
			ready = append(ready, id)
		}
	}
	sort.Strings(ready)

	visited := 0
	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		visited++
		for _, next := range outgoing[id] {
			if ranks[next] < ranks[id]+1 {
				ranks[next] = ranks[id] + 1
			}
			indegree[next]--
			if indegree[next] == 0 {
				ready = append(ready, next)
				sort.Strings(ready)
			}
		}
	}
	if visited != len(ranks) {
		return nil, fmt.Errorf("graph: dependency cycle in selected graph")
	}
	return ranks, nil
}

func prepareRoutes(edges []Edge, cardsByID map[string]*card) ([]*route, float64, error) {
	prepared := make([]*route, 0, len(edges))
	for _, edge := range edges {
		from := cardsByID[edge.From]
		if from == nil {
			return nil, 0, fmt.Errorf("graph: edge references unknown node %q", edge.From)
		}
		to := cardsByID[edge.To]
		if to == nil {
			return nil, 0, fmt.Errorf("graph: edge references unknown node %q", edge.To)
		}
		if edge.Kind != EdgeArtifact && edge.Kind != EdgeBaseImage {
			return nil, 0, fmt.Errorf("graph: unsupported edge kind %q", edge.Kind)
		}
		label := edgeLabel(edge)
		lines := wrapText(label, edgeLabelMaxChars)
		if len(lines) == 0 {
			lines = []string{label}
		}
		prepared = append(prepared, &route{
			edge:       edge,
			from:       from,
			to:         to,
			labelLines: lines,
		})
	}
	sort.SliceStable(prepared, func(i, j int) bool {
		return routeKey(prepared[i]) < routeKey(prepared[j])
	})

	maxLabelWidth := 0.0
	for _, r := range prepared {
		for _, line := range r.labelLines {
			if width := textWidth(line, edgeLabelFontSize); width > maxLabelWidth {
				maxLabelWidth = width
			}
		}
	}
	return prepared, maxLabelWidth, nil
}

func layoutRoutes(routes []*route, colGap float64) error {
	outgoing := map[*card][]*route{}
	incoming := map[*card][]*route{}
	for _, r := range routes {
		outgoing[r.from] = append(outgoing[r.from], r)
		incoming[r.to] = append(incoming[r.to], r)
	}

	for c, list := range outgoing {
		sort.SliceStable(list, func(i, j int) bool {
			yi := list[i].to.y + list[i].to.h/2
			yj := list[j].to.y + list[j].to.h/2
			if yi != yj {
				return yi < yj
			}
			return routeKey(list[i]) < routeKey(list[j])
		})
		for i, r := range list {
			r.fromY = c.y + c.h/2 + portOffset(i, len(list), c.h)
		}
	}
	for c, list := range incoming {
		sort.SliceStable(list, func(i, j int) bool {
			yi := list[i].from.y + list[i].from.h/2
			yj := list[j].from.y + list[j].from.h/2
			if yi != yj {
				return yi < yj
			}
			return routeKey(list[i]) < routeKey(list[j])
		})
		for i, r := range list {
			r.toY = c.y + c.h/2 + portOffset(i, len(list), c.h)
		}
	}

	type labelCandidate struct {
		route   *route
		gap     int
		centerY float64
	}
	candidates := make([]labelCandidate, 0, len(routes))
	for _, r := range routes {
		sx := r.from.x + r.from.w
		tx := r.to.x
		dx := tx - sx
		if dx <= 0 {
			return fmt.Errorf("graph: edge from %q to %q does not advance through the graph", r.edge.From, r.edge.To)
		}
		c1x := sx + dx*0.45
		c2x := tx - dx*0.45
		r.path = fmt.Sprintf("M %s %s C %s %s, %s %s, %s %s",
			formatNumber(sx), formatNumber(r.fromY),
			formatNumber(c1x), formatNumber(r.fromY),
			formatNumber(c2x), formatNumber(r.toY),
			formatNumber(tx), formatNumber(r.toY),
		)
		r.labelX = sx + math.Min(dx/2, colGap/2)
		t := (r.labelX - sx) / dx
		centerY := cubicY(r.fromY, r.toY, t)
		r.labelHeight = float64(len(r.labelLines))*edgeLabelLineHeight + 4
		candidates = append(candidates, labelCandidate{route: r, gap: r.from.rank, centerY: centerY})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].gap != candidates[j].gap {
			return candidates[i].gap < candidates[j].gap
		}
		if candidates[i].centerY != candidates[j].centerY {
			return candidates[i].centerY < candidates[j].centerY
		}
		return routeKey(candidates[i].route) < routeKey(candidates[j].route)
	})
	type labelRect struct {
		top, bottom float64
	}
	placedByGap := map[int][]labelRect{}
	for _, candidate := range candidates {
		r := candidate.route
		top := candidate.centerY - r.labelHeight/2
		placed := placedByGap[candidate.gap]
		for {
			conflict := false
			for _, rect := range placed {
				if top < rect.bottom+4 && top+r.labelHeight > rect.top-4 {
					top = rect.bottom + 8
					conflict = true
					break
				}
			}
			if !conflict {
				break
			}
		}
		placed = append(placed, labelRect{top: top, bottom: top + r.labelHeight})
		placedByGap[candidate.gap] = placed
		r.labelY = top + 13
	}
	return nil
}

func cubicY(fromY, toY, t float64) float64 {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	u := 1 - t
	return fromY*(u*u*u+3*u*u*t) + toY*(3*u*t*t+t*t*t)
}

func portOffset(index, count int, height float64) float64 {
	if count <= 1 {
		return 0
	}
	span := math.Min(14*float64(count-1), math.Max(0, height-36))
	step := span / float64(count-1)
	return -span/2 + float64(index)*step
}

func routeKey(r *route) string {
	e := r.edge
	return e.From + "\x00" + e.To + "\x00" + string(e.Kind) + "\x00" + e.Artifact + "\x00" + e.Alias
}

func edgeLabel(edge Edge) string {
	label := edge.Artifact
	if edge.Kind == EdgeBaseImage {
		label = "base image: " + edge.Artifact
	} else if edge.Alias != "" {
		label += " (as " + edge.Alias + ")"
	}
	if edge.CrossEnvironment {
		label += " · cross-env"
	}
	return label
}

func measureCard(node Node, rank int) *card {
	c := &card{
		node: node,
		root: node.Root,
		w:    cardWidth,
		rank: rank,
	}
	inner := cardWidth - 2*cardPadX
	c.titleLines = wrapText(node.LocalName, charCapacity(inner, cardTitleFont))
	if len(c.titleLines) == 0 {
		c.titleLines = []string{""}
	}
	meta := node.BuildEnvironment
	if node.BuildPlatform != "" {
		meta += " · " + node.BuildPlatform
	}
	c.metaLines = wrapText(meta, charCapacity(inner, metaFont))
	for _, artifact := range node.Artifacts {
		lines := wrapText(artifact.Name, charCapacity(inner-12, artifactFont))
		if len(lines) == 0 {
			continue
		}
		lines[0] = "• " + lines[0]
		for i := 1; i < len(lines); i++ {
			lines[i] = "  " + lines[i]
		}
		c.artifactLines = append(c.artifactLines, lines...)
	}
	if len(c.artifactLines) == 0 {
		c.artifactLines = []string{"no artifacts"}
		c.emptyArtifacts = true
	}
	if node.OCIReference != "" {
		c.ociLines = wrapText("OCI: "+node.OCIReference, charCapacity(inner, ociFont))
	}

	top := cardTopPad
	top += float64(len(c.titleLines)) * cardTitleLine
	top += 3
	top += float64(len(c.metaLines)) * cardMetaLine
	top += 8 + cardChipHeight
	top += 8
	top += float64(len(c.artifactLines)) * cardArtifactLine
	if len(c.ociLines) > 0 {
		top += 8 + float64(len(c.ociLines))*cardOCILine
	}
	top += cardBottomPad
	c.h = top
	return c
}

func targetArtifactLines(target Target, maxChars int) []string {
	entries := make([]string, 0, len(target.Artifacts))
	for _, artifact := range target.Artifacts {
		entry := artifact.Package + "/" + artifact.Artifact
		if artifact.ExportName != "" && artifact.ExportName != artifact.Artifact {
			entry += " -> " + artifact.ExportName
		}
		if artifact.Mode == "image" {
			entry += " [image]"
		}
		entries = append(entries, entry)
	}
	sort.Strings(entries)
	return packPrefixed("target artifacts: ", entries, maxChars)
}

func packPrefixed(prefix string, entries []string, maxChars int) []string {
	if len(entries) == 0 {
		return nil
	}
	prefixRunes := []rune(prefix)
	indent := strings.Repeat(" ", len(prefixRunes))
	bodyMax := maxChars - len(prefixRunes)
	if bodyMax < 12 {
		bodyMax = maxChars
		indent = ""
	}
	var lines []string
	for _, entry := range entries {
		parts := wrapText(entry, bodyMax)
		if len(parts) == 0 {
			continue
		}
		if len(lines) == 0 {
			lines = append(lines, prefix+parts[0])
		} else {
			last := len(lines) - 1
			if runeLen(lines[last])+2+runeLen(parts[0]) <= maxChars {
				lines[last] += "  " + parts[0]
			} else {
				lines = append(lines, indent+parts[0])
			}
		}
		for _, part := range parts[1:] {
			lines = append(lines, indent+part)
		}
	}
	return lines
}

func buildLegend(maxWidth float64) []legendRow {
	items := []legendItem{
		{kind: "root", text: "requested package (target artifact root)"},
		{kind: "node", text: "transitive build dependency"},
		{kind: "artifact", text: "artifact dependency (label names the selected artifact)"},
		{kind: "base", text: "package-built base image"},
		{kind: "text", text: "cross-env marks an edge across build environments"},
	}
	var rows []legendRow
	x := 0.0
	for _, item := range items {
		width := legendItemWidth(item)
		if len(rows) == 0 {
			rows = append(rows, legendRow{})
		} else if x > 0 && x+legendItemGap+width > maxWidth {
			rows = append(rows, legendRow{})
			x = 0
		}
		if x > 0 {
			x += legendItemGap
		}
		item.x = x
		last := len(rows) - 1
		rows[last].items = append(rows[last].items, item)
		x += width
	}
	return rows
}

func legendItemWidth(item legendItem) float64 {
	symbol := 0.0
	switch item.kind {
	case "root", "node":
		symbol = legendSymbolW
	case "artifact", "base":
		symbol = legendSymbolW + legendTextGap
	}
	return symbol + textWidth(item.text, legendFont)
}

func charCapacity(width, fontSize float64) int {
	chars := int(width / (fontSize * 0.6))
	if chars < 1 {
		return 1
	}
	return chars
}

func wrapText(value string, maxChars int) []string {
	if maxChars < 1 {
		maxChars = 1
	}
	words := strings.Fields(value)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	var current []rune
	flush := func() {
		if len(current) > 0 {
			lines = append(lines, string(current))
			current = nil
		}
	}
	for _, word := range words {
		wordRunes := []rune(word)
		if len(wordRunes) > maxChars {
			flush()
			for len(wordRunes) > maxChars {
				lines = append(lines, string(wordRunes[:maxChars]))
				wordRunes = wordRunes[maxChars:]
			}
			current = append(current, wordRunes...)
			continue
		}
		if len(current) == 0 {
			current = append(current, wordRunes...)
			continue
		}
		if len(current)+1+len(wordRunes) <= maxChars {
			current = append(current, ' ')
			current = append(current, wordRunes...)
			continue
		}
		flush()
		current = append(current, wordRunes...)
	}
	flush()
	return lines
}

func runeLen(value string) int {
	return len([]rune(value))
}

func textWidth(value string, fontSize float64) float64 {
	return float64(runeLen(value)) * fontSize * 0.6
}

func formatNumber(value float64) string {
	if math.Abs(value-math.Round(value)) < 0.0001 {
		return fmt.Sprintf("%.0f", value)
	}
	return fmt.Sprintf("%.2f", value)
}

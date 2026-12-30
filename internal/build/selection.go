package build

import (
	"fmt"
	"runtime"
	"sort"
)

type Options struct {
	Package          string
	Target           string
	BuildEnvironment string
	Jobs             int
	Graph            string
	AcceptStaleCache []string
}

type selection struct {
	Roots       []*nodeData
	Nodes       []*nodeData
	AcceptStale map[string]bool
}

func selectBuild(prepared *preparedPlan, opts Options) (*selection, error) {
	knownEnvs := map[string]bool{}
	for _, nd := range prepared.Nodes {
		knownEnvs[nd.Node.BuildEnvironment] = true
	}
	if opts.BuildEnvironment != "" && !knownEnvs[opts.BuildEnvironment] {
		return nil, fmt.Errorf("unknown build environment: %s", opts.BuildEnvironment)
	}

	target := opts.Target
	if target == "" {
		target = prepared.Plan.DefaultTarget
	}
	pkg := opts.Package

	type groupKey struct{ target, local string }
	groups := map[groupKey][]*nodeData{}
	addGroup := func(nd *nodeData) {
		key := groupKey{nd.Node.Target, nd.Node.LocalName}
		groups[key] = append(groups[key], nd)
	}

	if target == "all" {
		if pkg != "" {
			found := false
			for _, nd := range prepared.Nodes {
				if nd.Node.LocalName == pkg {
					found = true
					addGroup(nd)
				}
			}
			if !found {
				return nil, fmt.Errorf("unknown package: %s", pkg)
			}
		} else {
			for _, nd := range prepared.Nodes {
				addGroup(nd)
			}
		}
	} else {
		if pkg != "" {
			for _, nd := range prepared.Nodes {
				if nd.Node.Target == target && nd.Node.LocalName == pkg {
					addGroup(nd)
				}
			}
			if len(groups) == 0 {
				return nil, fmt.Errorf("unknown package/target: %s/%s", pkg, target)
			}
		} else {
			for _, nd := range prepared.Nodes {
				if nd.Node.Target == target {
					addGroup(nd)
				}
			}
			if len(groups) == 0 {
				return nil, fmt.Errorf("unknown target: %s", target)
			}
		}
	}

	keys := make([]groupKey, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].target != keys[j].target {
			return keys[i].target < keys[j].target
		}
		return keys[i].local < keys[j].local
	})

	var roots []*nodeData
	for _, key := range keys {
		node, err := chooseEnvironment(groups[key], opts.BuildEnvironment)
		if err != nil {
			return nil, err
		}
		roots = append(roots, node)
	}

	nodes, err := closureInOrder(prepared, roots)
	if err != nil {
		return nil, err
	}
	sel := &selection{Roots: roots, Nodes: nodes}
	if err := applyAcceptStaleCache(sel, opts.AcceptStaleCache); err != nil {
		return nil, err
	}
	return sel, nil
}

func selectDist(prepared *preparedPlan, opts Options) (*selection, error) {
	knownEnvs := map[string]bool{}
	for _, nd := range prepared.Nodes {
		knownEnvs[nd.Node.BuildEnvironment] = true
	}
	if opts.BuildEnvironment != "" && !knownEnvs[opts.BuildEnvironment] {
		return nil, fmt.Errorf("unknown build environment: %s", opts.BuildEnvironment)
	}
	target := opts.Target
	if target == "" {
		target = prepared.Plan.DefaultTarget
	}
	type groupKey struct{ target, local string }
	groups := map[groupKey][]*nodeData{}
	if target == "all" {
		for _, nd := range prepared.Nodes {
			if !nd.Node.Exported {
				continue
			}
			key := groupKey{nd.Node.Target, nd.Node.LocalName}
			groups[key] = append(groups[key], nd)
		}
	} else {
		targetExists := false
		for _, nd := range prepared.Nodes {
			if nd.Node.Target != target {
				continue
			}
			targetExists = true
			if !nd.Node.Exported {
				continue
			}
			key := groupKey{nd.Node.Target, nd.Node.LocalName}
			groups[key] = append(groups[key], nd)
		}
		if !targetExists {
			return nil, fmt.Errorf("unknown target: %s", target)
		}
	}
	keys := make([]groupKey, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].target != keys[j].target {
			return keys[i].target < keys[j].target
		}
		return keys[i].local < keys[j].local
	})
	var roots []*nodeData
	for _, key := range keys {
		node, err := chooseEnvironment(groups[key], opts.BuildEnvironment)
		if err != nil {
			return nil, err
		}
		roots = append(roots, node)
	}
	nodes, err := closureInOrder(prepared, roots)
	if err != nil {
		return nil, err
	}
	sel := &selection{Roots: roots, Nodes: nodes}
	if err := applyAcceptStaleCache(sel, opts.AcceptStaleCache); err != nil {
		return nil, err
	}
	return sel, nil
}

func applyAcceptStaleCache(sel *selection, names []string) error {
	if len(names) == 0 {
		return nil
	}
	selected := make(map[string]bool, len(sel.Nodes))
	for _, nd := range sel.Nodes {
		selected[nd.Node.LocalName] = true
	}
	requested := make(map[string]bool, len(names))
	for _, name := range names {
		if name == "" {
			return fmt.Errorf("--accept-stale-cache: package name must not be empty")
		}
		if !selected[name] {
			return fmt.Errorf("--accept-stale-cache: package %q is not in the selected build", name)
		}
		requested[name] = true
	}
	sel.AcceptStale = make(map[string]bool)
	for _, nd := range sel.Nodes {
		if requested[nd.Node.LocalName] {
			sel.AcceptStale[nd.Node.ID] = true
		}
	}
	return nil
}

func chooseEnvironment(candidates []*nodeData, requested string) (*nodeData, error) {
	byEnv := make(map[string]*nodeData, len(candidates))
	for _, nd := range candidates {
		byEnv[nd.Node.BuildEnvironment] = nd
	}
	if requested != "" {
		if nd, ok := byEnv[requested]; ok {
			return nd, nil
		}
		return nil, fmt.Errorf("build environment %s is not allowed for this package/target", requested)
	}
	host, err := hostPlatform()
	if err != nil {
		return nil, err
	}
	var matches []*nodeData
	for _, nd := range candidates {
		if nd.Node.BuildPlatform == host {
			matches = append(matches, nd)
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("no allowed build environment matches host platform %s; set --build-environment explicitly", host)
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("multiple allowed build environments match host platform %s; set --build-environment explicitly", host)
	}
	return matches[0], nil
}

func hostPlatform() (string, error) {
	switch runtime.GOOS {
	case "linux", "darwin":
	default:
		return "", fmt.Errorf("unsupported host operating system: %s", runtime.GOOS)
	}
	switch runtime.GOARCH {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("unsupported host architecture: %s", runtime.GOARCH)
	}
	return runtime.GOOS + "/" + runtime.GOARCH, nil
}

func closureInOrder(prepared *preparedPlan, roots []*nodeData) ([]*nodeData, error) {
	inClosure := map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if inClosure[id] {
			return nil
		}
		nd := prepared.ByID[id]
		if nd == nil {
			return fmt.Errorf("build: selected graph references unknown node %q", id)
		}
		inClosure[id] = true
		for _, dep := range nd.Node.Dependencies {
			if err := visit(dep.NodeID); err != nil {
				return err
			}
		}
		if nd.Node.BaseImageSource.IsPresent() {
			if err := visit(nd.Node.BaseImageSource.Value().NodeID); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range roots {
		if err := visit(root.Node.ID); err != nil {
			return nil, err
		}
	}

	index := make(map[string]int, len(prepared.Nodes))
	for i, nd := range prepared.Nodes {
		index[nd.Node.ID] = i
	}
	indegree := map[string]int{}
	dependents := map[string][]string{}
	for id := range inClosure {
		nd := prepared.ByID[id]
		deps := map[string]bool{}
		for _, dep := range nd.Node.Dependencies {
			deps[dep.NodeID] = true
		}
		if nd.Node.BaseImageSource.IsPresent() {
			deps[nd.Node.BaseImageSource.Value().NodeID] = true
		}
		for depID := range deps {
			if !inClosure[depID] {
				continue
			}
			indegree[id]++
			dependents[depID] = append(dependents[depID], id)
		}
	}
	var ready []string
	for id := range inClosure {
		if indegree[id] == 0 {
			ready = append(ready, id)
		}
	}
	sortByPreparedIndex := func(ids []string) {
		sort.Slice(ids, func(i, j int) bool {
			if index[ids[i]] != index[ids[j]] {
				return index[ids[i]] < index[ids[j]]
			}
			return ids[i] < ids[j]
		})
	}
	sortByPreparedIndex(ready)
	result := make([]*nodeData, 0, len(inClosure))
	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		result = append(result, prepared.ByID[id])
		for _, dependent := range dependents[id] {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				ready = append(ready, dependent)
			}
		}
		sortByPreparedIndex(ready)
	}
	if len(result) != len(inClosure) {
		return nil, fmt.Errorf("build: dependency cycle among selected nodes")
	}
	return result, nil
}

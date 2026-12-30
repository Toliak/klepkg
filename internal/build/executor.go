package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/toliak/klepkg/internal/diag"
	"github.com/toliak/klepkg/internal/model"
)

type Executor struct {
	Context  context.Context
	Stdout   io.Writer
	Stderr   io.Writer
	LogLevel diag.Level
}

func (e Executor) logger() diag.Logger {
	return diag.New(e.errOut(), e.LogLevel)
}

func (e Executor) out() io.Writer {
	if e.Stdout == nil {
		return os.Stdout
	}
	return e.Stdout
}

func (e Executor) errOut() io.Writer {
	if e.Stderr == nil {
		return os.Stderr
	}
	return e.Stderr
}

func (e Executor) context() context.Context {
	if e.Context == nil {
		return context.Background()
	}
	return e.Context
}

func (e Executor) Build(plan *model.Plan, opts Options) error {
	prepared, err := preparePlan(plan)
	if err != nil {
		return err
	}
	sel, err := selectBuild(prepared, opts)
	if err != nil {
		return err
	}
	jobs := opts.Jobs
	if jobs < 0 {
		return fmt.Errorf("--jobs must not be negative")
	}
	if jobs == 0 {
		jobs = runtime.NumCPU()
	}
	if jobs < 1 {
		jobs = 1
	}
	if err := e.runNodes(prepared, sel, jobs); err != nil {
		return err
	}
	return nil
}

func (e Executor) exportOCI(roots []*nodeData) error {
	ctx := e.context()
	for _, nd := range roots {
		if !nd.Node.Exported || nd.Node.OCIReference == "" || len(nd.Artifacts) != 1 {
			continue
		}
		archive := filepath.Join(nd.Pub, filepath.FromSlash(nd.Artifacts[0].PublishedRel))
		info, err := os.Stat(archive)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("missing OCI archive: %s", archive)
		}
		if err := e.podman(ctx, io.Discard, e.errOut(), "load", "-i", archive); err != nil {
			return fmt.Errorf("load OCI archive %s: %w", archive, err)
		}
		if err := e.podman(ctx, io.Discard, e.errOut(), "tag", nd.ImageTag, nd.Node.OCIReference); err != nil {
			e.podmanQuiet(context.Background(), "image", "rm", nd.ImageTag)
			return fmt.Errorf("tag OCI image %s as %s: %w", nd.ImageTag, nd.Node.OCIReference, err)
		}
		if nd.Node.OCIReference != nd.ImageTag {
			e.podmanQuiet(context.Background(), "image", "rm", nd.ImageTag)
		}
	}
	return nil
}

func (e Executor) runNodes(prepared *preparedPlan, sel *selection, jobs int) error {
	ctx, cancel := context.WithCancel(e.context())
	defer cancel()

	nodeSet := make(map[string]*nodeData, len(sel.Nodes))
	for _, nd := range sel.Nodes {
		nodeSet[nd.Node.ID] = nd
	}
	indegree := make(map[string]int, len(sel.Nodes))
	dependents := make(map[string][]string)
	for _, nd := range sel.Nodes {
		deps := map[string]bool{}
		for _, dep := range nd.Node.Dependencies {
			deps[dep.NodeID] = true
		}
		if nd.Node.BaseImageSource.IsPresent() {
			deps[nd.Node.BaseImageSource.Value().NodeID] = true
		}
		for depID := range deps {
			if _, ok := nodeSet[depID]; !ok {
				continue
			}
			indegree[nd.Node.ID]++
			dependents[depID] = append(dependents[depID], nd.Node.ID)
		}
	}
	for id := range dependents {
		sort.Strings(dependents[id])
	}
	ready := make([]string, 0, len(sel.Nodes))
	orderIndex := map[string]int{}
	for i, nd := range sel.Nodes {
		orderIndex[nd.Node.ID] = i
		if indegree[nd.Node.ID] == 0 {
			ready = append(ready, nd.Node.ID)
		}
	}
	sort.Slice(ready, func(i, j int) bool {
		return orderIndex[ready[i]] < orderIndex[ready[j]]
	})

	type result struct {
		id  string
		err error
	}
	results := make(chan result, len(sel.Nodes))
	stdout := &lockedWriter{w: e.out()}
	stderr := &lockedWriter{w: e.errOut()}
	runCtx := Executor{Context: ctx, Stdout: stdout, Stderr: stderr, LogLevel: e.LogLevel}

	running := 0
	completed := 0
	var firstErr error
	for completed < len(sel.Nodes) {
		if firstErr == nil {
			for len(ready) > 0 && running < jobs {
				id := ready[0]
				ready = ready[1:]
				running++
				go func(id string) {
					err := runCtx.buildNode(prepared, nodeSet[id], sel.AcceptStale[id])
					if err != nil {
						err = fmt.Errorf("node %s: %w", id, err)
					}
					results <- result{id: id, err: err}
				}(id)
			}
		}
		if running == 0 {
			if firstErr != nil {
				return firstErr
			}
			return fmt.Errorf("build: dependency cycle or unavailable node")
		}
		res := <-results
		running--
		completed++
		if res.err != nil {
			if firstErr == nil {
				firstErr = res.err
				cancel()
			}
			continue
		}
		if firstErr != nil {
			continue
		}
		for _, dependent := range dependents[res.id] {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				ready = append(ready, dependent)
			}
		}
		sort.Slice(ready, func(i, j int) bool {
			return orderIndex[ready[i]] < orderIndex[ready[j]]
		})
	}
	return firstErr
}

func (e Executor) buildNode(prepared *preparedPlan, nd *nodeData, acceptStale bool) (err error) {
	ctx := e.context()
	tmp := filepath.Join(nd.Work, ".tmp")
	pubTmp := nd.Pub + ".tmp"
	pubOld := nd.Pub + ".old"
	success := false
	imageTag := ""
	defer func() {
		_ = os.RemoveAll(tmp)
		if !success {
			_ = os.RemoveAll(pubTmp)
			_ = os.Remove(nd.Stamp)
			_ = os.Remove(nd.Stamp + ".tmp")
		}
		if imageTag != "" {
			e.podmanQuiet(context.Background(), "image", "rm", imageTag)
		}
		if _, statErr := os.Stat(pubOld); statErr == nil {
			if _, pubErr := os.Stat(nd.Pub); os.IsNotExist(pubErr) {
				_ = os.Rename(pubOld, nd.Pub)
			} else {
				_ = os.RemoveAll(pubOld)
			}
		}
	}()

	key, err := computeNodeKey(prepared, nd)
	if err != nil {
		return err
	}
	st, stampErr := readStamp(nd.Stamp)
	if stampErr == nil && st.Key == key {
		if cachedResultValid(nd, st) {
			e.logger().Debugf("node %s: cached result is current", nd.Node.ID)
			success = true
			return nil
		}
	} else if acceptStale {
		if stampErr != nil || !cachedResultValid(nd, st) {
			return fmt.Errorf("no valid cached result for package %q; --accept-stale-cache requires an existing successful build", nd.Node.LocalName)
		}
		e.logger().Warnf("accepting stale cached result for %s: build inputs changed (cached key %s, current key %s)",
			nd.Node.ID, st.Key, key)
		success = true
		return nil
	}
	_ = os.Remove(nd.Stamp)
	_ = os.Remove(nd.Stamp + ".tmp")
	e.logger().Debugf("node %s: cache miss", nd.Node.ID)

	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	exportDir := filepath.Join(tmp, "export")
	contextDir := filepath.Join(tmp, "context")
	secretsDir := filepath.Join(tmp, "secrets")
	for _, dir := range []string{exportDir, contextDir, secretsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.Chmod(secretsDir, 0o700); err != nil {
		return err
	}
	if err := os.RemoveAll(pubTmp); err != nil {
		return err
	}
	if err := os.RemoveAll(pubOld); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(nd.Pub), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(pubTmp, 0o755); err != nil {
		return err
	}

	secretContext := filepath.Join(tmp, "secret-context")
	if len(nd.Secrets) > 0 {
		if err := os.MkdirAll(secretContext, 0o700); err != nil {
			return err
		}
		for _, secret := range nd.Secrets {
			dest := filepath.Join(secretContext, secret.Name)
			info, statErr := os.Stat(secret.Path)
			switch {
			case statErr == nil && info.Mode().IsRegular():
				if err := copyFile(secret.Path, dest, 0o600); err != nil {
					return fmt.Errorf("unable to stage secret %s: %w", secret.Name, err)
				}
			case secret.Required:
				return fmt.Errorf("missing required secret: %s", secret.Name)
			default:
				if err := os.WriteFile(dest, nil, 0o600); err != nil {
					return err
				}
			}
		}
	}

	for _, dep := range nd.Deps {
		info, statErr := os.Stat(dep.Source)
		if statErr != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("missing dependency artifact: %s", dep.Dependency)
		}
	}
	for _, context := range nd.Contexts {
		info, statErr := os.Stat(context.Dir)
		if statErr != nil || !info.IsDir() {
			return fmt.Errorf("missing dependency context: %s", context.Alias)
		}
	}

	contextPath := contextDir
	if nd.OverlayDir != "" {
		if info, statErr := os.Stat(nd.OverlayDir); statErr == nil && info.IsDir() {
			contextPath = nd.OverlayDir
		}
	}

	baseImage := nd.Node.BaseImage
	if nd.BaseImageArchive != "" {
		info, statErr := os.Stat(nd.BaseImageArchive)
		if statErr != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("missing base image artifact: %s", nd.BaseImageArchive)
		}
		if err := e.podman(ctx, io.Discard, e.errOut(), "load", "-i", nd.BaseImageArchive); err != nil {
			return fmt.Errorf("load base image: %w", err)
		}
		baseImage = nd.BaseImageTag
	}

	args := []string{"build", "--platform", nd.Node.BuildPlatform, "--build-arg", "BASE_IMAGE=" + baseImage}
	argNames := make([]string, 0, len(nd.Node.Args))
	for name := range nd.Node.Args {
		if name == "BASE_IMAGE" {
			continue
		}
		argNames = append(argNames, name)
	}
	sort.Strings(argNames)
	for _, name := range argNames {
		args = append(args, "--build-arg", name+"="+nd.Node.Args[name])
	}
	for _, context := range nd.Contexts {
		args = append(args, "--build-context", context.Alias+"="+context.Dir)
	}
	if len(nd.Secrets) > 0 {
		args = append(args, "--build-context", "klepkg_secrets="+secretContext)
	}
	if nd.Node.OutputType == model.OutputTypeImage {
		args = append(args, "-t", nd.ImageTag, "-f", nd.Containerfile, contextPath)
	} else {
		args = append(args, "--output", "type=local,dest="+exportDir, "-f", nd.Containerfile, contextPath)
	}
	if nd.Node.OutputType == model.OutputTypeImage && len(nd.Secrets) > 0 {
		e.logger().AlwaysWarnf("image package %s target %s build environment %s uses build secrets; klepkg cannot verify that the published OCI archive does not contain secret material",
			nd.Node.LocalName, nd.Node.Target, nd.Node.BuildEnvironment)
	}
	if nd.Node.OutputType == model.OutputTypeImage {
		imageTag = nd.ImageTag
	}
	e.logger().Debugf("node %s: podman %s", nd.Node.ID, strings.Join(args, " "))
	if err := e.podman(ctx, e.out(), e.errOut(), args...); err != nil {
		return fmt.Errorf("podman build failed: %w", err)
	}
	if nd.Node.OutputType == model.OutputTypeImage {
		if err := e.podman(ctx, io.Discard, e.errOut(), "save", "--quiet", "--format", "oci-archive", "-o", filepath.Join(tmp, "image.tar"), nd.ImageTag); err != nil {
			return fmt.Errorf("podman save failed: %w", err)
		}
		e.podmanQuiet(context.Background(), "image", "rm", nd.ImageTag)
		imageTag = ""
	}

	if nd.Node.OutputType == model.OutputTypeImage && len(nd.Artifacts) != 1 {
		return fmt.Errorf("image output type requires exactly one artifact")
	}
	stampFiles := map[string]string{}
	manifestArtifacts := make([]manifestArtifact, 0, len(nd.Artifacts))
	for _, artifact := range nd.Artifacts {
		var src string
		var mode os.FileMode
		switch artifact.Mode {
		case model.OutputModeImage:
			if nd.Node.OutputType != model.OutputTypeImage {
				return fmt.Errorf("image artifact requires output_type image")
			}
			src = filepath.Join(tmp, "image.tar")
			info, statErr := os.Stat(src)
			if statErr != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("missing declared image output: %s", artifact.Name)
			}
			mode = info.Mode().Perm()
		case model.OutputModeRaw:
			if nd.Node.OutputType == model.OutputTypeImage {
				return fmt.Errorf("image output type only accepts image artifacts")
			}
			rel := strings.TrimPrefix(filepath.FromSlash(artifact.Path), string(filepath.Separator))
			src = filepath.Join(exportDir, rel)
			info, statErr := os.Stat(src)
			if statErr != nil {
				return fmt.Errorf("missing declared output: %s", artifact.Name)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("declared output is not a file: %s", artifact.Name)
			}
			mode = info.Mode().Perm()
		default:
			return fmt.Errorf("unsupported artifact mode: %s", artifact.Mode)
		}
		dest := filepath.Join(pubTmp, filepath.FromSlash(artifact.PublishedRel))
		if err := copyFile(src, dest, mode); err != nil {
			return err
		}
		sum, err := hashFile(dest)
		if err != nil {
			return err
		}
		stampFiles[artifact.PublishedRel] = sum
		manifestArtifacts = append(manifestArtifacts, manifestArtifact{
			Name:   artifact.Name,
			Mode:   artifact.Mode,
			File:   artifact.PublishedRel,
			Tag:    artifact.ImageTag,
			SHA256: sum,
		})
	}

	manifestDeps := make([]manifestDependency, 0, len(nd.Deps))
	for _, dep := range nd.Deps {
		depNode := prepared.Plan.Nodes[dep.Ref.NodeID]
		if depNode == nil {
			return fmt.Errorf("dependency node %q disappeared", dep.Ref.NodeID)
		}
		sum, err := hashFile(dep.Source)
		if err != nil {
			return fmt.Errorf("hash dependency %s: %w", dep.Dependency, err)
		}
		manifestDeps = append(manifestDeps, manifestDependency{
			Dependency: dep.Dependency,
			Node:       dep.Ref.NodeID,
			Repository: dep.Ref.Repository,
			Package:    dep.Ref.Package,
			LocalName:  depNode.LocalName,
			Artifact:   dep.Ref.Artifact,
			Mode:       dep.Mode,
			File:       dep.PublishedRel,
			SHA256:     sum,
		})
	}

	manifest := packageManifest{
		Schema:           1,
		Package:          nd.Node.LocalName,
		Version:          nd.Node.PackageVersion,
		Revision:         nd.Node.PackageRevision,
		Target:           nd.Node.Target,
		ArtifactPlatform: nd.Node.Target,
		BuildPlatform:    nd.Node.BuildPlatform,
		BuildEnvironment: nd.Node.BuildEnvironment,
		Repository:       nd.Node.Repository,
		SourcePackage:    nd.Node.Package,
		Artifacts:        manifestArtifacts,
		Dependencies:     manifestDeps,
	}
	manifestData, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	manifestData = append(manifestData, '\n')
	manifestPath := filepath.Join(pubTmp, "manifest.json")
	if err := os.WriteFile(manifestPath, manifestData, 0o644); err != nil {
		return err
	}
	manifestSum, err := hashFile(manifestPath)
	if err != nil {
		return err
	}
	stampFiles["manifest.json"] = manifestSum

	stampPath := filepath.Join(tmp, "stamp.new")
	if err := writeStamp(stampPath, key, stampFiles); err != nil {
		return err
	}

	if err := os.RemoveAll(pubOld); err != nil {
		return err
	}
	if _, statErr := os.Stat(nd.Pub); statErr == nil {
		if err := os.Rename(nd.Pub, pubOld); err != nil {
			return err
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	if err := os.Rename(pubTmp, nd.Pub); err != nil {
		if _, oldErr := os.Stat(pubOld); oldErr == nil {
			_ = os.Rename(pubOld, nd.Pub)
		}
		return err
	}
	if err := os.RemoveAll(pubOld); err != nil {
		return err
	}
	if err := os.Rename(stampPath, nd.Stamp); err != nil {
		return err
	}
	success = true
	return nil
}

type packageManifest struct {
	Schema           int                  `json:"schema"`
	Package          string               `json:"package"`
	Version          string               `json:"version"`
	Revision         string               `json:"revision"`
	Target           string               `json:"target"`
	ArtifactPlatform string               `json:"artifact_platform"`
	BuildPlatform    string               `json:"build_platform"`
	BuildEnvironment string               `json:"build_environment"`
	Repository       string               `json:"repository"`
	SourcePackage    string               `json:"source_package"`
	Artifacts        []manifestArtifact   `json:"artifacts"`
	Dependencies     []manifestDependency `json:"dependencies"`
}

type manifestArtifact struct {
	Name   string `json:"name"`
	Mode   string `json:"mode"`
	File   string `json:"file"`
	Tag    string `json:"tag,omitempty"`
	SHA256 string `json:"sha256"`
}

type manifestDependency struct {
	Dependency string `json:"dependency"`
	Node       string `json:"node"`
	Repository string `json:"repository"`
	Package    string `json:"package"`
	LocalName  string `json:"local_name"`
	Artifact   string `json:"artifact"`
	Mode       string `json:"mode"`
	File       string `json:"file"`
	SHA256     string `json:"sha256"`
}

func (e Executor) podman(ctx context.Context, stdout, stderr io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "podman", args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("exit status %d", exitErr.ExitCode())
		}
		return err
	}
	return nil
}

func (e Executor) podmanQuiet(ctx context.Context, args ...string) {
	cmd := exec.CommandContext(ctx, "podman", args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	_ = cmd.Run()
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, mode)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".klepkg-*")
	if err != nil {
		return err
	}
	tmpName := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(f, bytes.NewReader(data)); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(p)
}

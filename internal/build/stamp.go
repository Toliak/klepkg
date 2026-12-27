package build

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const stampSchema = 2

type stampFile struct {
	Key   string
	Files map[string]string
}

type keyMaterial struct {
	KeySchema        int             `json:"key_schema"`
	Package          string          `json:"package"`
	Repository       string          `json:"repository"`
	SourcePackage    string          `json:"source_package"`
	Version          string          `json:"version"`
	Revision         string          `json:"revision"`
	Target           string          `json:"target"`
	BuildEnvironment string          `json:"build_environment"`
	BuildPlatform    string          `json:"build_platform"`
	ArtifactPlatform string          `json:"artifact_platform"`
	OutputType       string          `json:"output_type"`
	BaseImage        string          `json:"base_image"`
	Args             []string        `json:"args"`
	Secrets          []keySecret     `json:"secrets"`
	Artifacts        []keyArtifact   `json:"artifacts"`
	Contexts         []string        `json:"contexts"`
	Dependencies     []keyDependency `json:"dependencies"`
	Files            []keyFile       `json:"files"`
}

type keySecret struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	SHA256   string `json:"sha256"`
}

type keyArtifact struct {
	Name         string `json:"name"`
	Mode         string `json:"mode"`
	Path         string `json:"path"`
	PublishedRel string `json:"published_rel"`
}

type keyDependency struct {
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

type keyFile struct {
	Label string `json:"label"`
	State string `json:"state"`
}

func computeNodeKey(prepared *preparedPlan, nd *nodeData) (string, error) {
	node := nd.Node
	material := keyMaterial{
		KeySchema:        stampSchema,
		Package:          node.LocalName,
		Repository:       node.Repository,
		SourcePackage:    node.Package,
		Version:          node.PackageVersion,
		Revision:         node.PackageRevision,
		Target:           node.Target,
		BuildEnvironment: node.BuildEnvironment,
		BuildPlatform:    node.BuildPlatform,
		ArtifactPlatform: node.Target,
		OutputType:       node.OutputType,
	}
	if nd.BaseImageArchive != "" {
		baseKey := ""
		if nd.BaseImageKeyFile != "" {
			if st, err := readStamp(nd.BaseImageKeyFile); err == nil {
				baseKey = st.Key
			}
		}
		if baseKey != "" {
			material.BaseImage = "package-key:" + baseKey
		} else {
			material.BaseImage = "package-key-missing"
		}
	} else {
		material.BaseImage = "reference:" + node.BaseImage
	}

	argNames := make([]string, 0, len(node.Args))
	for name := range node.Args {
		if name == "BASE_IMAGE" {
			continue
		}
		argNames = append(argNames, name)
	}
	sort.Strings(argNames)
	for _, name := range argNames {
		material.Args = append(material.Args, name+"="+node.Args[name])
	}

	for _, secret := range nd.Secrets {
		digest := "missing"
		if info, err := os.Stat(secret.Path); err == nil && info.Mode().IsRegular() {
			if sum, err := hashFile(secret.Path); err == nil {
				digest = sum
			}
		}
		material.Secrets = append(material.Secrets, keySecret{
			Name:     secret.Name,
			Required: secret.Required,
			SHA256:   digest,
		})
	}

	for _, artifact := range nd.Artifacts {
		material.Artifacts = append(material.Artifacts, keyArtifact{
			Name:         artifact.Name,
			Mode:         artifact.Mode,
			Path:         artifact.Path,
			PublishedRel: artifact.PublishedRel,
		})
	}

	for _, context := range nd.Contexts {
		material.Contexts = append(material.Contexts, context.Alias)
	}

	for _, dep := range nd.Deps {
		depNode := prepared.Plan.Nodes[dep.Ref.NodeID]
		if depNode == nil {
			return "", fmt.Errorf("dependency node %q disappeared", dep.Ref.NodeID)
		}
		digest := "missing"
		if info, err := os.Stat(dep.Source); err == nil && info.Mode().IsRegular() {
			if sum, err := hashFile(dep.Source); err == nil {
				digest = sum
			}
		}
		material.Dependencies = append(material.Dependencies, keyDependency{
			Dependency: dep.Dependency,
			Node:       dep.Ref.NodeID,
			Repository: dep.Ref.Repository,
			Package:    dep.Ref.Package,
			LocalName:  depNode.LocalName,
			Artifact:   dep.Ref.Artifact,
			Mode:       dep.Mode,
			File:       dep.PublishedRel,
			SHA256:     digest,
		})
	}

	for _, file := range nd.KeyFiles {
		material.Files = append(material.Files, keyFile{
			Label: file.Label,
			State: fileState(file.Path),
		})
	}
	sort.Slice(material.Files, func(i, j int) bool {
		if material.Files[i].Label != material.Files[j].Label {
			return material.Files[i].Label < material.Files[j].Label
		}
		return material.Files[i].State < material.Files[j].State
	})

	encoded, err := json.Marshal(material)
	if err != nil {
		return "", fmt.Errorf("encode build key: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func fileState(path string) string {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "missing"
		}
		return "unreadable"
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return "unreadable"
		}
		return "symlink:" + hashBytes([]byte(target))
	}
	if info.Mode().IsRegular() {
		sum, err := hashFile(path)
		if err != nil {
			return "unreadable"
		}
		return "file:" + fmt.Sprintf("%o", info.Mode().Perm()) + ":" + sum
	}
	return "special:" + fmt.Sprintf("%o", info.Mode().Perm())
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readStamp(path string) (*stampFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	if !scanner.Scan() || scanner.Text() != fmt.Sprintf("schema=%d", stampSchema) {
		return nil, fmt.Errorf("unsupported stamp schema")
	}
	if !scanner.Scan() || !strings.HasPrefix(scanner.Text(), "key=") {
		return nil, fmt.Errorf("missing stamp key")
	}
	st := &stampFile{
		Key:   strings.TrimPrefix(scanner.Text(), "key="),
		Files: map[string]string{},
	}
	for scanner.Scan() {
		if scanner.Text() != "file" {
			return nil, fmt.Errorf("malformed stamp file entry")
		}
		if !scanner.Scan() {
			return nil, fmt.Errorf("missing stamp file name")
		}
		name := scanner.Text()
		if !scanner.Scan() {
			return nil, fmt.Errorf("missing stamp file hash")
		}
		st.Files[name] = scanner.Text()
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return st, nil
}

func writeStamp(path, key string, files map[string]string) error {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	fmt.Fprintf(&b, "schema=%d\nkey=%s\n", stampSchema, key)
	for _, name := range names {
		fmt.Fprintf(&b, "file\n%s\n%s\n", name, files[name])
	}
	return writeFileAtomic(path, []byte(b.String()), 0o644)
}

func cachedResultMatches(nd *nodeData, key string) bool {
	st, err := readStamp(nd.Stamp)
	if err != nil || st.Key != key {
		return false
	}
	expected := make([]string, 0, len(nd.Artifacts)+1)
	for _, artifact := range nd.Artifacts {
		expected = append(expected, artifact.PublishedRel)
	}
	expected = append(expected, "manifest.json")
	for _, rel := range expected {
		want, ok := st.Files[rel]
		if !ok {
			return false
		}
		path := filepath.Join(nd.Pub, filepath.FromSlash(rel))
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		got, err := hashFile(path)
		if err != nil || got != want {
			return false
		}
	}
	return true
}

package loader

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/toliak/klepkg/internal/model"
)

var validNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidName reports whether s is a safe repository, package, target, output, or
// variable identifier. It rejects path separators and leading dots so names can
// never escape their intended directories.
func ValidName(s string) bool {
	return validNameRE.MatchString(s)
}

func resolveWithin(root, rel string) (string, error) {
	if rel == "" {
		return "", fmt.Errorf("empty path")
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q must be relative to the bundle root", rel)
	}
	clean := filepath.Clean(rel)
	if clean == "." {
		return "", fmt.Errorf("path %q resolves to the bundle root", rel)
	}
	full := filepath.Join(root, clean)
	r, err := filepath.Rel(root, full)
	if err != nil {
		return "", fmt.Errorf("path %q: %w", rel, err)
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes the bundle root", rel)
	}
	return full, nil
}

// SelectContainerfile returns the absolute Containerfile for a package/target.
// An exact target entry wins, then a family entry, then the common containerfile.
// The selected file must stay inside the package directory and must exist.
func SelectContainerfile(pkgDir string, info *model.PackageInfo, target, family string) (string, error) {
	rel := info.Containerfile
	if v, ok := info.Containerfiles[target]; ok && v != "" {
		rel = v
	} else if family != "" && family != target {
		if v, ok := info.Containerfiles[family]; ok && v != "" {
			rel = v
		}
	}
	if rel == "" {
		return "", fmt.Errorf("package %q: no Containerfile configured for target %q", info.Name, target)
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("package %q: Containerfile %q must be relative", info.Name, rel)
	}
	full := filepath.Join(pkgDir, filepath.Clean(rel))
	r, err := filepath.Rel(pkgDir, full)
	if err != nil {
		return "", fmt.Errorf("package %q: Containerfile %q: %w", info.Name, rel, err)
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("package %q: Containerfile %q escapes the package directory", info.Name, rel)
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", fmt.Errorf("package %q: Containerfile %q: %w", info.Name, rel, err)
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("package %q: Containerfile %q is not a regular file", info.Name, rel)
	}
	return full, nil
}

// Expand replaces ${NAME} references using values. Unknown or unterminated
// references are errors. Resolved values are never echoed in error messages.
func Expand(value string, values map[string]string) (string, error) {
	const maxDepth = 32
	for depth := 0; depth < maxDepth; depth++ {
		var b strings.Builder
		rest := value
		for {
			i := strings.Index(rest, "${")
			if i < 0 {
				b.WriteString(rest)
				break
			}
			j := strings.IndexByte(rest[i+2:], '}')
			if j < 0 {
				return "", fmt.Errorf("unterminated variable reference")
			}
			name := rest[i+2 : i+2+j]
			if name == "" {
				return "", fmt.Errorf("empty variable reference")
			}
			v, ok := values[name]
			if !ok {
				return "", fmt.Errorf("undefined variable %q", name)
			}
			b.WriteString(rest[:i])
			b.WriteString(v)
			rest = rest[i+2+j+1:]
		}
		value = b.String()
		if !strings.Contains(value, "${") {
			return value, nil
		}
	}
	return "", fmt.Errorf("variable references are nested too deeply")
}

func validateContainerPath(p string) error {
	if p == "" {
		return fmt.Errorf("empty path")
	}
	if !path.IsAbs(p) {
		return fmt.Errorf("path %q must be absolute", p)
	}
	if p == "/" {
		return fmt.Errorf("path %q is the container root", p)
	}
	if path.Clean(p) != p {
		return fmt.Errorf("path %q is not clean", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return fmt.Errorf("path %q must not contain ..", p)
		}
	}
	return nil
}

func validateFilename(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("invalid filename %q", name)
	}
	if strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("filename %q must be a plain basename", name)
	}
	return nil
}

func validateOutputs(infoPath string, outputs map[string]model.Output, outputType string) (map[string]model.Output, error) {
	if len(outputs) == 0 {
		return nil, fmt.Errorf("%s: at least one output is required", infoPath)
	}
	if outputType == model.OutputTypeImage && len(outputs) != 1 {
		return nil, fmt.Errorf("%s: image output type requires exactly one output", infoPath)
	}
	result := make(map[string]model.Output, len(outputs))
	for name, out := range outputs {
		if !ValidName(name) {
			return nil, fmt.Errorf("%s: invalid output name %q", infoPath, name)
		}
		mode := out.Mode
		if mode == "" {
			mode = model.OutputModeArchive
		}
		if outputType == model.OutputTypeImage {
			if mode != model.OutputModeImage {
				return nil, fmt.Errorf("%s: output %q: image output type requires mode %q", infoPath, name, model.OutputModeImage)
			}
			if out.Path != "" || out.Filename != "" {
				return nil, fmt.Errorf("%s: output %q: image outputs must not set path or filename", infoPath, name)
			}
			out.Mode = mode
			result[name] = out
			continue
		}
		if mode == model.OutputModeImage {
			return nil, fmt.Errorf("%s: output %q: mode %q requires output_type %q", infoPath, name, mode, model.OutputTypeImage)
		}
		if err := validateContainerPath(out.Path); err != nil {
			return nil, fmt.Errorf("%s: output %q: %w", infoPath, name, err)
		}
		switch mode {
		case model.OutputModeArchive:
		case model.OutputModeRaw:
			if out.Filename == "" {
				out.Filename = path.Base(out.Path)
			}
		default:
			return nil, fmt.Errorf("%s: output %q: invalid mode %q", infoPath, name, out.Mode)
		}
		if out.Filename != "" {
			if err := validateFilename(out.Filename); err != nil {
				return nil, fmt.Errorf("%s: output %q: %w", infoPath, name, err)
			}
		}
		out.Mode = mode
		result[name] = out
	}
	return result, nil
}

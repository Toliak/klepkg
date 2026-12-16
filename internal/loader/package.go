package loader

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/schema"
)

// LoadPackageInfo strictly loads and validates a package's INFO.yaml. The
// expected name is the package component of its canonical repository:package
// reference.
func LoadPackageInfo(dir, expectedName string) (*model.PackageInfo, error) {
	infoPath := filepath.Join(dir, "INFO.yaml")
	var info model.PackageInfo
	if err := schema.DecodeInfoFile(infoPath, &info); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(infoPath, info.Schema, "package INFO"); err != nil {
		return nil, err
	}
	if info.Name != expectedName {
		return nil, fmt.Errorf("%s: package name %q does not match expected %q", infoPath, info.Name, expectedName)
	}
	if err := validateContainerfileSelectors(dir, &info); err != nil {
		return nil, fmt.Errorf("%s: %w", infoPath, err)
	}
	outputType := info.OutputType
	if outputType == "" {
		outputType = model.OutputTypeRootfs
	}
	outputs, err := validateOutputs(infoPath, info.Outputs, outputType, info.Name)
	if err != nil {
		return nil, err
	}
	info.OutputType = outputType
	info.Outputs = outputs
	return &info, nil
}

// LoadArgFile loads an optional ARG.yaml. A missing file yields (nil, nil).
// BASE_IMAGE is reserved for the target and may not be declared by a package.
func LoadArgFile(dir string) (*model.ArgFile, error) {
	argPath := filepath.Join(dir, "ARG.yaml")
	data, err := os.ReadFile(argPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", argPath, err)
	}
	var af model.ArgFile
	if err := schema.Decode(argPath, data, &af); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(argPath, af.Schema, "ARG"); err != nil {
		return nil, err
	}
	if _, reserved := af.Args["BASE_IMAGE"]; reserved {
		return nil, fmt.Errorf("%s: BASE_IMAGE is reserved and must not be declared", argPath)
	}
	for name := range af.Args {
		if strings.HasPrefix(name, "KLEPKG_") {
			return nil, fmt.Errorf("%s: ARG name %q uses reserved KLEPKG_ prefix", argPath, name)
		}
	}
	normalized := make(map[string]model.ArgSpec, len(af.Args))
	for name, spec := range af.Args {
		checked, err := validateArgSpec(argPath, name, spec)
		if err != nil {
			return nil, err
		}
		normalized[name] = checked
	}
	af.Args = normalized
	return &af, nil
}

package loader

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/schema"
)

// LoadPackageInfo strictly loads and validates a package's INFO.yaml. The
// expected name is the package component of its canonical repository:package
// reference.
func LoadPackageInfo(dir, expectedName string) (*model.PackageInfo, error) {
	infoPath := filepath.Join(dir, "INFO.yaml")
	var info model.PackageInfo
	if err := schema.DecodeFile(infoPath, &info); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(infoPath, info.Schema, "package INFO"); err != nil {
		return nil, err
	}
	if info.Name == "" {
		return nil, fmt.Errorf("%s: missing required field name", infoPath)
	}
	if !ValidName(info.Name) {
		return nil, fmt.Errorf("%s: invalid package name %q", infoPath, info.Name)
	}
	if info.Name != expectedName {
		return nil, fmt.Errorf("%s: package name %q does not match expected %q", infoPath, info.Name, expectedName)
	}
	if info.Version == "" {
		return nil, fmt.Errorf("%s: missing required field version", infoPath)
	}
	outputs, err := validateOutputs(infoPath, info.Outputs)
	if err != nil {
		return nil, err
	}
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
		if !ValidName(name) {
			return nil, fmt.Errorf("%s: invalid ARG name %q", argPath, name)
		}
	}
	return &af, nil
}

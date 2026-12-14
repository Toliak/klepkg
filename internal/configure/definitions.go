package configure

import (
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/schema"
)

const (
	typeString = "string"
	typeSecret = "secret"
	typeBool   = "bool"
	typePath   = "path"
	typeEnum   = "enum"
)

type definitions struct {
	path      string
	variables []model.Variable
	byName    map[string]model.Variable
	regexes   map[string]*regexp.Regexp
}

func configurePath(root string) string {
	return filepath.Join(root, "configure.yaml")
}

func loadDefinitions(root string) (*definitions, error) {
	path := configurePath(root)

	var file model.ConfigureFile
	if err := schema.DecodeFile(path, &file); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(path, file.Schema, "configure"); err != nil {
		return nil, err
	}

	defs := &definitions{
		path:    path,
		byName:  make(map[string]model.Variable, len(file.Variables)),
		regexes: make(map[string]*regexp.Regexp),
	}
	for _, variable := range file.Variables {
		if err := validateDefinition(path, defs, variable); err != nil {
			return nil, err
		}
		defs.variables = append(defs.variables, variable)
		defs.byName[variable.Name] = variable
		if variable.Validation != "" {
			re, err := regexp.Compile(variable.Validation)
			if err != nil {
				return nil, fmt.Errorf("%s: variable %q: invalid validation regex: %w", path, variable.Name, err)
			}
			defs.regexes[variable.Name] = re
		}
	}
	return defs, nil
}

func validateDefinition(path string, defs *definitions, variable model.Variable) error {
	if variable.Name == "" {
		return fmt.Errorf("%s: variable has an empty name", path)
	}
	if _, exists := defs.byName[variable.Name]; exists {
		return fmt.Errorf("%s: duplicate variable %q", path, variable.Name)
	}

	switch variable.Type {
	case typeString, typeSecret, typeBool, typePath:
	case typeEnum:
		if len(variable.Enum) == 0 {
			return fmt.Errorf("%s: variable %q: type enum requires a non-empty enum list", path, variable.Name)
		}
	default:
		return fmt.Errorf("%s: variable %q: unsupported type %q", path, variable.Name, variable.Type)
	}

	if variable.Validation != "" {
		if _, err := regexp.Compile(variable.Validation); err != nil {
			return fmt.Errorf("%s: variable %q: invalid validation regex: %w", path, variable.Name, err)
		}
	}
	return nil
}

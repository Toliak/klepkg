package configure

import (
	"path/filepath"
	"regexp"

	"github.com/toliak/klepkg/internal/loader"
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

func loadDefinitions(root string) (*definitions, error) {
	bundlePath := filepath.Join(root, loader.BundleFileName)

	decl, err := loader.LoadDeclarative(root)
	if err != nil {
		return nil, err
	}

	regexes, err := schema.ValidateVariables(decl.Config.Variables, bundlePath)
	if err != nil {
		return nil, err
	}

	defs := &definitions{
		path:      bundlePath,
		variables: decl.Config.Variables,
		byName:    make(map[string]model.Variable, len(decl.Config.Variables)),
		regexes:   regexes,
	}
	for _, variable := range decl.Config.Variables {
		defs.byName[variable.Name] = variable
	}
	return defs, nil
}

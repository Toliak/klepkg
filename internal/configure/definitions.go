package configure

import (
	"path/filepath"

	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/model"
)

type definitions struct {
	path      string
	variables []model.Variable
	byID      map[string]model.Variable
	inherited map[string]string
}

func loadDefinitions(root string) (*definitions, error) {
	root = filepath.Clean(root)
	b, err := loader.Load(root)
	if err != nil {
		return nil, err
	}
	variables, err := b.LoadVariableDefinitions()
	if err != nil {
		return nil, err
	}
	inherited := map[string]string{}
	if b.Composition != nil {
		for key, value := range b.Composition.InheritedDefaults {
			inherited[key] = value
		}
	}
	defs := &definitions{
		path:      filepath.Join(root, loader.BundleConfigFileName),
		variables: variables,
		byID:      make(map[string]model.Variable, len(variables)),
		inherited: inherited,
	}
	for _, variable := range variables {
		defs.byID[variable.ID] = variable
	}
	return defs, nil
}

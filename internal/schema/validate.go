package schema

import (
	"fmt"
	"regexp"

	"github.com/toliak/klepkg/internal/model"
)

const (
	typeString = "string"
	typeSecret = "secret"
	typeBool   = "bool"
	typePath   = "path"
	typeEnum   = "enum"
)

// ValidateVariables validates variable definitions and returns compiled
// validation regexes keyed by variable name.
func ValidateVariables(variables []model.Variable, label string) (map[string]*regexp.Regexp, error) {
	regexes := make(map[string]*regexp.Regexp, len(variables))
	for _, variable := range variables {
		re, err := ValidateVariable(variable, label)
		if err != nil {
			return nil, err
		}
		regexes[variable.Name] = re
	}
	return regexes, nil
}

// ValidateVariable validates a single variable definition and returns its
// compiled validation regex (nil when unset).
func ValidateVariable(variable model.Variable, label string) (*regexp.Regexp, error) {
	if variable.Name == "" {
		return nil, fmt.Errorf("%s: variable has an empty name", label)
	}

	if err := validateVariableType(variable, label); err != nil {
		return nil, err
	}

	if variable.Validation == "" {
		return nil, nil
	}
	re, err := regexp.Compile(variable.Validation)
	if err != nil {
		return nil, fmt.Errorf("%s: variable %q: invalid validation regex: %w", label, variable.Name, err)
	}
	return re, nil
}

func validateVariableType(variable model.Variable, label string) error {
	switch variable.Type {
	case typeString, typeSecret, typeBool, typePath:
	case typeEnum:
		if len(variable.Enum) == 0 {
			return fmt.Errorf("%s: variable %q: type enum requires a non-empty enum list", label, variable.Name)
		}
	default:
		return fmt.Errorf("%s: variable %q: unsupported type %q", label, variable.Name, variable.Type)
	}
	return nil
}

// ValidateVariableNames rejects duplicate variable names.
func ValidateVariableNames(variables []model.Variable) error {
	seen := map[string]bool{}
	for _, v := range variables {
		if seen[v.Name] {
			return fmt.Errorf("duplicate variable %q", v.Name)
		}
		seen[v.Name] = true
	}
	return nil
}

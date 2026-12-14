package configure

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/schema"
)

func bundleDir(root string) string {
	return filepath.Join(root, ".bundle")
}

func configPath(root string) string {
	return filepath.Join(bundleDir(root), "config.yaml")
}

func secretsPath(root string) string {
	return filepath.Join(bundleDir(root), "config.secrets")
}

func loadConfigValues(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]string{}, nil
	}

	var file model.ConfigFile
	if err := schema.Decode(path, data, &file); err != nil {
		return nil, err
	}
	if err := schema.RequireVersion(path, file.Schema, "config"); err != nil {
		return nil, err
	}
	if file.Values == nil {
		return map[string]string{}, nil
	}
	return file.Values, nil
}

func loadAnswers(path string, defs *definitions) (map[string]string, error) {
	answers := map[string]string{}
	if path == "" {
		return answers, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return answers, nil
	}

	var raw map[string]string
	if err := schema.Decode(path, data, &raw); err != nil {
		return nil, err
	}
	for name := range raw {
		if _, ok := defs.byName[name]; !ok {
			return nil, fmt.Errorf("%s: unknown variable %q", path, name)
		}
		answers[name] = raw[name]
	}
	return answers, nil
}

func envValue(name string) (string, bool) {
	if value, ok := os.LookupEnv("KLEPKG_" + name); ok && value != "" {
		return value, true
	}
	if value, ok := os.LookupEnv(name); ok && value != "" {
		return value, true
	}
	return "", false
}

func currentValue(variable model.Variable, existing, existingSecrets, answers map[string]string) string {
	if value, ok := existing[variable.Name]; ok {
		return value
	}
	if value, ok := existingSecrets[variable.Name]; ok {
		return value
	}
	if value, ok := answers[variable.Name]; ok {
		return value
	}
	if value, ok := envValue(variable.Name); ok {
		return value
	}
	return variable.Default
}

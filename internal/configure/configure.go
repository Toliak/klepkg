package configure

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/model"
)

type Options struct {
	Root      string
	Defaults  bool
	Answers   string
	Input     io.Reader
	Output    io.Writer
	ErrOutput io.Writer
}

func Run(opts Options) error {
	if opts.Root == "" {
		return fmt.Errorf("configure: root directory is required")
	}

	defs, err := loadDefinitions(opts.Root)
	if err != nil {
		return err
	}

	existing, err := loader.LoadValuesFile(configPath(opts.Root), false)
	if err != nil {
		return err
	}
	existingSecrets, err := loader.LoadValuesFile(secretsPath(opts.Root), true)
	if err != nil {
		return err
	}
	answers, err := loadAnswers(opts.Answers, defs)
	if err != nil {
		return err
	}

	input := opts.Input
	if input == nil {
		input = os.Stdin
	}
	output := opts.Output
	if output == nil {
		output = os.Stdout
	}
	reader := bufio.NewReader(input)

	nonSecret := map[string]string{}
	for key, value := range existing {
		if !strings.Contains(key, "/") {
			nonSecret[key] = value
			continue
		}
		if _, ok := defs.byID[key]; !ok {
			return fmt.Errorf("%s: unknown variable %q", configPath(opts.Root), key)
		}
		nonSecret[key] = value
	}
	secrets := map[string]string{}

	for _, variable := range defs.variables {
		existingValue, hasExisting := existing[variable.ID]
		if hasExisting && isExpression(existingValue) {
			if variable.Type == loader.VarTypeSecret {
				return fmt.Errorf("%s: variable %q is secret and must not be stored in bundle-config.yaml", configPath(opts.Root), variable.ID)
			}
			continue
		}
		if !hasExisting {
			if inheritedValue, ok := defs.inherited[variable.ID]; ok && isExpression(inheritedValue) {
				continue
			}
		}

		current, source := currentValue(variable, existing, existingSecrets, answers, defs.inherited)
		value := current
		entered := false
		if !opts.Defaults {
			value, entered, err = prompt(reader, output, variable, current)
			if err != nil {
				return err
			}
			if entered && value != "" {
				source = "interactive"
			}
		}

		if value != "" {
			value, err = loader.NormalizeVariableValue(variable, value, variable.SourcePath)
			if err != nil {
				return err
			}
		}
		if value == "" {
			if variable.Required {
				return fmt.Errorf("%s: variable %q is required but has no value", variable.SourcePath, variable.ID)
			}
			if hasExisting && variable.Type != loader.VarTypeSecret {
				delete(nonSecret, variable.ID)
			}
			continue
		}

		if variable.Type == loader.VarTypeSecret {
			secrets[variable.ID] = value
			continue
		}

		if hasExisting || source == "interactive" || source == "answers" || source == "env" {
			nonSecret[variable.ID] = value
		} else {
			delete(nonSecret, variable.ID)
		}
	}

	configFile := configPath(opts.Root)
	secretFile := secretsPath(opts.Root)
	effective := map[string]string{}
	for key, value := range defs.inherited {
		effective[key] = value
	}
	for key, value := range nonSecret {
		effective[key] = value
	}
	if _, err := loader.ResolveConfiguration(defs.variables, effective, secrets, configFile, secretFile); err != nil {
		return err
	}

	if err := writeConfig(configFile, nonSecret, 0o644); err != nil {
		return err
	}
	if len(secrets) > 0 {
		if err := writeConfig(secretFile, secrets, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func LoadValues(root string) (map[string]string, error) {
	nonSecret, err := loader.LoadValuesFile(configPath(root), false)
	if err != nil {
		return nil, err
	}
	secrets, err := loader.LoadValuesFile(secretsPath(root), true)
	if err != nil {
		return nil, err
	}

	merged := make(map[string]string, len(nonSecret)+len(secrets))
	for name, value := range nonSecret {
		merged[name] = value
	}
	for name, value := range secrets {
		merged[name] = value
	}
	return merged, nil
}

func prompt(reader *bufio.Reader, output io.Writer, variable model.Variable, current string) (string, bool, error) {
	label := variable.Prompt
	if label == "" {
		label = variable.ID
	}
	if len(variable.Choices) > 0 && variable.Type != loader.VarTypeSecret {
		for _, choice := range variable.Choices {
			fmt.Fprintf(output, "  %s - %s\n", choice.Name, choice.Value)
		}
	}

	if variable.Type == loader.VarTypeSecret {
		if current != "" {
			fmt.Fprintf(output, "%s [set]: ", label)
		} else {
			fmt.Fprintf(output, "%s: ", label)
		}
	} else if current != "" {
		fmt.Fprintf(output, "%s [%s]: ", label, current)
	} else {
		fmt.Fprintf(output, "%s: ", label)
	}

	line, err := readLine(reader)
	if err != nil && err != io.EOF {
		return "", false, err
	}
	if line == "" {
		return current, false, nil
	}
	return line, true, nil
}

func readLine(reader *bufio.Reader) (string, error) {
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), err
}

func writeConfig(path string, values map[string]string, mode os.FileMode) error {
	if values == nil {
		values = map[string]string{}
	}
	data, err := yaml.Marshal(model.ConfigFile{Schema: model.SchemaVersion, Values: values})
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	return writeFileAtomic(path, data, mode)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		if info, statErr := os.Stat(path); statErr == nil && info.Mode().Perm() != mode {
			if err := os.Chmod(path, mode); err != nil {
				return fmt.Errorf("set permissions on %s: %w", path, err)
			}
		}
		return nil
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary file for %s: %w", path, err)
	}
	tmpName := tmp.Name()
	discard := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	if err := tmp.Chmod(mode); err != nil {
		discard()
		return fmt.Errorf("set permissions on %s: %w", path, err)
	}
	if _, err := tmp.Write(data); err != nil {
		discard()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close %s: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

package configure

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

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

	existing, err := loadConfigValues(configPath(opts.Root))
	if err != nil {
		return err
	}
	existingSecrets, err := loadConfigValues(secretsPath(opts.Root))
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
	secrets := map[string]string{}

	for _, variable := range defs.variables {
		current := currentValue(variable, existing, existingSecrets, answers)
		value := current
		if !opts.Defaults {
			value, err = prompt(reader, output, variable, current)
			if err != nil {
				return err
			}
		}

		if value == "" {
			if variable.Required {
				return fmt.Errorf("%s: variable %q is required but has no value", defs.path, variable.Name)
			}
			continue
		}
		if err := validateValue(defs.path, variable, defs.regexes[variable.Name], value); err != nil {
			return err
		}

		if variable.Type == typeSecret {
			secrets[variable.Name] = value
		} else {
			nonSecret[variable.Name] = value
		}
	}

	if err := writeConfig(configPath(opts.Root), nonSecret, 0o644); err != nil {
		return err
	}
	if len(secrets) > 0 {
		if err := writeConfig(secretsPath(opts.Root), secrets, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func LoadValues(root string) (map[string]string, error) {
	nonSecret, err := loadConfigValues(configPath(root))
	if err != nil {
		return nil, err
	}
	secrets, err := loadConfigValues(secretsPath(root))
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

func prompt(reader *bufio.Reader, output io.Writer, variable model.Variable, current string) (string, error) {
	label := variable.Prompt
	if label == "" {
		label = variable.Name
	}

	if variable.Type == typeSecret {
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
		return "", err
	}
	if line == "" {
		return current, nil
	}
	return line, nil
}

func readLine(reader *bufio.Reader) (string, error) {
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), err
}

func validateValue(path string, variable model.Variable, re *regexp.Regexp, value string) error {
	switch variable.Type {
	case typeBool:
		if _, err := strconv.ParseBool(value); err != nil {
			return fmt.Errorf("%s: variable %q: invalid bool value %q", path, variable.Name, value)
		}
	case typeEnum:
		listed := false
		for _, allowed := range variable.Enum {
			if allowed == value {
				listed = true
				break
			}
		}
		if !listed {
			return fmt.Errorf("%s: variable %q: value %q is not one of %s", path, variable.Name, value, strings.Join(variable.Enum, ", "))
		}
	}

	if re != nil && !re.MatchString(value) {
		if variable.Type == typeSecret {
			return fmt.Errorf("%s: variable %q: value does not match the required validation", path, variable.Name)
		}
		return fmt.Errorf("%s: variable %q: value does not match validation %q", path, variable.Name, variable.Validation)
	}
	return nil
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

package configure

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/toliak/klepkg/internal/layout"
	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/secretstore"
)

type Options struct {
	Context   context.Context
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
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	defs, err := loadDefinitions(opts.Root)
	if err != nil {
		return err
	}

	existing, err := loader.LoadValuesFile(configPath(opts.Root))
	if err != nil {
		return err
	}
	existingSecrets, err := loader.LoadSecretValues(opts.Root)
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
	inputFile, inputIsFile := input.(*os.File)
	outputFile, outputIsFile := output.(*os.File)
	interactive := inputIsFile && outputIsFile && isTerminal(inputFile.Fd()) && isTerminal(outputFile.Fd())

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
		if err := ctx.Err(); err != nil {
			return err
		}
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
			value, entered, err = prompt(ctx, reader, inputFile, output, outputFile, interactive, variable, current)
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

	if err := ctx.Err(); err != nil {
		return err
	}
	configFile := configPath(opts.Root)
	secretDir := secretsDir(opts.Root)
	effective := map[string]string{}
	for key, value := range defs.inherited {
		effective[key] = value
	}
	for key, value := range nonSecret {
		effective[key] = value
	}
	if _, err := loader.ResolveConfiguration(defs.variables, effective, secrets, configFile, secretDir); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := writeConfig(configFile, nonSecret, 0o644); err != nil {
		return err
	}
	if err := writeSecrets(opts.Root, secrets); err != nil {
		return err
	}
	return nil
}

func LoadValues(root string) (map[string]string, error) {
	nonSecret, err := loader.LoadValuesFile(configPath(root))
	if err != nil {
		return nil, err
	}
	secrets, err := loader.LoadSecretValues(root)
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

func prompt(ctx context.Context, reader *bufio.Reader, inputFile *os.File, output io.Writer, outputFile *os.File, interactive bool, variable model.Variable, current string) (string, bool, error) {
	label := variable.ID
	if variable.Prompt != "" {
		label += " — " + variable.Prompt
	}
	if len(variable.Choices) > 0 && variable.Type != loader.VarTypeSecret {
		for _, choice := range variable.Choices {
			fmt.Fprintf(output, "  %s - %s\n", choice.Name, choice.Value)
		}
	}

	var promptText string
	if variable.Type == loader.VarTypeSecret {
		if current != "" {
			promptText = fmt.Sprintf("%s [set]: ", label)
		} else {
			promptText = fmt.Sprintf("%s: ", label)
		}
	} else if current != "" {
		promptText = fmt.Sprintf("%s [%s]: ", label, current)
	} else {
		promptText = fmt.Sprintf("%s: ", label)
	}

	var line string
	var err error
	if interactive {
		line, err = readTerminalLine(ctx, inputFile, outputFile, promptText, variable.Type == loader.VarTypeSecret)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", false, err
		}
	} else {
		if _, err := io.WriteString(output, promptText); err != nil {
			return "", false, err
		}
		line, err = readLineContext(ctx, reader)
		if err != nil && err != io.EOF {
			return "", false, err
		}
	}
	if line == "" {
		return current, false, nil
	}
	return line, true, nil
}

func readLineContext(ctx context.Context, reader *bufio.Reader) (string, error) {
	type result struct {
		line string
		err  error
	}
	resultCh := make(chan result, 1)
	go func() {
		line, err := readLine(reader)
		resultCh <- result{line: line, err: err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case res := <-resultCh:
		return res.line, res.err
	}
}

func readLine(reader *bufio.Reader) (string, error) {
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), err
}

func writeSecrets(root string, values map[string]string) error {
	dir := secretsDir(root)
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !loader.ValidVariableRef(key) || !strings.Contains(key, "/") {
			return fmt.Errorf("invalid secret variable %q", key)
		}
		if err := secretstore.WriteFile(secretPath(root, key), []byte(values[key])); err != nil {
			return err
		}
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("inspect %s: %w", dir, err)
	}
	reserved := filepath.Join(dir, layout.GitSecretsDirName)
	var staleFiles []string
	var dirs []string
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == dir {
			return nil
		}
		if p == reserved {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if _, ok := values[filepath.ToSlash(rel)]; !ok {
			staleFiles = append(staleFiles, p)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("scan %s: %w", dir, err)
	}
	for _, p := range staleFiles {
		if err := os.Remove(p); err != nil {
			return fmt.Errorf("remove stale secret %s: %w", p, err)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, p := range dirs {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			if entries, readErr := os.ReadDir(p); readErr == nil && len(entries) == 0 {
				return fmt.Errorf("remove stale secret directory %s: %w", p, err)
			}
		}
	}
	if len(values) == 0 {
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("read %s: %w", dir, err)
		}
		if err == nil && len(entries) == 0 {
			if err := os.Remove(dir); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove %s: %w", dir, err)
			}
			return nil
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("set permissions on %s: %w", dir, err)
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

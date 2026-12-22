package configure

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/toliak/klepkg/internal/loader"
	"github.com/toliak/klepkg/internal/model"
	"github.com/toliak/klepkg/internal/schema"
)

func bundleDir(root string) string {
	return filepath.Join(root, loader.BundleStateDir)
}

func configPath(root string) string {
	return filepath.Join(root, loader.BundleConfigFileName)
}

func secretsDir(root string) string {
	return loader.SecretsDir(root)
}

func secretPath(root, id string) string {
	return filepath.Join(secretsDir(root), filepath.FromSlash(id))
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
	if len(strings.TrimSpace(string(data))) == 0 {
		return answers, nil
	}

	var raw map[string]string
	if err := schema.Decode(path, data, &raw); err != nil {
		return nil, err
	}
	for name := range raw {
		if _, ok := defs.byID[name]; !ok {
			return nil, fmt.Errorf("%s: unknown variable %q", path, name)
		}
		answers[name] = raw[name]
	}
	return answers, nil
}

func envKey(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 'a' + 'A')
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func envValue(variable model.Variable) (string, bool) {
	local, name, _ := strings.Cut(variable.ID, "/")
	candidates := []string{
		"KLEPKG_" + envKey(local) + "__" + envKey(name),
		"KLEPKG_" + envKey(name),
	}
	for _, key := range candidates {
		if value, ok := os.LookupEnv(key); ok && value != "" {
			return value, true
		}
	}
	return "", false
}

func currentValue(variable model.Variable, existing, existingSecrets, answers, inherited map[string]string) (string, string) {
	if value, ok := existing[variable.ID]; ok {
		return value, "existing"
	}
	if value, ok := existingSecrets[variable.ID]; ok {
		return value, "secret"
	}
	if value, ok := answers[variable.ID]; ok {
		return value, "answers"
	}
	if value, ok := envValue(variable); ok {
		return value, "env"
	}
	if value, ok := inherited[variable.ID]; ok {
		return value, "inherited"
	}
	return variable.Default, "default"
}

func isExpression(value string) bool {
	return strings.Contains(value, "${")
}

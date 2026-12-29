package credential

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/toliak/klepkg/internal/layout"
	"github.com/toliak/klepkg/internal/secretstore"
)

const (
	MethodToken = "token"
	MethodBasic = "basic"

	sourceFileName   = "source"
	methodFileName   = "method"
	usernameFileName = "username"
	secretFileName   = "secret"
)

type Credential struct {
	Method   string
	Username string
	Secret   string
}

func (c Credential) Validate() error {
	switch c.Method {
	case MethodToken, MethodBasic:
	default:
		return fmt.Errorf("unsupported git authentication method %q", c.Method)
	}
	if c.Username == "" {
		return errors.New("git authentication username is empty")
	}
	if c.Secret == "" {
		return errors.New("git authentication secret is empty")
	}
	return nil
}

func Key(source string) string {
	sum := sha256.Sum256([]byte(source))
	return fmt.Sprintf("%x", sum[:])
}

func Dir(root, source string) string {
	return filepath.Join(layout.GitSecretsDir(root), Key(source))
}

func checkBase(root string) error {
	base := layout.GitSecretsDir(root)
	info, err := os.Lstat(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect git credential store %s: %w", base, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; refusing to use it as a credential store", base)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s exists but is not a directory", base)
	}
	return nil
}

func Load(root, source string) (Credential, bool, error) {
	if err := checkBase(root); err != nil {
		return Credential{}, false, err
	}
	dir := Dir(root, source)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return Credential{}, false, nil
	}
	if err != nil {
		return Credential{}, false, fmt.Errorf("inspect git credential store %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return Credential{}, false, fmt.Errorf("%s is a symlink; refusing to use it as a credential store", dir)
	}
	if !info.IsDir() {
		return Credential{}, false, fmt.Errorf("%s exists but is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Credential{}, false, fmt.Errorf("read git credential store %s: %w", dir, err)
	}
	allowed := map[string]bool{
		sourceFileName:   true,
		methodFileName:   true,
		usernameFileName: true,
		secretFileName:   true,
	}
	for _, entry := range entries {
		if !allowed[entry.Name()] {
			return Credential{}, false, fmt.Errorf("%s: unexpected credential store entry %q", filepath.Join(dir, entry.Name()), entry.Name())
		}
		if !entry.Type().IsRegular() || entry.Type()&os.ModeSymlink != 0 {
			return Credential{}, false, fmt.Errorf("%s: credential store entry %q is not a regular file", filepath.Join(dir, entry.Name()), entry.Name())
		}
	}
	values := map[string]string{}
	for _, name := range []string{sourceFileName, methodFileName, usernameFileName, secretFileName} {
		p := filepath.Join(dir, name)
		content, err := os.ReadFile(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return Credential{}, false, fmt.Errorf("%s: git credential entry is incomplete", dir)
			}
			return Credential{}, false, fmt.Errorf("read %s: %w", p, err)
		}
		values[name] = string(content)
	}
	if values[sourceFileName] != source {
		return Credential{}, false, fmt.Errorf("%s: git credential source does not match %s", dir, source)
	}
	c := Credential{
		Method:   strings.TrimSpace(values[methodFileName]),
		Username: values[usernameFileName],
		Secret:   values[secretFileName],
	}
	if err := c.Validate(); err != nil {
		return Credential{}, false, fmt.Errorf("%s: %w", dir, err)
	}
	return c, true, nil
}

func Save(root, source string, c Credential) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if err := checkBase(root); err != nil {
		return err
	}
	dir := Dir(root, source)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create git credential store %s: %w", dir, err)
	}
	files := []struct {
		name string
		data string
	}{
		{sourceFileName, source},
		{methodFileName, c.Method},
		{usernameFileName, c.Username},
		{secretFileName, c.Secret},
	}
	for _, file := range files {
		if err := secretstore.WriteFile(filepath.Join(dir, file.name), []byte(file.data)); err != nil {
			return err
		}
	}
	return nil
}

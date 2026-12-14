package generate

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/toliak/klepkg/internal/model"
)

// Generate renders plan and writes it to path atomically. It creates the parent
// directory, writes through a temporary file in the same directory, and leaves
// an existing file untouched when the rendered bytes are unchanged.
func Generate(plan *model.Plan, path string) error {
	data, err := Render(plan)
	if err != nil {
		return err
	}

	existing, readErr := os.ReadFile(path)
	if readErr == nil && bytes.Equal(existing, data) {
		return nil
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("generate: create %s: %w", dir, err)
	}

	f, err := os.CreateTemp(dir, ".klepkg-makefile-*")
	if err != nil {
		return fmt.Errorf("generate: create temporary file: %w", err)
	}
	tmpName := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("generate: write %s: %w", tmpName, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("generate: sync %s: %w", tmpName, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("generate: close %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return fmt.Errorf("generate: chmod %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("generate: replace %s: %w", path, err)
	}
	cleanup = false
	return nil
}

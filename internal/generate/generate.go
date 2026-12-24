package generate

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/toliak/klepkg/internal/model"
)

// Generate renders the plan and writes the Makefile and its helper atomically.
// Existing files are left untouched when their rendered bytes are unchanged.
func Generate(plan *model.Plan, path string) error {
	makefile, err := Render(plan)
	if err != nil {
		return err
	}
	helper := RenderHelper(plan.BuildDir, plan.OutDir, plan.DistDir)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("generate: create %s: %w", dir, err)
	}
	helperPath := filepath.Join(dir, HelperFileName)
	if err := writeAtomic(helperPath, helper, 0o644); err != nil {
		return err
	}
	if err := writeAtomic(path, makefile, 0o644); err != nil {
		return err
	}
	return nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	existing, readErr := os.ReadFile(path)
	if readErr == nil && bytes.Equal(existing, data) {
		return nil
	}

	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".klepkg-*")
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
	if err := os.Chmod(tmpName, mode); err != nil {
		return fmt.Errorf("generate: chmod %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("generate: replace %s: %w", path, err)
	}
	cleanup = false
	return nil
}

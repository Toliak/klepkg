package schema

import (
	"bytes"
	"fmt"
	"io"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/toliak/klepkg/internal/model"
)

func DecodeFile(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := Decode(path, data, out); err != nil {
		return err
	}
	return nil
}

func Decode(path string, data []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	var trailing any
	err := dec.Decode(&trailing)
	if err == nil {
		return fmt.Errorf("parse %s: multiple YAML documents are not supported", path)
	}
	if err != io.EOF {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func RequireVersion(path string, version int, kind string) error {
	if version != model.SchemaVersion {
		return fmt.Errorf("%s: unsupported %s schema version %d (want %d)", path, kind, version, model.SchemaVersion)
	}
	return nil
}

package schema

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/toliak/klepkg/internal/model"
)

func validBundle() string {
	return `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: docker.io/library/debian:latest
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
variables: []
`
}

func TestValidateBundleAcceptsValidConfiguration(t *testing.T) {
	if err := ValidateBundle("bundle.yaml", []byte(validBundle())); err != nil {
		t.Fatalf("valid bundle rejected: %v", err)
	}
}

func TestValidateBundleRejectsInvalidSchema(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "unsupported version",
			body: strings.Replace(validBundle(), "schema: 1", "schema: 2", 1),
			want: []string{"bundle.yaml:1:9", "schema: value must be 1"},
		},
		{
			name: "unknown root field",
			body: validBundle() + "bogus: true\n",
			want: []string{`bundle.yaml:14:1`, `bogus: unknown field "bogus"`},
		},
		{
			name: "missing default target",
			body: `schema: 1
targets:
  debian:
    platform: linux/amd64
    base_image: img
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
`,
			want: []string{`missing required property "default_target"`},
		},
		{
			name: "invalid target name",
			body: `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: img
repositories:
  ../evil:
    type: local
    path: packages
    packages:
      - name: app
`,
			want: []string{`bundle.yaml:8:3`, `unknown field "../evil"`},
		},
		{
			name: "local repository with url",
			body: `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: img
repositories:
  local:
    type: local
    path: packages
    url: https://example.invalid/repo.git
    packages:
      - name: app
`,
			want: []string{`bundle.yaml:11:10`, `repositories.local.url`},
		},
		{
			name: "git repository with path",
			body: `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: img
repositories:
  remote:
    type: git
    url: https://example.invalid/repo.git
    path: packages
    packages:
      - name: app
`,
			want: []string{`bundle.yaml:11:11`, `repositories.remote.path`},
		},
		{
			name: "enum variable without enum",
			body: `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: img
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
variables:
  - name: MODE
    type: enum
`,
			want: []string{`bundle.yaml:14:5`, `variables[0]`, `missing required property "enum"`},
		},
		{
			name: "target with base_image and base",
			body: `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: img
    base:
      package: base
      output: image
      target: seed
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
`,
			want: []string{`targets.debian`},
		},
		{
			name: "target base missing output",
			body: `schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base:
      package: base
      target: seed
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
`,
			want: []string{`targets.debian.base`, `missing required property "output"`},
		},
		{
			name: "duplicate mapping key",
			body: `schema: 1
schema: 1
default_target: debian
targets:
  debian:
    platform: linux/amd64
    base_image: img
repositories:
  local:
    type: local
    path: packages
`,
			want: []string{`bundle.yaml:2:1`, `duplicate mapping key "schema"`},
		},
		{
			name: "multiple documents",
			body: validBundle() + "---\nschema: 1\n",
			want: []string{"bundle.yaml", "multiple YAML documents"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateBundle("bundle.yaml", []byte(tc.body))
			if err == nil {
				t.Fatal("expected validation error")
			}
			for _, part := range tc.want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not contain %q", err.Error(), part)
				}
			}
		})
	}
}

func TestBundleSchemaCoversModelFields(t *testing.T) {
	var doc struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Defs       map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(BundleSchemaJSON(), &doc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	cases := []struct {
		typ    reflect.Type
		schema map[string]json.RawMessage
	}{
		{reflect.TypeOf(model.Bundle{}), doc.Properties},
		{reflect.TypeOf(model.Target{}), doc.Defs["target"].Properties},
		{reflect.TypeOf(model.BaseRef{}), doc.Defs["baseSource"].Properties},
		{reflect.TypeOf(model.Repository{}), doc.Defs["repository"].Properties},
		{reflect.TypeOf(model.BundlePackage{}), doc.Defs["packageSelection"].Properties},
		{reflect.TypeOf(model.Variable{}), doc.Defs["variable"].Properties},
	}
	for _, tc := range cases {
		fields := map[string]bool{}
		for i := 0; i < tc.typ.NumField(); i++ {
			tag := tc.typ.Field(i).Tag.Get("yaml")
			name, _, _ := strings.Cut(tag, ",")
			if name == "" || name == "-" {
				t.Errorf("%s field %s has no yaml name", tc.typ, tc.typ.Field(i).Name)
				continue
			}
			fields[name] = true
			if _, ok := tc.schema[name]; !ok {
				t.Errorf("schema is missing %s.%s", tc.typ, name)
			}
		}
		for name := range tc.schema {
			if !fields[name] {
				t.Errorf("schema has field %s.%s that is not in the model", tc.typ, name)
			}
		}
	}
}

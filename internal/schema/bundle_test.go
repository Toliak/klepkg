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
default_target: linux/amd64
build_environments:
  debian-amd64:
    build_platform: linux/amd64
    family: debian
    base_image: docker.io/library/debian:latest
repositories:
  local:
    type: local
    path: packages
    environments: [debian-amd64]
    packages:
      - name: app
        environments: [debian-amd64]
`
}

func TestValidateBundleAcceptsValidConfiguration(t *testing.T) {
	if err := ValidateBundle("bundle.yaml", []byte(validBundle())); err != nil {
		t.Fatalf("valid bundle rejected: %v", err)
	}
	withOCI := strings.Replace(validBundle(), "default_target: linux/amd64", "default_target: linux/amd64\noci_export:\n  enabled: true\n  prefix: localhost/", 1)
	if err := ValidateBundle("bundle.yaml", []byte(withOCI)); err != nil {
		t.Fatalf("valid bundle with oci_export rejected: %v", err)
	}
	withExport := strings.Replace(validBundle(), "      - name: app\n", "      - name: app\n        exported: false\n", 1)
	if err := ValidateBundle("bundle.yaml", []byte(withExport)); err != nil {
		t.Fatalf("valid bundle with package exported false rejected: %v", err)
	}
}

func TestValidateBundleAcceptsNestedPackagePath(t *testing.T) {
	body := strings.Replace(validBundle(), "      - name: app\n", "      - name: app\n        path: github/app\n", 1)
	if err := ValidateBundle("bundle.yaml", []byte(body)); err != nil {
		t.Fatalf("nested package path rejected: %v", err)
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
			want: []string{`bogus: unknown field "bogus"`},
		},
		{
			name: "old targets field",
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
`,
			want: []string{`missing required property "build_environments"`},
		},
		{
			name: "missing default target",
			body: `schema: 1
build_environments:
  debian:
    build_platform: linux/amd64
    family: debian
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
			name: "invalid default target platform",
			body: strings.Replace(validBundle(), "default_target: linux/amd64", "default_target: amd64", 1),
			want: []string{"default_target"},
		},
		{
			name: "oci export enabled without prefix",
			body: strings.Replace(validBundle(), "default_target: linux/amd64", "default_target: linux/amd64\noci_export:\n  enabled: true", 1),
			want: []string{"prefix"},
		},
		{
			name: "unknown oci export field",
			body: strings.Replace(validBundle(), "default_target: linux/amd64", "default_target: linux/amd64\noci_export:\n  enabled: false\n  bogus: true", 1),
			want: []string{`unknown field "bogus"`},
		},
		{
			name: "invalid oci export prefix",
			body: strings.Replace(validBundle(), "default_target: linux/amd64", "default_target: linux/amd64\noci_export:\n  enabled: true\n  prefix: \"bad prefix\"", 1),
			want: []string{"prefix"},
		},
		{
			name: "invalid package exported value",
			body: strings.Replace(validBundle(), "      - name: app\n", "      - name: app\n        exported: nope\n", 1),
			want: []string{"exported"},
		},
		{
			name: "unknown paths field",
			body: validBundle() + "paths:\n  bogus: x\n",
			want: []string{`bogus: unknown field "bogus"`},
		},
		{
			name: "invalid paths value",
			body: validBundle() + "paths:\n  build: ../escape\n",
			want: []string{"paths.build"},
		},
		{
			name: "invalid environment name",
			body: strings.Replace(validBundle(), "debian-amd64:", "../evil:", 1),
			want: []string{`unknown field "../evil"`},
		},
		{
			name: "local repository with url",
			body: `schema: 1
default_target: linux/amd64
build_environments:
  env:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  local:
    type: local
    path: packages
    url: https://example.invalid/repo.git
    packages:
      - name: app
`,
			want: []string{`repositories.local.url`},
		},
		{
			name: "git repository with path",
			body: `schema: 1
default_target: linux/amd64
build_environments:
  env:
    build_platform: linux/amd64
    family: debian
    base_image: img
repositories:
  remote:
    type: git
    url: https://example.invalid/repo.git
    path: packages
    packages:
      - name: app
`,
			want: []string{`repositories.remote.path`},
		},
		{
			name: "environment with base_image and base",
			body: `schema: 1
default_target: linux/amd64
build_environments:
  env:
    build_platform: linux/amd64
    family: debian
    base_image: img
    base:
      package: base
      source_environment: seed
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
`,
			want: []string{`build_environments.env`},
		},
		{
			name: "environment base missing source environment",
			body: `schema: 1
default_target: linux/amd64
build_environments:
  env:
    build_platform: linux/amd64
    family: debian
    base:
      package: base
repositories:
  local:
    type: local
    path: packages
    packages:
      - name: app
`,
			want: []string{`build_environments.env.base`, `missing required property "source_environment"`},
		},
		{
			name: "escaping package path",
			body: strings.Replace(validBundle(), "      - name: app\n", "      - name: app\n        path: ../escape\n", 1),
			want: []string{"repositories.local.packages[0].path"},
		},
		{
			name: "absolute package path",
			body: strings.Replace(validBundle(), "      - name: app\n", "      - name: app\n        path: /github/app\n", 1),
			want: []string{"repositories.local.packages[0].path"},
		},
		{
			name: "unclean package path",
			body: strings.Replace(validBundle(), "      - name: app\n", "      - name: app\n        path: github//app\n", 1),
			want: []string{"repositories.local.packages[0].path"},
		},
		{
			name: "empty repository environment allowlist",
			body: strings.Replace(validBundle(), "environments: [debian-amd64]", "environments: []", 1),
			want: []string{`repositories.local.environments`},
		},
		{
			name: "duplicate package environment allowlist",
			body: strings.Replace(validBundle(), "      - name: app\n        environments: [debian-amd64]", "      - name: app\n        environments: [debian-amd64, debian-amd64]", 1),
			want: []string{`repositories.local.packages[0].environments`},
		},
		{
			name: "duplicate mapping key",
			body: `schema: 1
schema: 1
default_target: linux/amd64
build_environments:
  env:
    build_platform: linux/amd64
    family: debian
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
		{reflect.TypeOf(model.BundlePaths{}), doc.Defs["bundlePaths"].Properties},
		{reflect.TypeOf(model.OCIExport{}), doc.Defs["ociExport"].Properties},
		{reflect.TypeOf(model.BaseRef{}), doc.Defs["baseSource"].Properties},
		{reflect.TypeOf(model.Repository{}), doc.Defs["repository"].Properties},
		{reflect.TypeOf(model.BundlePackage{}), doc.Defs["packageSelection"].Properties},
	}
	for _, tc := range cases {
		fields := map[string]bool{}
		for i := 0; i < tc.typ.NumField(); i++ {
			tag := tc.typ.Field(i).Tag.Get("yaml")
			name, _, _ := strings.Cut(tag, ",")
			if name == "-" {
				continue
			}
			if name == "" {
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

func TestValidateBundleCompositionSchema(t *testing.T) {
	valid := validBundle() + `bundles:
  base:
    type: local
    path: base
    packages:
      - name: image-base
        local_name: base-image
    environments:
      - name: seed
  remote:
    type: git
    url: https://example.invalid/base.git
    ref: main
    packages:
      - name: lib
`
	if err := ValidateBundle("bundle.yaml", []byte(valid)); err != nil {
		t.Fatalf("valid composed bundle rejected: %v", err)
	}
	invalid := []string{
		validBundle() + "bundles:\n  base:\n    type: local\n    path: base\n    packages: []\n",
		validBundle() + "bundles:\n  base:\n    type: local\n    path: base\n",
		validBundle() + "bundles:\n  base:\n    type: local\n    path: base\n    url: https://example.invalid\n    packages:\n      - name: x\n",
		validBundle() + "bundles:\n  base:\n    type: git\n    url: https://example.invalid/x.git\n    packages:\n      - name: x\n        local_name: ../bad\n",
	}
	for _, body := range invalid {
		if err := ValidateBundle("bundle.yaml", []byte(body)); err == nil {
			t.Errorf("expected invalid composed bundle rejection:\n%s", body)
		}
	}
}

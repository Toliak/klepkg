package schema

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/toliak/klepkg/internal/model"
)

func validInfo() string {
	return `schema: 1
name: app
version: "1.0.0"
outputs:
  data:
    path: /out/data
build_dependencies:
  - package: lib
    allow_cross_environment: true
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`
}

func TestValidateInfoAcceptsValidConfiguration(t *testing.T) {
	if err := ValidateInfo("INFO.yaml", []byte(validInfo())); err != nil {
		t.Fatalf("valid INFO rejected: %v", err)
	}
	image := `schema: 1
name: base
version: "1"
output_type: image
outputs:
  image:
    mode: image
    name: base
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`
	if err := ValidateInfo("INFO.yaml", []byte(image)); err != nil {
		t.Fatalf("valid image INFO rejected: %v", err)
	}
	explicit := `schema: 1
name: app
version: "1.0.0"
outputs:
  app:
    path: /out/app
containerfiles:
  - file: a.Containerfile
    family: debian
    artifact_platforms: [linux/amd64, linux/arm64]
    build_platforms: [linux/amd64]
  - file: b.Containerfile
    family: debian
    artifact_platforms: [linux/arm64]
    build_platforms: [linux/arm64]
`
	if err := ValidateInfo("INFO.yaml", []byte(explicit)); err != nil {
		t.Fatalf("valid explicit INFO rejected: %v", err)
	}
	versionRef := strings.Replace(validInfo(), `version: "1.0.0"`, `version: ${VERSION}`, 1)
	versionRef = strings.Replace(versionRef, "    path: /out/data", "    path: /out/data\n    export_filename: app-${KLEPKG_PACKAGE_VERSION}.data", 1)
	if err := ValidateInfo("INFO.yaml", []byte(versionRef)); err != nil {
		t.Fatalf("valid INFO with version reference and export_filename rejected: %v", err)
	}
	imageExport := strings.Replace(image, "    mode: image", "    mode: image\n    export_filename: base-${KLEPKG_PACKAGE_VERSION}.oci.tar", 1)
	if err := ValidateInfo("INFO.yaml", []byte(imageExport)); err != nil {
		t.Fatalf("valid image INFO with export_filename rejected: %v", err)
	}
}

func TestValidateInfoRejectsInvalidConfiguration(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "unknown output type",
			body: strings.Replace(validInfo(), "schema: 1", "schema: 1\noutput_type: docker", 1),
			want: []string{"output_type"},
		},
		{
			name: "image output with path",
			body: `schema: 1
name: base
version: "1"
output_type: image
outputs:
  image:
    mode: image
    name: base
    path: /out/image
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: []string{`unknown field "path"`},
		},
		{
			name: "image output without name",
			body: `schema: 1
name: base
version: "1"
output_type: image
outputs:
  image:
    mode: image
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: []string{"name"},
		},
		{
			name: "image output with invalid name",
			body: `schema: 1
name: base
version: "1"
output_type: image
outputs:
  image:
    mode: image
    name: Bad/Name
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: []string{"name"},
		},
		{
			name: "rootfs output with name",
			body: strings.Replace(validInfo(), "    path: /out/data", "    path: /out/data\n    name: app", 1),
			want: []string{"name"},
		},
		{
			name: "rootfs output with image mode",
			body: `schema: 1
name: app
version: "1"
outputs:
  app:
    mode: image
    path: /out/app
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: []string{"mode"},
		},
		{
			name: "image output type with two outputs",
			body: `schema: 1
name: base
version: "1"
output_type: image
outputs:
  one:
    mode: image
    name: base
  two:
    mode: image
    name: base
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: []string{"INFO.yaml", "outputs", "maxProperties"},
		},
		{
			name: "wrong cross environment flag type",
			body: strings.Replace(validInfo(), "allow_cross_environment: true", "allow_cross_environment: yes", 1),
			want: []string{"allow_cross_environment"},
		},
		{
			name: "missing explicit containerfiles",
			body: `schema: 1
name: app
version: "1"
`,
			want: []string{`missing required property "containerfiles"`},
		},
		{
			name: "empty containerfiles",
			body: `schema: 1
name: app
version: "1"
outputs:
  data:
    path: /out/data
containerfiles: []
`,
			want: []string{"containerfiles"},
		},
		{
			name: "old root families field",
			body: strings.Replace(validInfo(), "schema: 1", "schema: 1\nfamilies: [debian]", 1),
			want: []string{`unknown field "families"`},
		},
		{
			name: "invalid artifact platform",
			body: `schema: 1
name: app
version: "1"
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [amd64]
    build_platforms: [linux/amd64]
`,
			want: []string{"artifact_platforms"},
		},
		{
			name: "invalid build platform",
			body: `schema: 1
name: app
version: "1"
outputs:
  data:
    path: /out/data
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: []
`,
			want: []string{"build_platforms"},
		},
		{
			name: "rootfs missing outputs",
			body: `schema: 1
name: app
version: "1"
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: []string{`missing required property "outputs"`},
		},
		{
			name: "removed archive mode",
			body: `schema: 1
name: app
version: "1"
outputs:
  data:
    path: /out/data
    mode: archive
containerfiles:
  - file: Containerfile
    family: debian
    artifact_platforms: [linux/amd64]
    build_platforms: [linux/amd64]
`,
			want: []string{"mode"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateInfo("INFO.yaml", []byte(tc.body))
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

func TestInfoSchemaCoversModelFields(t *testing.T) {
	var doc struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Defs       map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(InfoSchemaJSON(), &doc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	cases := []struct {
		typ    reflect.Type
		schema map[string]json.RawMessage
	}{
		{reflect.TypeOf(model.PackageInfo{}), doc.Properties},
		{reflect.TypeOf(model.Output{}), doc.Defs["rootfsOutput"].Properties},
		{reflect.TypeOf(model.BuildDependency{}), doc.Defs["buildDependency"].Properties},
		{reflect.TypeOf(model.ContainerfileSelector{}), doc.Defs["containerfileSelector"].Properties},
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

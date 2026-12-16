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
  app:
    path: /out/app
containerfile: Containerfile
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
containerfile: Containerfile
`
	if err := ValidateInfo("INFO.yaml", []byte(image)); err != nil {
		t.Fatalf("valid image INFO rejected: %v", err)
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
    path: /out/image
containerfile: Containerfile
`,
			want: []string{"INFO.yaml:8:5", `unknown field "path"`},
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
containerfile: Containerfile
`,
			want: []string{"INFO.yaml:6:11", "mode"},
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
  two:
    mode: image
containerfile: Containerfile
`,
			want: []string{"INFO.yaml", "outputs", "maxProperties"},
		},
		{
			name: "empty family",
			body: strings.Replace(validInfo(), "schema: 1", "schema: 1\nfamilies: []", 1),
			want: []string{"families"},
		},
		{
			name: "invalid platform",
			body: strings.Replace(validInfo(), "schema: 1", "schema: 1\nplatforms: [amd64]", 1),
			want: []string{"platforms"},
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

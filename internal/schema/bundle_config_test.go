package schema

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/toliak/klepkg/internal/model"
)

func validBundleConfig() string {
	return `schema: 1
values:
  RELEASE: "1.2.3"
  RELEASE_URL: "https://example.invalid/${RELEASE}/artifact"
  child.SEED_MARKER: "parent"
  pinp/VERSION: "${RELEASE}"
`
}

func TestValidateBundleConfigAcceptsValidConfiguration(t *testing.T) {
	if err := ValidateBundleConfig("bundle-config.yaml", []byte(validBundleConfig())); err != nil {
		t.Fatalf("valid bundle-config rejected: %v", err)
	}
	if err := ValidateBundleConfig("bundle-config.yaml", []byte("schema: 1\nvalues: {}\n")); err != nil {
		t.Fatalf("empty values map rejected: %v", err)
	}
}

func TestValidateBundleConfigRejectsInvalidConfiguration(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "unsupported version",
			body: strings.Replace(validBundleConfig(), "schema: 1", "schema: 2", 1),
			want: []string{"bundle-config.yaml:1:9", "schema: value must be 1"},
		},
		{
			name: "unknown root field",
			body: validBundleConfig() + "bogus: true\n",
			want: []string{`bogus: unknown field "bogus"`},
		},
		{
			name: "missing values",
			body: "schema: 1\n",
			want: []string{`missing required property "values"`},
		},
		{
			name: "invalid value name",
			body: "schema: 1\nvalues:\n  'bad name': x\n",
			want: []string{`unknown field "bad name"`},
		},
		{
			name: "nested scoped key",
			body: "schema: 1\nvalues:\n  app/A/B: x\n",
			want: []string{`unknown field "app/A/B"`},
		},
		{
			name: "non-string value",
			body: "schema: 1\nvalues:\n  PORT: 8080\n",
			want: []string{"values.PORT"},
		},
		{
			name: "boolean value",
			body: "schema: 1\nvalues:\n  FLAG: true\n",
			want: []string{"values.FLAG"},
		},
		{
			name: "values not a map",
			body: "schema: 1\nvalues: []\n",
			want: []string{"values"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateBundleConfig("bundle-config.yaml", []byte(tc.body))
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

func TestBundleConfigSchemaCoversModelFields(t *testing.T) {
	var doc struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(BundleConfigSchemaJSON(), &doc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	typ := reflect.TypeOf(model.ConfigFile{})
	fields := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("yaml")
		name, _, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		if name == "" {
			t.Errorf("%s field %s has no yaml name", typ, typ.Field(i).Name)
			continue
		}
		fields[name] = true
		if _, ok := doc.Properties[name]; !ok {
			t.Errorf("schema is missing %s.%s", typ, name)
		}
	}
	for name := range doc.Properties {
		if !fields[name] {
			t.Errorf("schema has field %s.%s that is not in the model", typ, name)
		}
	}
}

package schema

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/toliak/klepkg/internal/model"
)

func validArgFile() string {
	return `schema: 1
args:
  VERSION:
    prompt: Version
    type: string
    default: stable
    required: false
    validate: '^[a-z]+$'
    choices:
      - name: stable
        value: "1.2.3"
    allow_custom: true
  MODE:
    type: enum
    enum: [a, b]
  TOKEN:
    type: secret
`
}

func TestValidateArgAcceptsValidConfiguration(t *testing.T) {
	if err := ValidateArg("ARG.yaml", []byte(validArgFile())); err != nil {
		t.Fatalf("valid ARG rejected: %v", err)
	}
	if err := ValidateArg("ARG.yaml", []byte("schema: 1\nargs: {}\n")); err != nil {
		t.Fatalf("empty ARG map rejected: %v", err)
	}
}

func TestValidateArgRejectsInvalidConfiguration(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "unsupported version",
			body: strings.Replace(validArgFile(), "schema: 1", "schema: 2", 1),
			want: []string{"ARG.yaml:1:9", "schema: value must be 1"},
		},
		{
			name: "unknown root field",
			body: validArgFile() + "bogus: true\n",
			want: []string{`bogus: unknown field "bogus"`},
		},
		{
			name: "missing args",
			body: "schema: 1\n",
			want: []string{`missing required property "args"`},
		},
		{
			name: "invalid arg name",
			body: "schema: 1\nargs:\n  'bad name':\n    type: string\n",
			want: []string{`unknown field "bad name"`},
		},
		{
			name: "unknown arg field",
			body: "schema: 1\nargs:\n  A:\n    type: string\n    bogus: true\n",
			want: []string{`args.A.bogus: unknown field "bogus"`},
		},
		{
			name: "invalid type",
			body: "schema: 1\nargs:\n  A:\n    type: number\n",
			want: []string{"args.A.type"},
		},
		{
			name: "enum without values",
			body: "schema: 1\nargs:\n  A:\n    type: enum\n",
			want: []string{`missing required property "enum"`},
		},
		{
			name: "empty enum",
			body: "schema: 1\nargs:\n  A:\n    type: enum\n    enum: []\n",
			want: []string{"args.A.enum"},
		},
		{
			name: "secret default",
			body: "schema: 1\nargs:\n  A:\n    type: secret\n    default: visible\n",
			want: []string{"args.A.default"},
		},
		{
			name: "custom disabled without choices",
			body: "schema: 1\nargs:\n  A:\n    allow_custom: false\n",
			want: []string{`missing required property "choices"`},
		},
		{
			name: "choice missing value",
			body: "schema: 1\nargs:\n  A:\n    choices:\n      - name: x\n",
			want: []string{`missing required property "value"`},
		},
		{
			name: "empty choice name",
			body: "schema: 1\nargs:\n  A:\n    choices:\n      - name: ' '\n        value: x\n",
			want: []string{"args.A.choices[0].name"},
		},
		{
			name: "wrong required type",
			body: "schema: 1\nargs:\n  A:\n    required: maybe\n",
			want: []string{"args.A.required"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateArg("ARG.yaml", []byte(tc.body))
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

func TestArgSchemaCoversModelFields(t *testing.T) {
	var doc struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Defs       map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(ArgSchemaJSON(), &doc); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	cases := []struct {
		typ    reflect.Type
		schema map[string]json.RawMessage
	}{
		{reflect.TypeOf(model.ArgFile{}), doc.Properties},
		{reflect.TypeOf(model.ArgSpec{}), doc.Defs["argSpec"].Properties},
		{reflect.TypeOf(model.Choice{}), doc.Defs["choice"].Properties},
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

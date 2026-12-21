package schema

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"gopkg.in/yaml.v3"
)

//go:embed bundle.schema.json
var bundleSchemaJSON []byte

//go:embed info.schema.json
var infoSchemaJSON []byte

//go:embed arg.schema.json
var argSchemaJSON []byte

//go:embed bundle-config.schema.json
var bundleConfigSchemaJSON []byte

func compileEmbeddedSchema(name string, data []byte) func() (*jsonschema.Schema, error) {
	return sync.OnceValues(func() (*jsonschema.Schema, error) {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		compiler := jsonschema.NewCompiler()
		if err := compiler.AddResource(name, doc); err != nil {
			return nil, err
		}
		return compiler.Compile(name)
	})
}

var compileBundleSchema = compileEmbeddedSchema("bundle.schema.json", bundleSchemaJSON)
var compileInfoSchema = compileEmbeddedSchema("info.schema.json", infoSchemaJSON)
var compileArgSchema = compileEmbeddedSchema("arg.schema.json", argSchemaJSON)
var compileBundleConfigSchema = compileEmbeddedSchema("bundle-config.schema.json", bundleConfigSchemaJSON)

// BundleSchemaJSON returns a copy of the embedded JSON Schema for bundle.yaml.
func BundleSchemaJSON() []byte {
	return bytes.Clone(bundleSchemaJSON)
}

// InfoSchemaJSON returns a copy of the embedded JSON Schema for package INFO.yaml.
func InfoSchemaJSON() []byte {
	return bytes.Clone(infoSchemaJSON)
}

// ArgSchemaJSON returns a copy of the embedded JSON Schema for package ARG.yaml.
func ArgSchemaJSON() []byte {
	return bytes.Clone(argSchemaJSON)
}

// BundleConfigSchemaJSON returns a copy of the embedded JSON Schema for
// bundle-config.yaml.
func BundleConfigSchemaJSON() []byte {
	return bytes.Clone(bundleConfigSchemaJSON)
}

// DecodeBundleFile validates bundle.yaml against the embedded schema and then
// strictly decodes it into out.
func DecodeBundleFile(path string, out any) error {
	return decodeSchemaFile(path, compileBundleSchema, out)
}

// DecodeInfoFile validates package INFO.yaml against the embedded schema and
// then strictly decodes it into out.
func DecodeInfoFile(path string, out any) error {
	return decodeSchemaFile(path, compileInfoSchema, out)
}

// DecodeArgFile validates package ARG.yaml against the embedded schema and then
// strictly decodes it into out.
func DecodeArgFile(path string, out any) error {
	return decodeSchemaFile(path, compileArgSchema, out)
}

// DecodeBundleConfigFile validates bundle-config.yaml against the embedded
// schema and then strictly decodes it into out.
func DecodeBundleConfigFile(path string, out any) error {
	return decodeSchemaFile(path, compileBundleConfigSchema, out)
}

func decodeSchemaFile(path string, compile func() (*jsonschema.Schema, error), out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := validateEmbedded(path, data, compile); err != nil {
		return err
	}
	return Decode(path, data, out)
}

// ValidateBundle parses data as a single YAML document and validates it against
// the embedded bundle schema.
func ValidateBundle(path string, data []byte) error {
	return validateEmbedded(path, data, compileBundleSchema)
}

// ValidateInfo parses data as a single YAML document and validates it against
// the embedded package INFO schema.
func ValidateInfo(path string, data []byte) error {
	return validateEmbedded(path, data, compileInfoSchema)
}

// ValidateArg parses data as a single YAML document and validates it against
// the embedded package ARG schema.
func ValidateArg(path string, data []byte) error {
	return validateEmbedded(path, data, compileArgSchema)
}

// ValidateBundleConfig parses data as a single YAML document and validates it
// against the embedded bundle-config schema.
func ValidateBundleConfig(path string, data []byte) error {
	return validateEmbedded(path, data, compileBundleConfigSchema)
}

func validateEmbedded(path string, data []byte, compile func() (*jsonschema.Schema, error)) error {
	doc, err := parseBundleDocument(path, data)
	if err != nil {
		return err
	}
	converter := bundleConverter{
		path:   path,
		values: map[string]sourceLoc{},
		keys:   map[string]sourceLoc{},
		active: map[*yaml.Node]bool{},
	}
	value, err := converter.convert(doc, nil)
	if err != nil {
		return err
	}
	compiled, err := compile()
	if err != nil {
		return fmt.Errorf("internal schema error: %w", err)
	}
	if err := compiled.Validate(value); err != nil {
		return formatBundleValidationError(converter, err)
	}
	return nil
}

func parseBundleDocument(path string, data []byte) (*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var trailing yaml.Node
	err := dec.Decode(&trailing)
	if err == nil {
		return nil, fmt.Errorf("parse %s: multiple YAML documents are not supported", path)
	}
	if err != io.EOF {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(doc.Content) == 0 || doc.Content[0] == nil {
		return nil, fmt.Errorf("parse %s: empty YAML document", path)
	}
	return doc.Content[0], nil
}

type sourceLoc struct {
	line int
	col  int
}

type bundleConverter struct {
	path   string
	values map[string]sourceLoc
	keys   map[string]sourceLoc
	active map[*yaml.Node]bool
}

func (c *bundleConverter) convert(node *yaml.Node, tokens []string) (any, error) {
	if node == nil {
		return nil, fmt.Errorf("%s: empty YAML node", c.path)
	}
	target := resolveAlias(node)
	if target == nil {
		return nil, c.nodeError(node, "unresolved YAML alias")
	}
	c.values[pointer(tokens)] = sourceLoc{line: node.Line, col: node.Column}
	if c.active[target] {
		return nil, c.nodeError(node, "YAML alias cycle")
	}
	switch target.Kind {
	case yaml.MappingNode:
		c.active[target] = true
		defer delete(c.active, target)
		return c.convertMapping(target, tokens)
	case yaml.SequenceNode:
		c.active[target] = true
		defer delete(c.active, target)
		return c.convertSequence(target, tokens)
	case yaml.ScalarNode:
		value, err := yamlScalarValue(target)
		if err != nil {
			return nil, c.nodeError(target, "%v", err)
		}
		return value, nil
	default:
		return nil, c.nodeError(target, "unsupported YAML node")
	}
}

func (c *bundleConverter) convertMapping(node *yaml.Node, tokens []string) (any, error) {
	obj := make(map[string]any, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		keyNode := resolveAlias(node.Content[i])
		if keyNode == nil || keyNode.Kind != yaml.ScalarNode {
			return nil, c.nodeError(node.Content[i], "mapping keys must be strings")
		}
		keyValue, err := yamlScalarValue(keyNode)
		if err != nil {
			return nil, c.nodeError(keyNode, "%v", err)
		}
		key, ok := keyValue.(string)
		if !ok {
			return nil, c.nodeError(keyNode, "mapping keys must be strings")
		}
		keyTokens := appendToken(tokens, key)
		if _, exists := obj[key]; exists {
			return nil, c.nodeError(keyNode, "duplicate mapping key %q", key)
		}
		c.keys[pointer(keyTokens)] = sourceLoc{line: keyNode.Line, col: keyNode.Column}
		value, err := c.convert(node.Content[i+1], keyTokens)
		if err != nil {
			return nil, err
		}
		obj[key] = value
	}
	return obj, nil
}

func (c *bundleConverter) convertSequence(node *yaml.Node, tokens []string) (any, error) {
	items := make([]any, len(node.Content))
	for i, itemNode := range node.Content {
		value, err := c.convert(itemNode, appendToken(tokens, strconv.Itoa(i)))
		if err != nil {
			return nil, err
		}
		items[i] = value
	}
	return items, nil
}

func (c *bundleConverter) nodeError(node *yaml.Node, format string, args ...any) error {
	if node != nil && node.Line > 0 {
		return fmt.Errorf("%s:%d:%d: %s", c.path, node.Line, node.Column, fmt.Sprintf(format, args...))
	}
	return fmt.Errorf("%s: %s", c.path, fmt.Sprintf(format, args...))
}

func resolveAlias(node *yaml.Node) *yaml.Node {
	seen := map[*yaml.Node]bool{}
	for node != nil && node.Kind == yaml.AliasNode {
		if seen[node] {
			return nil
		}
		seen[node] = true
		node = node.Alias
	}
	return node
}

func yamlScalarValue(node *yaml.Node) (any, error) {
	switch node.Tag {
	case "", "!!str", "!!timestamp":
		return node.Value, nil
	case "!!bool":
		var value bool
		if err := node.Decode(&value); err != nil {
			return nil, err
		}
		return value, nil
	case "!!int":
		var value int64
		if err := node.Decode(&value); err != nil {
			return nil, err
		}
		return value, nil
	case "!!float":
		var value float64
		if err := node.Decode(&value); err != nil {
			return nil, err
		}
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, errors.New("non-finite YAML number is not supported")
		}
		return value, nil
	case "!!null":
		return nil, nil
	default:
		return nil, fmt.Errorf("unsupported YAML tag %q", node.Tag)
	}
}

func appendToken(tokens []string, token string) []string {
	next := make([]string, len(tokens)+1)
	copy(next, tokens)
	next[len(tokens)] = token
	return next
}

func pointer(tokens []string) string {
	var b strings.Builder
	for _, token := range tokens {
		b.WriteByte('/')
		token = strings.ReplaceAll(token, "~", "~0")
		token = strings.ReplaceAll(token, "/", "~1")
		b.WriteString(token)
	}
	return b.String()
}

func formatBundleValidationError(converter bundleConverter, err error) error {
	var validationErr *jsonschema.ValidationError
	if !errors.As(err, &validationErr) {
		return fmt.Errorf("%s: %w", converter.path, err)
	}
	var leaves []*jsonschema.ValidationError
	collectValidationLeaves(validationErr, &leaves)
	printer := message.NewPrinter(language.English)
	issues := make([]bundleIssue, 0, len(leaves))
	if len(leaves) == 0 {
		return fmt.Errorf("%s: %w", converter.path, err)
	}
	for _, leaf := range leaves {
		issues = append(issues, bundleIssueFromValidation(converter, leaf, printer))
	}
	sort.SliceStable(issues, func(i, j int) bool {
		if issues[i].line != issues[j].line {
			return issues[i].line < issues[j].line
		}
		if issues[i].col != issues[j].col {
			return issues[i].col < issues[j].col
		}
		left := displayBundlePath(issues[i].tokens)
		right := displayBundlePath(issues[j].tokens)
		if left != right {
			return left < right
		}
		return issues[i].message < issues[j].message
	})
	issue := issues[0]
	location := fmt.Sprintf("%s:%d:%d", converter.path, issue.line, issue.col)
	if issue.line == 0 {
		location = converter.path
	}
	path := displayBundlePath(issue.tokens)
	if path == "" {
		return fmt.Errorf("%s: %s", location, issue.message)
	}
	return fmt.Errorf("%s: %s: %s", location, path, issue.message)
}

type bundleIssue struct {
	line    int
	col     int
	tokens  []string
	message string
}

func bundleIssueFromValidation(converter bundleConverter, err *jsonschema.ValidationError, printer *message.Printer) bundleIssue {
	tokens := append([]string(nil), err.InstanceLocation...)
	issue := bundleIssue{tokens: tokens}
	switch typed := err.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		props := append([]string(nil), typed.Properties...)
		sort.Strings(props)
		if len(props) > 0 {
			issue.tokens = appendToken(tokens, props[0])
		}
		quoted := make([]string, len(props))
		for i, prop := range props {
			quoted[i] = strconv.Quote(prop)
		}
		if len(props) == 1 {
			issue.message = "unknown field " + quoted[0]
		} else {
			issue.message = "unknown fields " + strings.Join(quoted, ", ")
		}
		loc := converter.keys[pointer(issue.tokens)]
		issue.line, issue.col = loc.line, loc.col
		return issue
	case *kind.PropertyNames:
		issue.tokens = appendToken(tokens, typed.Property)
		issue.message = fmt.Sprintf("invalid property name %q", typed.Property)
		loc := converter.keys[pointer(issue.tokens)]
		issue.line, issue.col = loc.line, loc.col
		return issue
	case *kind.Required:
		missing := append([]string(nil), typed.Missing...)
		sort.Strings(missing)
		quoted := make([]string, len(missing))
		for i, name := range missing {
			quoted[i] = strconv.Quote(name)
		}
		if len(missing) == 1 {
			issue.message = "missing required property " + quoted[0]
		} else {
			issue.message = "missing required properties " + strings.Join(quoted, ", ")
		}
	default:
		issue.message = err.ErrorKind.LocalizedString(printer)
	}
	loc := converter.values[pointer(issue.tokens)]
	issue.line, issue.col = loc.line, loc.col
	return issue
}

func collectValidationLeaves(err *jsonschema.ValidationError, out *[]*jsonschema.ValidationError) {
	if len(err.Causes) == 0 {
		*out = append(*out, err)
		return
	}
	for _, cause := range err.Causes {
		collectValidationLeaves(cause, out)
	}
}

func displayBundlePath(tokens []string) string {
	var b strings.Builder
	for i, token := range tokens {
		if isArrayIndex(token) {
			b.WriteByte('[')
			b.WriteString(token)
			b.WriteByte(']')
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(token)
	}
	return b.String()
}

func isArrayIndex(token string) bool {
	if token == "" {
		return false
	}
	for _, r := range token {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

package generate

import (
	"encoding/json"
	"fmt"
	"strings"
)

func validateComponent(kind, value string) error {
	if value == "" {
		return fmt.Errorf("%s must not be empty", kind)
	}
	if value == "." || value == ".." {
		return fmt.Errorf("%s %q is not allowed", kind, value)
	}
	if strings.ContainsAny(value, "/\\\x00") {
		return fmt.Errorf("%s %q contains an unsafe character", kind, value)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s %q contains a control character", kind, value)
		}
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func jsonString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

func escapeMake(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '$':
			b.WriteString("$$")
		case '#':
			b.WriteString(`\#`)
		case ' ':
			b.WriteString(`\ `)
		case '\t':
			b.WriteString(`\` + "\t")
		case '\\':
			b.WriteString(`\\`)
		case '%':
			b.WriteString(`\%`)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// varJoin renders a shell word that concatenates a variable reference with
// literal, single-quoted path components, for example:
//
//	"$context/"'deps'"/"'app'
func varJoin(variable string, parts ...string) string {
	var b strings.Builder
	b.WriteString(`"$`)
	b.WriteString(variable)
	b.WriteString(`/"`)
	for i, part := range parts {
		if i > 0 {
			b.WriteString("/")
		}
		b.WriteString(shellQuote(part))
	}
	return b.String()
}

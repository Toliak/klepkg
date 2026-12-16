package model

import (
	"fmt"
	"regexp"
)

var platformComponentRE = regexp.MustCompile(`^[a-z0-9]+$`)

type Platform struct {
	OS      string
	Arch    string
	Variant string
	Raw     string
}

func ParsePlatform(value string) (Platform, error) {
	parts := splitPlatform(value)
	if len(parts) < 2 || len(parts) > 3 {
		return Platform{}, fmt.Errorf("platform %q must be os/arch or os/arch/variant", value)
	}
	for _, part := range parts {
		if !platformComponentRE.MatchString(part) {
			return Platform{}, fmt.Errorf("platform %q has invalid component %q", value, part)
		}
	}
	p := Platform{OS: parts[0], Arch: parts[1], Raw: value}
	if len(parts) == 3 {
		p.Variant = parts[2]
	}
	return p, nil
}

func splitPlatform(value string) []string {
	var parts []string
	start := 0
	for i := 0; i < len(value); i++ {
		if value[i] == '/' {
			parts = append(parts, value[start:i])
			start = i + 1
		}
	}
	parts = append(parts, value[start:])
	return parts
}

func (p Platform) Slug() string {
	if p.Variant != "" {
		return p.OS + "-" + p.Arch + "-" + p.Variant
	}
	return p.OS + "-" + p.Arch
}

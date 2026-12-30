package diag

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseLevel(t *testing.T) {
	tests := []struct {
		value string
		want  Level
	}{
		{value: "error", want: LevelError},
		{value: "warn", want: LevelWarn},
		{value: "info", want: LevelInfo},
		{value: "debug", want: LevelDebug},
	}
	for _, test := range tests {
		got, err := ParseLevel(test.value)
		if err != nil {
			t.Fatalf("ParseLevel(%q) error: %v", test.value, err)
		}
		if got != test.want {
			t.Fatalf("ParseLevel(%q) = %v, want %v", test.value, got, test.want)
		}
	}
	if _, err := ParseLevel("verbose"); err == nil || !strings.Contains(err.Error(), "error, warn, info, or debug") {
		t.Fatalf("invalid ParseLevel error = %v", err)
	}
}

func TestLoggerLevels(t *testing.T) {
	var zero Level
	if !zero.Allows(LevelInfo) || zero.Allows(LevelDebug) {
		t.Fatal("zero level must default to info")
	}

	var buf bytes.Buffer
	logger := New(&buf, LevelError)
	logger.Debugf("debug")
	logger.Infof("info")
	logger.Warnf("warn")
	logger.AlwaysWarnf("always")
	if got := buf.String(); got != "warning: always\n" {
		t.Fatalf("error level output = %q", got)
	}

	buf.Reset()
	logger = New(&buf, LevelWarn)
	logger.Infof("info")
	logger.Warnf("warn")
	if got := buf.String(); got != "warning: warn\n" {
		t.Fatalf("warn level output = %q", got)
	}

	buf.Reset()
	logger = New(&buf, LevelDebug)
	logger.Debugf("debug")
	logger.Infof("info")
	logger.Warnf("warn")
	if got := buf.String(); got != "debug: debug\ninfo: info\nwarning: warn\n" {
		t.Fatalf("debug level output = %q", got)
	}
}

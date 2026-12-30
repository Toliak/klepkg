package diag

import (
	"fmt"
	"io"
	"os"
)

type Level int

const (
	LevelInfo Level = iota
	LevelDebug
	LevelWarn
	LevelError
)

func ParseLevel(value string) (Level, error) {
	switch value {
	case "info":
		return LevelInfo, nil
	case "debug":
		return LevelDebug, nil
	case "warn":
		return LevelWarn, nil
	case "error":
		return LevelError, nil
	default:
		return LevelInfo, fmt.Errorf("invalid log level %q (want error, warn, info, or debug)", value)
	}
}

func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "debug"
	case LevelWarn:
		return "warn"
	case LevelError:
		return "error"
	default:
		return "info"
	}
}

func (l Level) rank() int {
	switch l {
	case LevelDebug:
		return 0
	case LevelWarn:
		return 2
	case LevelError:
		return 3
	default:
		return 1
	}
}

func (l Level) Allows(message Level) bool {
	return message.rank() >= l.rank()
}

type Logger struct {
	level Level
	out   io.Writer
}

func New(out io.Writer, level Level) Logger {
	if out == nil {
		out = os.Stderr
	}
	return Logger{level: level, out: out}
}

func (l Logger) Enabled(level Level) bool {
	return l.level.Allows(level)
}

func (l Logger) Debugf(format string, args ...any) {
	l.logf(LevelDebug, "debug", format, args...)
}

func (l Logger) Infof(format string, args ...any) {
	l.logf(LevelInfo, "info", format, args...)
}

func (l Logger) Warnf(format string, args ...any) {
	l.logf(LevelWarn, "warning", format, args...)
}

func (l Logger) Errorf(format string, args ...any) {
	l.logf(LevelError, "error", format, args...)
}

func (l Logger) AlwaysWarnf(format string, args ...any) {
	l.writef("warning", format, args...)
}

func (l Logger) logf(level Level, prefix, format string, args ...any) {
	if !l.Enabled(level) {
		return
	}
	l.writef(prefix, format, args...)
}

func (l Logger) writef(prefix, format string, args ...any) {
	out := l.out
	if out == nil {
		out = os.Stderr
	}
	_, _ = fmt.Fprintf(out, prefix+": "+format+"\n", args...)
}

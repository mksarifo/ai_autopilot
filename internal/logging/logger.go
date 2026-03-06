package logging

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
)

// Level is the minimum severity written to the log sink.
type Level int

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

// ParseLevel parses a textual log level.
func ParseLevel(raw string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return LevelInfo, nil
	case "debug":
		return LevelDebug, nil
	case "warn", "warning":
		return LevelWarn, nil
	case "error":
		return LevelError, nil
	default:
		return LevelInfo, fmt.Errorf("invalid log level %q (expected debug|info|warn|error)", raw)
	}
}

// Logger is a leveled wrapper around stdlib logger.
type Logger struct {
	base  *log.Logger
	level Level
}

// Field is one structured key/value pair attached to a log event.
type Field struct {
	Key   string
	Value any
}

// F builds a structured key/value field.
func F(key string, value any) Field {
	return Field{Key: key, Value: value}
}

// New creates a leveled logger.
func New(base *log.Logger, level Level) *Logger {
	return &Logger{
		base:  base,
		level: level,
	}
}

// Level returns the configured minimum level.
func (l *Logger) Level() Level {
	if l == nil {
		return LevelInfo
	}
	return l.level
}

// Printf keeps compatibility for existing call sites and maps to info level.
func (l *Logger) Printf(format string, args ...any) {
	l.Infof(format, args...)
}

// Debugw logs debug details with structured fields.
func (l *Logger) Debugw(msg string, fields ...Field) {
	l.logw(LevelDebug, "DEBUG", msg, fields...)
}

// Infow logs informational events with structured fields.
func (l *Logger) Infow(msg string, fields ...Field) {
	l.logw(LevelInfo, "INFO", msg, fields...)
}

// Warnw logs warning conditions with structured fields.
func (l *Logger) Warnw(msg string, fields ...Field) {
	l.logw(LevelWarn, "WARN", msg, fields...)
}

// Errorw logs errors with structured fields.
func (l *Logger) Errorw(msg string, fields ...Field) {
	l.logw(LevelError, "ERROR", msg, fields...)
}

// Debugf logs debug details.
func (l *Logger) Debugf(format string, args ...any) {
	l.logw(LevelDebug, "DEBUG", fmt.Sprintf(format, args...))
}

// Infof logs informational events.
func (l *Logger) Infof(format string, args ...any) {
	l.logw(LevelInfo, "INFO", fmt.Sprintf(format, args...))
}

// Warnf logs warning conditions.
func (l *Logger) Warnf(format string, args ...any) {
	l.logw(LevelWarn, "WARN", fmt.Sprintf(format, args...))
}

// Errorf logs errors.
func (l *Logger) Errorf(format string, args ...any) {
	l.logw(LevelError, "ERROR", fmt.Sprintf(format, args...))
}

func (l *Logger) logw(level Level, prefix, msg string, fields ...Field) {
	if l == nil || l.base == nil {
		return
	}
	if level < l.level {
		return
	}
	var b strings.Builder
	b.WriteString("msg=")
	b.WriteString(strconv.Quote(strings.TrimSpace(msg)))
	for _, field := range fields {
		key := normalizeKey(field.Key)
		if key == "" {
			continue
		}
		b.WriteByte(' ')
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(encodeValue(field.Value))
	}
	l.base.Printf("[%s] %s", prefix, b.String())
}

func normalizeKey(in string) string {
	in = strings.TrimSpace(in)
	if in == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range in {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '_' || r == '-' || r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func encodeValue(v any) string {
	if err, ok := v.(error); ok && err != nil {
		v = err.Error()
	}
	out, err := json.Marshal(v)
	if err != nil {
		return strconv.Quote(fmt.Sprint(v))
	}
	return string(out)
}

package logging

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestInfowStructuredFields(t *testing.T) {
	var buf bytes.Buffer
	base := log.New(&buf, "", 0)
	logger := New(base, LevelDebug)

	logger.Infow(
		"session_start",
		F("Agent ID", "orchestrator"),
		F("prompt_len", 42),
		F("err", errors.New("boom")),
	)

	line := strings.TrimSpace(buf.String())
	wantParts := []string{
		`[INFO]`,
		`msg="session_start"`,
		`agent_id="orchestrator"`,
		`prompt_len=42`,
		`err="boom"`,
	}
	for _, part := range wantParts {
		if !strings.Contains(line, part) {
			t.Fatalf("expected log line to contain %q, got %q", part, line)
		}
	}
}

func TestLevelFiltering(t *testing.T) {
	var buf bytes.Buffer
	base := log.New(&buf, "", 0)
	logger := New(base, LevelInfo)

	logger.Debugw("hidden", F("a", 1))
	logger.Infow("visible", F("b", 2))

	line := strings.TrimSpace(buf.String())
	if strings.Contains(line, "hidden") {
		t.Fatalf("did not expect debug log at info level: %q", line)
	}
	if !strings.Contains(line, `msg="visible"`) {
		t.Fatalf("expected info log to be present, got %q", line)
	}
}

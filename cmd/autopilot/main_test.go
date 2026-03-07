package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"autopilot/internal/config"
)

func TestSetupLogger_AlsoStderrMirrorsLogs(t *testing.T) {
	tmp := t.TempDir()
	oldStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stderr = w
	defer func() {
		os.Stderr = oldStderr
	}()

	cfg := config.Default()
	cfg.Logging.File = "autopilot.log"
	cfg.Logging.Level = "info"
	cfg.Logging.AlsoStderr = true

	logger, logFile, logPath, err := setupLogger(tmp, &cfg)
	if err != nil {
		t.Fatalf("setupLogger: %v", err)
	}
	logger.Infof("stderr enabled")
	if err := logFile.Close(); err != nil {
		t.Fatalf("close log file: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close stderr pipe: %v", err)
	}

	stderrRaw, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read stderr: %v", err)
	}
	if !strings.Contains(string(stderrRaw), "stderr enabled") {
		t.Fatalf("expected mirrored stderr output, got %q", string(stderrRaw))
	}

	fileRaw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(fileRaw), "stderr enabled") {
		t.Fatalf("expected file log output, got %q", string(fileRaw))
	}
}

func TestSetupLogger_FileOnlyByDefault(t *testing.T) {
	tmp := t.TempDir()
	oldStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stderr = w
	defer func() {
		os.Stderr = oldStderr
	}()

	cfg := config.Default()
	cfg.Logging.File = "autopilot.log"
	cfg.Logging.Level = "info"
	cfg.Logging.AlsoStderr = false

	logger, logFile, logPath, err := setupLogger(tmp, &cfg)
	if err != nil {
		t.Fatalf("setupLogger: %v", err)
	}
	logger.Infof("file only")
	if err := logFile.Close(); err != nil {
		t.Fatalf("close log file: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close stderr pipe: %v", err)
	}

	stderrRaw, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read stderr: %v", err)
	}
	if strings.TrimSpace(string(stderrRaw)) != "" {
		t.Fatalf("expected no stderr output, got %q", string(stderrRaw))
	}

	fileRaw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(fileRaw), "file only") {
		t.Fatalf("expected file log output, got %q", string(fileRaw))
	}
}

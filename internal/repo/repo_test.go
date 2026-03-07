package repo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectRoot_PrefersGitRootOverNestedGoMod(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	serviceDir := filepath.Join(root, "services", "api")
	if err := os.MkdirAll(serviceDir, 0o755); err != nil {
		t.Fatalf("mkdir service dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(serviceDir, "go.mod"), []byte("module example/api\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	got, err := DetectRoot(serviceDir)
	if err != nil {
		t.Fatalf("DetectRoot: %v", err)
	}
	if got.Path != root {
		t.Fatalf("expected git root %q, got %q", root, got.Path)
	}
}

func TestDetectRoot_TreatsDotGitFileAsGitRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: /tmp/worktree/.git\n"), 0o644); err != nil {
		t.Fatalf("write .git file: %v", err)
	}
	child := filepath.Join(root, "pkg", "nested")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatalf("mkdir child: %v", err)
	}
	if err := os.WriteFile(filepath.Join(child, "go.mod"), []byte("module example/nested\n"), 0o644); err != nil {
		t.Fatalf("write nested go.mod: %v", err)
	}

	got, err := DetectRoot(child)
	if err != nil {
		t.Fatalf("DetectRoot: %v", err)
	}
	if got.Path != root {
		t.Fatalf("expected git file root %q, got %q", root, got.Path)
	}
}

func TestDetectRoot_FallsBackToGoModWhenNoGitRootExists(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example/root\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	child := filepath.Join(root, "cmd", "autopilot")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatalf("mkdir child: %v", err)
	}

	got, err := DetectRoot(child)
	if err != nil {
		t.Fatalf("DetectRoot: %v", err)
	}
	if got.Path != root {
		t.Fatalf("expected go.mod root %q, got %q", root, got.Path)
	}
}

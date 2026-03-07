package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Package tools defines deterministic, sandboxed tools that agents can call.
// Tool execution is orchestrated by the runtime package.

// Tool is the common interface implemented by all tools.
// Tools receive a repository root and a JSON argument payload and
// return a structured result that can be marshaled back to JSON.
type Tool interface {
	Name() string
	Call(ctx context.Context, repoRoot string, args json.RawMessage) (any, error)
}

// Registry stores a set of tools keyed by name.
type Registry struct {
	tools map[string]Tool
}

// NewRegistry creates an empty tool registry.
func NewRegistry() *Registry {
	return &Registry{tools: make(map[string]Tool)}
}

// Register adds a tool to the registry.
func (r *Registry) Register(t Tool) error {
	if t == nil {
		return errors.New("tool must not be nil")
	}
	name := strings.TrimSpace(t.Name())
	if name == "" {
		return errors.New("tool name must not be empty")
	}
	if _, exists := r.tools[name]; exists {
		return fmt.Errorf("tool %q already registered", name)
	}
	r.tools[name] = t
	return nil
}

// Get returns a tool by name.
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Names returns a stable sorted list of registered tool names.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// MustRegister is a helper for package-level registration in init functions.
func MustRegister(r *Registry, t Tool) {
	if err := r.Register(t); err != nil {
		panic(err)
	}
}

// ResolvePath joins a user-supplied relative path against repoRoot and
// ensures that the result stays within the repository.
func ResolvePath(repoRoot, rel string) (string, error) {
	if repoRoot == "" {
		return "", errors.New("repo root must not be empty")
	}
	if rel == "" {
		rel = "."
	}
	if filepath.IsAbs(rel) {
		return "", errors.New("absolute paths are not allowed")
	}

	cleanRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", fmt.Errorf("resolve repo root: %w", err)
	}
	cleanRoot = filepath.Clean(cleanRoot)
	cleanRel := filepath.Clean(rel)
	full := filepath.Join(cleanRoot, cleanRel)

	if !pathWithinRoot(cleanRoot, full) {
		return "", fmt.Errorf("path escapes repository root")
	}
	realRoot, err := canonicalRealPath(cleanRoot)
	if err != nil {
		return "", fmt.Errorf("resolve repo root symlinks: %w", err)
	}
	realTarget, err := canonicalRealPath(full)
	if err != nil {
		return "", fmt.Errorf("resolve path symlinks: %w", err)
	}
	if !pathWithinRoot(realRoot, realTarget) {
		return "", fmt.Errorf("path escapes repository root")
	}
	return full, nil
}

// ToRepoRelative converts an absolute path under repoRoot into a slash-normalized
// repository-relative path.
func ToRepoRelative(repoRoot, absPath string) (string, error) {
	cleanRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", fmt.Errorf("resolve repo root: %w", err)
	}
	cleanRoot = filepath.Clean(cleanRoot)

	cleanPath := strings.TrimSpace(absPath)
	if cleanPath == "" {
		return "", fmt.Errorf("path escapes repository root")
	}
	if filepath.IsAbs(cleanPath) {
		cleanPath = filepath.Clean(cleanPath)
	} else {
		cleanPath = filepath.Join(cleanRoot, filepath.Clean(cleanPath))
	}

	realRoot, err := canonicalRealPath(cleanRoot)
	if err != nil {
		return "", fmt.Errorf("resolve repo root symlinks: %w", err)
	}
	realTarget, err := canonicalRealPath(cleanPath)
	if err != nil {
		return "", fmt.Errorf("resolve path symlinks: %w", err)
	}
	if !pathWithinRoot(realRoot, realTarget) {
		return "", fmt.Errorf("path escapes repository root")
	}

	rel, err := filepath.Rel(cleanRoot, cleanPath)
	if err != nil {
		return "", fmt.Errorf("relative path: %w", err)
	}
	if !isRelativeEscape(rel) {
		if rel == "." {
			return ".", nil
		}
		return filepath.ToSlash(rel), nil
	}

	rel, err = filepath.Rel(realRoot, realTarget)
	if err != nil {
		return "", fmt.Errorf("relative path: %w", err)
	}
	if isRelativeEscape(rel) {
		return "", fmt.Errorf("path escapes repository root")
	}
	if rel == "." {
		return ".", nil
	}
	return filepath.ToSlash(rel), nil
}

func canonicalRealPath(path string) (string, error) {
	path = filepath.Clean(path)
	ancestor, err := deepestExistingAncestor(path)
	if err != nil {
		return "", err
	}
	realAncestor, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return "", err
	}
	realAncestor = filepath.Clean(realAncestor)
	if ancestor == path {
		return realAncestor, nil
	}
	relSuffix, err := filepath.Rel(ancestor, path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(filepath.Join(realAncestor, relSuffix)), nil
}

func deepestExistingAncestor(path string) (string, error) {
	current := filepath.Clean(path)
	for {
		if _, err := os.Lstat(current); err == nil {
			return current, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}

		parent := filepath.Dir(current)
		if parent == current {
			return "", fmt.Errorf("no existing ancestor for path %q", path)
		}
		current = parent
	}
}

func pathWithinRoot(root, path string) bool {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	if root == path {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

func isRelativeEscape(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

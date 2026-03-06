package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

	cleanRoot := filepath.Clean(repoRoot)
	cleanRel := filepath.Clean(rel)
	full := filepath.Join(cleanRoot, cleanRel)

	if full != cleanRoot && !strings.HasPrefix(full, cleanRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes repository root")
	}
	return full, nil
}

// ToRepoRelative converts an absolute path under repoRoot into a slash-normalized
// repository-relative path.
func ToRepoRelative(repoRoot, absPath string) (string, error) {
	cleanRoot := filepath.Clean(repoRoot)
	cleanPath := filepath.Clean(absPath)
	rel, err := filepath.Rel(cleanRoot, cleanPath)
	if err != nil {
		return "", fmt.Errorf("relative path: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes repository root")
	}
	if rel == "." {
		return ".", nil
	}
	return filepath.ToSlash(rel), nil
}

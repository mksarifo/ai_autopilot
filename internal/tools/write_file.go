package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// WriteFileArgs defines arguments for the write_file tool.
type WriteFileArgs struct {
	Path       string `json:"path"`
	Content    string `json:"content"`
	Overwrite  bool   `json:"overwrite,omitempty"`
	CreateDirs bool   `json:"create_dirs,omitempty"`
}

// WriteFileResult is the structured result of write_file.
type WriteFileResult struct {
	Path        string `json:"path"`
	Bytes       int    `json:"bytes"`
	Created     bool   `json:"created"`
	Overwritten bool   `json:"overwritten"`
	Unchanged   bool   `json:"unchanged"`
}

// WriteFileTool writes deterministic content to a repository-scoped file.
type WriteFileTool struct {
	maxBytes int
}

func NewWriteFileTool(maxBytes int) *WriteFileTool {
	if maxBytes <= 0 {
		maxBytes = 2 * 1024 * 1024
	}
	return &WriteFileTool{maxBytes: maxBytes}
}

func (t *WriteFileTool) Name() string {
	return "write_file"
}

func (t *WriteFileTool) Call(ctx context.Context, repoRoot string, rawArgs json.RawMessage) (any, error) {
	var args WriteFileArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, fmt.Errorf("decode args: %w", err)
	}
	if args.Path == "" {
		return nil, errors.New("path must not be empty")
	}
	if err := validateWriteTargetPath(args.Path); err != nil {
		return nil, err
	}
	if len(args.Content) > t.maxBytes {
		return nil, fmt.Errorf("content too large: %d bytes (max %d)", len(args.Content), t.maxBytes)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	fullPath, err := ResolvePath(repoRoot, args.Path)
	if err != nil {
		return nil, fmt.Errorf("resolve path: %w", err)
	}

	parent := filepath.Dir(fullPath)
	// Create parent directories when explicitly requested, and also when they
	// are missing. This keeps write_file robust for model calls that omit
	// create_dirs but target nested paths.
	if args.CreateDirs || parentMissing(parent) {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return nil, fmt.Errorf("create parent directories: %w", err)
		}
	}

	_, statErr := os.Stat(fullPath)
	exists := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("stat path: %w", statErr)
	}
	if !exists && strings.TrimSpace(args.Content) == "" {
		return nil, errors.New("content must not be empty when creating a new file")
	}
	if exists && !args.Overwrite {
		current, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			return nil, fmt.Errorf("read existing file %q: %w", args.Path, readErr)
		}
		if string(current) == args.Content {
			return WriteFileResult{
				Path:        args.Path,
				Bytes:       len(args.Content),
				Created:     false,
				Overwritten: false,
				Unchanged:   true,
			}, nil
		}
		return nil, fmt.Errorf("file %q already exists and overwrite=false", args.Path)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	if err := os.WriteFile(fullPath, []byte(args.Content), 0o644); err != nil {
		return nil, fmt.Errorf("write file: %w", err)
	}

	return WriteFileResult{
		Path:        args.Path,
		Bytes:       len(args.Content),
		Created:     !exists,
		Overwritten: exists,
		Unchanged:   false,
	}, nil
}

func parentMissing(parent string) bool {
	info, err := os.Stat(parent)
	if err == nil {
		return !info.IsDir()
	}
	return errors.Is(err, os.ErrNotExist)
}

func validateWriteTargetPath(path string) error {
	p := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return errors.New("path must not be empty")
	}
	if strings.Contains(p, "/") {
		return nil
	}
	if strings.Contains(p, ".") || strings.HasPrefix(p, ".") {
		return nil
	}
	switch strings.ToLower(p) {
	case "makefile", "dockerfile", "readme", "license", "notice", "changelog", "usage":
		return nil
	default:
		return fmt.Errorf("path %q is ambiguous; include an extension or nested path", path)
	}
}

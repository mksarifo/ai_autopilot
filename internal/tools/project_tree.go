package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"autopilot/internal/repo"
)

// ProjectTreeArgs defines arguments for the project_tree tool.
type ProjectTreeArgs struct {
	Path       string `json:"path,omitempty"`
	MaxDepth   int    `json:"max_depth,omitempty"`
	MaxEntries int    `json:"max_entries,omitempty"`
}

// ProjectTreeEntry is a single file or directory within a project tree listing.
type ProjectTreeEntry struct {
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Depth int    `json:"depth"`
}

// ProjectTreeResult is the structured output for project_tree.
type ProjectTreeResult struct {
	Base      string             `json:"base"`
	Entries   []ProjectTreeEntry `json:"entries"`
	Truncated bool               `json:"truncated"`
}

// ProjectTreeTool lists repository files while respecting .gitignore rules.
type ProjectTreeTool struct {
	maxEntries int
	maxDepth   int
}

func NewProjectTreeTool(maxEntries, maxDepth int) *ProjectTreeTool {
	if maxEntries <= 0 {
		maxEntries = 500
	}
	if maxDepth <= 0 {
		maxDepth = 6
	}
	return &ProjectTreeTool{maxEntries: maxEntries, maxDepth: maxDepth}
}

func (t *ProjectTreeTool) Name() string {
	return "project_tree"
}

var errTreeLimit = errors.New("project tree entry limit reached")

func (t *ProjectTreeTool) Call(ctx context.Context, repoRoot string, rawArgs json.RawMessage) (any, error) {
	var args ProjectTreeArgs
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("decode args: %w", err)
		}
	}
	if args.Path == "" {
		args.Path = "."
	}
	if args.MaxEntries <= 0 || args.MaxEntries > t.maxEntries {
		args.MaxEntries = t.maxEntries
	}
	if args.MaxDepth <= 0 || args.MaxDepth > t.maxDepth {
		args.MaxDepth = t.maxDepth
	}

	baseAbs, err := ResolvePath(repoRoot, args.Path)
	if err != nil {
		return nil, fmt.Errorf("resolve path: %w", err)
	}
	st, err := os.Stat(baseAbs)
	if err != nil {
		return nil, fmt.Errorf("stat base path: %w", err)
	}
	if !st.IsDir() {
		return nil, errors.New("path must be a directory")
	}

	matcher, err := repo.LoadIgnoreMatcher(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("load .gitignore: %w", err)
	}

	result := ProjectTreeResult{
		Base:    filepath.ToSlash(filepath.Clean(args.Path)),
		Entries: make([]ProjectTreeEntry, 0, min(args.MaxEntries, 64)),
	}

	walkErr := filepath.WalkDir(baseAbs, func(curr string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		relToBase, err := filepath.Rel(baseAbs, curr)
		if err != nil {
			return err
		}
		relToBase = filepath.ToSlash(relToBase)
		if relToBase == "." {
			return nil
		}

		depth := strings.Count(relToBase, "/") + 1
		if depth > args.MaxDepth {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		relToRepo, err := ToRepoRelative(repoRoot, curr)
		if err != nil {
			return err
		}
		if matcher.ShouldIgnore(relToRepo, d.IsDir()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		result.Entries = append(result.Entries, ProjectTreeEntry{
			Path:  relToRepo,
			IsDir: d.IsDir(),
			Depth: depth,
		})

		if len(result.Entries) >= args.MaxEntries {
			result.Truncated = true
			return errTreeLimit
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, errTreeLimit) {
		return nil, fmt.Errorf("walk project tree: %w", walkErr)
	}

	return result, nil
}

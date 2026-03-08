package repo

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"autopilot/internal/safeio"
)

// Package repo handles project root detection and repository-scoped helpers.

// Root represents a detected repository root.
type Root struct {
	Path string
}

// DetectRoot finds the repository root by walking up from startPath.
// Git roots are preferred over nested go.mod files. A go.mod file is used only
// when no Git root exists in an ancestor directory.
func DetectRoot(startPath string) (Root, error) {
	resolved, err := filepath.Abs(startPath)
	if err != nil {
		return Root{}, fmt.Errorf("resolve start path: %w", err)
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return Root{}, fmt.Errorf("stat start path: %w", err)
	}
	if !info.IsDir() {
		resolved = filepath.Dir(resolved)
	}

	var nearestGitRoot string
	var nearestGoModRoot string
	for {
		if nearestGitRoot == "" && isGitRoot(resolved) {
			nearestGitRoot = resolved
		}
		if nearestGoModRoot == "" && isGoModRoot(resolved) {
			nearestGoModRoot = resolved
		}
		parent := filepath.Dir(resolved)
		if parent == resolved {
			break
		}
		resolved = parent
	}
	if nearestGitRoot != "" {
		return Root{Path: nearestGitRoot}, nil
	}
	if nearestGoModRoot != "" {
		return Root{Path: nearestGoModRoot}, nil
	}
	return Root{}, errors.New("repository root not found")
}

func isGitRoot(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return true
	}
	return false
}

func isGoModRoot(dir string) bool {
	if st, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !st.IsDir() {
		return true
	}
	return false
}

// IgnoreMatcher evaluates .gitignore-like rules.
type IgnoreMatcher struct {
	patterns []ignorePattern
}

type ignorePattern struct {
	value    string
	negate   bool
	dirOnly  bool
	anchored bool
}

// LoadIgnoreMatcher reads .gitignore from the repository root.
func LoadIgnoreMatcher(repoRoot string) (*IgnoreMatcher, error) {
	matcher := &IgnoreMatcher{patterns: make([]ignorePattern, 0)}

	file, err := os.Open(filepath.Join(repoRoot, ".gitignore"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return matcher, nil
		}
		return nil, fmt.Errorf("open .gitignore: %w", err)
	}
	defer safeio.Close(file)

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p := parseIgnorePattern(line)
		if p.value == "" {
			continue
		}
		matcher.patterns = append(matcher.patterns, p)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read .gitignore: %w", err)
	}

	// Always suppress .git internals.
	matcher.patterns = append(matcher.patterns, ignorePattern{value: ".git", dirOnly: true})
	return matcher, nil
}

func parseIgnorePattern(line string) ignorePattern {
	p := ignorePattern{}
	if strings.HasPrefix(line, "!") {
		p.negate = true
		line = strings.TrimPrefix(line, "!")
	}
	if strings.HasPrefix(line, "/") {
		p.anchored = true
		line = strings.TrimPrefix(line, "/")
	}
	if strings.HasSuffix(line, "/") {
		p.dirOnly = true
		line = strings.TrimSuffix(line, "/")
	}
	p.value = filepath.ToSlash(strings.TrimSpace(line))
	return p
}

// ShouldIgnore determines whether a repository-relative path should be ignored.
func (m *IgnoreMatcher) ShouldIgnore(relPath string, isDir bool) bool {
	if m == nil {
		return false
	}
	relPath = filepath.ToSlash(filepath.Clean(relPath))
	relPath = strings.TrimPrefix(relPath, "./")
	if relPath == "." || relPath == "" {
		return false
	}

	ignored := false
	for _, p := range m.patterns {
		if p.matches(relPath, isDir) {
			ignored = !p.negate
		}
	}
	return ignored
}

func (p ignorePattern) matches(relPath string, isDir bool) bool {
	if p.value == "" {
		return false
	}

	if p.dirOnly {
		if p.anchored {
			if relPath == p.value || strings.HasPrefix(relPath, p.value+"/") {
				return true
			}
		}
		for _, seg := range strings.Split(relPath, "/") {
			if seg == "" {
				continue
			}
			if ok, _ := path.Match(p.value, seg); ok {
				return true
			}
		}
		return false
	}

	if p.anchored || strings.Contains(p.value, "/") {
		if ok, _ := path.Match(p.value, relPath); ok {
			return true
		}
	}

	base := path.Base(relPath)
	if ok, _ := path.Match(p.value, base); ok {
		return true
	}

	for _, seg := range strings.Split(relPath, "/") {
		if ok, _ := path.Match(p.value, seg); ok {
			return true
		}
	}

	// Directory-only patterns can suppress descendants by prefix.
	if isDir && strings.HasPrefix(relPath+"/", p.value+"/") {
		return true
	}

	return false
}

package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"autopilot/internal/repo"
	"autopilot/internal/safeio"
)

// RgSearchArgs are the structured arguments for the rg_search tool.
type RgSearchArgs struct {
	Pattern    string   `json:"pattern"`
	Glob       string   `json:"glob,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	MaxResults int      `json:"max_results,omitempty"`
}

// RgMatch represents a single match from ripgrep.
type RgMatch struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Text   string `json:"text"`
}

// RgSearchResult is the structured result of rg_search.
type RgSearchResult struct {
	Matches   []RgMatch `json:"matches"`
	Truncated bool      `json:"truncated"`
}

// RgSearchTool implements the rg_search tool using the ripgrep CLI.
type RgSearchTool struct {
	maxDuration time.Duration
}

func NewRgSearchTool(maxDuration time.Duration) *RgSearchTool {
	if maxDuration <= 0 {
		maxDuration = 10 * time.Second
	}
	return &RgSearchTool{maxDuration: maxDuration}
}

func (t *RgSearchTool) Name() string {
	return "rg_search"
}

func (t *RgSearchTool) Call(ctx context.Context, repoRoot string, rawArgs json.RawMessage) (any, error) {
	var args RgSearchArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, fmt.Errorf("decode args: %w", err)
	}
	if strings.TrimSpace(args.Pattern) == "" {
		return nil, errors.New("pattern must not be empty")
	}
	if args.MaxResults <= 0 {
		args.MaxResults = 200
	}

	rgCtx, cancel := context.WithTimeout(ctx, t.maxDuration)
	defer cancel()

	cmdArgs := []string{"--json", "--line-number", "--column", args.Pattern}
	if args.Glob != "" {
		cmdArgs = append(cmdArgs, "--glob", args.Glob)
	}

	if len(args.Paths) == 0 {
		cmdArgs = append(cmdArgs, ".")
	} else {
		for _, p := range args.Paths {
			if strings.TrimSpace(p) == "" {
				continue
			}
			if _, err := ResolvePath(repoRoot, p); err != nil {
				return nil, fmt.Errorf("invalid search path %q: %w", p, err)
			}
			cmdArgs = append(cmdArgs, p)
		}
		if len(cmdArgs) == 4 {
			cmdArgs = append(cmdArgs, ".")
		}
	}

	cmd := exec.CommandContext(rgCtx, "rg", cmdArgs...)
	cmd.Dir = repoRoot

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		if isExecutableNotFound(err) {
			return t.portableSearch(rgCtx, repoRoot, args)
		}
		return nil, fmt.Errorf("start rg: %w", err)
	}

	result := RgSearchResult{Matches: make([]RgMatch, 0, min(args.MaxResults, 32))}

	// Drain stderr so rg can't block on full pipe.
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
		}
	}()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		if len(result.Matches) >= args.MaxResults {
			result.Truncated = true
			cancel()
			break
		}
		if err := parseRipgrepJSONLine(scanner.Bytes(), &result); err != nil {
			continue
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, context.Canceled) {
		return nil, fmt.Errorf("scan rg output: %w", err)
	}

	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if errors.Is(rgCtx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("rg timed out after %s", t.maxDuration)
		}
		if errors.Is(rgCtx.Err(), context.Canceled) && result.Truncated {
			return result, nil
		}
		if errors.As(err, &exitErr) && len(result.Matches) == 0 {
			return result, nil
		}
		return nil, fmt.Errorf("rg failed: %w", err)
	}

	return result, nil
}

func isExecutableNotFound(err error) bool {
	if err == nil {
		return false
	}
	var execErr *exec.Error
	if errors.As(err, &execErr) && errors.Is(execErr.Err, exec.ErrNotFound) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "executable file not found")
}

var errSearchStopped = errors.New("search stopped")

func (t *RgSearchTool) portableSearch(ctx context.Context, repoRoot string, args RgSearchArgs) (RgSearchResult, error) {
	re, err := regexp.Compile(args.Pattern)
	if err != nil {
		return RgSearchResult{}, fmt.Errorf("compile pattern: %w", err)
	}
	matcher, err := repo.LoadIgnoreMatcher(repoRoot)
	if err != nil {
		return RgSearchResult{}, fmt.Errorf("load .gitignore: %w", err)
	}
	searchPaths := args.Paths
	if len(searchPaths) == 0 {
		searchPaths = []string{"."}
	}
	result := RgSearchResult{Matches: make([]RgMatch, 0, min(args.MaxResults, 32))}
	for _, rel := range searchPaths {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		default:
		}
		if strings.TrimSpace(rel) == "" {
			continue
		}
		root, err := ResolvePath(repoRoot, rel)
		if err != nil {
			return result, fmt.Errorf("invalid search path %q: %w", rel, err)
		}
		walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			relPath, err := ToRepoRelative(repoRoot, path)
			if err != nil {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if matcher.ShouldIgnore(relPath, d.IsDir()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == ".git" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if args.Glob != "" {
				match, globErr := filepath.Match(args.Glob, relPath)
				if globErr != nil {
					match = false
				}
				if !match {
					baseMatch, baseErr := filepath.Match(args.Glob, filepath.Base(relPath))
					if baseErr == nil {
						match = baseMatch
					}
				}
				if !match {
					return nil
				}
			}
			if isBinaryFile(path) {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return nil
			}
			defer safeio.Close(f)
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
			lineNum := 0
			for sc.Scan() {
				lineNum++
				line := sc.Text()
				loc := re.FindStringIndex(line)
				if loc == nil {
					continue
				}
				result.Matches = append(result.Matches, RgMatch{
					File:   filepath.ToSlash(relPath),
					Line:   lineNum,
					Column: loc[0] + 1,
					Text:   line,
				})
				if len(result.Matches) >= args.MaxResults {
					result.Truncated = true
					return errSearchStopped
				}
			}
			return nil
		})
		if walkErr != nil {
			if errors.Is(walkErr, errSearchStopped) {
				return result, nil
			}
			if errors.Is(walkErr, context.DeadlineExceeded) || errors.Is(walkErr, context.Canceled) {
				return result, walkErr
			}
			return result, fmt.Errorf("portable search failed: %w", walkErr)
		}
	}
	return result, nil
}

func isBinaryFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer safeio.Close(f)
	buf := make([]byte, 8192)
	n, err := f.Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	if n == 0 {
		return false
	}
	for _, b := range buf[:n] {
		if b == 0 {
			return true
		}
	}
	return false
}

// ripgrepJSONEvent is a minimal subset of the --json output schema.
type ripgrepJSONEvent struct {
	Type string           `json:"type"`
	Data ripgrepMatchData `json:"data"`
}

type ripgrepMatchData struct {
	Path struct {
		Text string `json:"text"`
	} `json:"path"`
	LineNumber int `json:"line_number"`
	Lines      struct {
		Text string `json:"text"`
	} `json:"lines"`
	Submatches []struct {
		Start int `json:"start"`
	} `json:"submatches"`
}

// parseRipgrepJSONLine extracts match data from a single ripgrep --json line.
func parseRipgrepJSONLine(line []byte, out *RgSearchResult) error {
	var ev ripgrepJSONEvent
	if err := json.Unmarshal(line, &ev); err != nil {
		return err
	}
	if ev.Type != "match" {
		return nil
	}
	if ev.Data.Path.Text == "" {
		return errors.New("missing path")
	}

	col := 0
	if len(ev.Data.Submatches) > 0 {
		col = ev.Data.Submatches[0].Start + 1
	}

	out.Matches = append(out.Matches, RgMatch{
		File:   ev.Data.Path.Text,
		Line:   ev.Data.LineNumber,
		Column: col,
		Text:   strings.TrimRight(ev.Data.Lines.Text, "\n"),
	})
	return nil
}

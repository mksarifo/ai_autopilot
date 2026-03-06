package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ApplyPatchArgs are the structured arguments for the apply_patch tool.
// The Diff field must contain a unified diff with one or more hunks.
type ApplyPatchArgs struct {
	Diff   string `json:"diff"`
	Apply  bool   `json:"apply"`             // if false, only a preview is returned
	DryRun bool   `json:"dry_run,omitempty"` // when true, behaves like Apply=false
}

// ApplyPatchHunkPreview describes a single hunk in a file for preview purposes.
type ApplyPatchHunkPreview struct {
	OldStart int      `json:"old_start"`
	OldLines int      `json:"old_lines"`
	NewStart int      `json:"new_start"`
	NewLines int      `json:"new_lines"`
	Lines    []string `json:"lines"` // raw hunk lines starting with ' ', '-', '+'
}

// ApplyPatchFilePreview describes all hunks affecting a single file.
type ApplyPatchFilePreview struct {
	Path  string                  `json:"path"`
	Hunks []ApplyPatchHunkPreview `json:"hunks"`
}

// ApplyPatchResult is the structured result of apply_patch.
type ApplyPatchResult struct {
	Files     []ApplyPatchFilePreview `json:"files"`
	Applied   bool                    `json:"applied"`
	Validated bool                    `json:"validated"`
}

// ApplyPatchTool implements the apply_patch tool.
type ApplyPatchTool struct {
	maxDiffSizeBytes int64
}

func NewApplyPatchTool(maxDiffSizeBytes int64) *ApplyPatchTool {
	if maxDiffSizeBytes <= 0 {
		maxDiffSizeBytes = 2 * 1024 * 1024 // 2 MiB default
	}
	return &ApplyPatchTool{maxDiffSizeBytes: maxDiffSizeBytes}
}

func (t *ApplyPatchTool) Name() string {
	return "apply_patch"
}

func (t *ApplyPatchTool) Call(ctx context.Context, repoRoot string, rawArgs json.RawMessage) (any, error) {
	var args ApplyPatchArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, fmt.Errorf("decode args: %w", err)
	}
	if strings.TrimSpace(args.Diff) == "" {
		return nil, errors.New("diff must not be empty")
	}

	if int64(len(args.Diff)) > t.maxDiffSizeBytes {
		return nil, fmt.Errorf("diff too large (>%d bytes)", t.maxDiffSizeBytes)
	}

	files, err := parseUnifiedDiff(args.Diff)
	if err != nil {
		return nil, fmt.Errorf("parse diff: %w", err)
	}

	for i := range files {
		resolved, err := ResolvePath(repoRoot, files[i].Path)
		if err != nil {
			return nil, fmt.Errorf("invalid path %q: %w", files[i].Path, err)
		}
		files[i].ResolvedPath = resolved
	}

	preview := buildPreview(files)
	result := ApplyPatchResult{Files: preview}

	if !args.Apply || args.DryRun {
		if err := validatePatch(ctx, files); err != nil {
			return nil, fmt.Errorf("validate patch: %w", err)
		}
		result.Validated = true
		return result, nil
	}

	if err := applyPatch(ctx, files); err != nil {
		return nil, err
	}
	result.Applied = true
	result.Validated = true
	return result, nil
}

func buildPreview(files []parsedDiff) []ApplyPatchFilePreview {
	preview := make([]ApplyPatchFilePreview, 0, len(files))
	for _, f := range files {
		fp := ApplyPatchFilePreview{
			Path:  f.Path,
			Hunks: make([]ApplyPatchHunkPreview, 0, len(f.Hunks)),
		}
		for _, h := range f.Hunks {
			fp.Hunks = append(fp.Hunks, ApplyPatchHunkPreview{
				OldStart: h.OldStart,
				OldLines: h.OldLines,
				NewStart: h.NewStart,
				NewLines: h.NewLines,
				Lines:    append([]string(nil), h.Lines...),
			})
		}
		preview = append(preview, fp)
	}
	return preview
}

// parsedDiff represents a parsed unified diff for a single file.
type parsedDiff struct {
	Path         string
	ResolvedPath string
	Hunks        []parsedHunk
}

type parsedHunk struct {
	OldStart int
	OldLines int
	NewStart int
	NewLines int
	Lines    []string // lines starting with ' ', '-', '+'
}

// parseUnifiedDiff parses a minimal subset of unified diff format.
// It supports hunks beginning with @@ -a,b +c,d @@ and lines starting with
// space, plus, or minus. It ignores leading "diff --git", "---", "+++" lines.
func parseUnifiedDiff(diff string) ([]parsedDiff, error) {
	var files []parsedDiff
	var current *parsedDiff
	var currentHunk *parsedHunk

	scanner := bufio.NewScanner(strings.NewReader(diff))
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		switch {
		case strings.HasPrefix(trimmed, "diff --git"):
			currentHunk = nil
		case strings.HasPrefix(trimmed, "--- "):
			// old path, ignored
		case strings.HasPrefix(trimmed, "+++") && !strings.HasPrefix(trimmed, "+++ /dev/null"):
			path := strings.TrimPrefix(trimmed, "+++ ")
			if len(path) > 2 && (strings.HasPrefix(path, "a/") || strings.HasPrefix(path, "b/")) {
				path = path[2:]
			}
			files = append(files, parsedDiff{Path: filepath.Clean(path)})
			current = &files[len(files)-1]
			currentHunk = nil
		case strings.HasPrefix(trimmed, "@@"):
			if current == nil {
				return nil, errors.New("hunk without file header")
			}
			h, err := parseHunkHeader(trimmed)
			if err != nil {
				return nil, err
			}
			current.Hunks = append(current.Hunks, h)
			currentHunk = &current.Hunks[len(current.Hunks)-1]
		default:
			if currentHunk == nil {
				continue
			}
			if line == "" {
				currentHunk.Lines = append(currentHunk.Lines, line)
				continue
			}
			switch line[0] {
			case ' ', '+', '-':
				currentHunk.Lines = append(currentHunk.Lines, line)
			default:
				return nil, fmt.Errorf("unsupported line in hunk: %q", line)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("no file hunks found in diff")
	}
	return files, nil
}

func parseHunkHeader(line string) (parsedHunk, error) {
	h := parsedHunk{}
	if !strings.HasPrefix(line, "@@") || !strings.HasSuffix(line, "@@") {
		return h, fmt.Errorf("invalid hunk header: %q", line)
	}
	trim := strings.TrimSuffix(strings.TrimPrefix(line, "@@"), "@@")
	trim = strings.TrimSpace(trim)
	parts := strings.Split(trim, " ")
	if len(parts) < 2 {
		return h, fmt.Errorf("invalid hunk header: %q", line)
	}
	oldRange := strings.TrimPrefix(parts[0], "-")
	newRange := strings.TrimPrefix(parts[1], "+")

	parseRange := func(r string) (start, length int, err error) {
		segs := strings.SplitN(r, ",", 2)
		start, err = strconv.Atoi(segs[0])
		if err != nil {
			return 0, 0, err
		}
		if len(segs) == 2 {
			length, err = strconv.Atoi(segs[1])
			if err != nil {
				return 0, 0, err
			}
		} else {
			length = 1
		}
		return start, length, nil
	}

	var err error
	if h.OldStart, h.OldLines, err = parseRange(oldRange); err != nil {
		return h, fmt.Errorf("parse old range %q: %w", oldRange, err)
	}
	if h.NewStart, h.NewLines, err = parseRange(newRange); err != nil {
		return h, fmt.Errorf("parse new range %q: %w", newRange, err)
	}
	return h, nil
}

// validatePatch checks that the diff hunks match current file contents
// without writing to disk.
func validatePatch(ctx context.Context, files []parsedDiff) error {
	for _, f := range files {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		data, err := os.ReadFile(f.ResolvedPath)
		if err != nil {
			return fmt.Errorf("read %s: %w", f.Path, err)
		}
		lines, _ := splitLinesWithMeta(string(data))
		if _, err := applyHunksToLines(lines, f.Hunks); err != nil {
			return fmt.Errorf("file %s: %w", f.Path, err)
		}
	}
	return nil
}

// applyPatch validates then writes updated files to disk.
func applyPatch(ctx context.Context, files []parsedDiff) error {
	for _, f := range files {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		data, err := os.ReadFile(f.ResolvedPath)
		if err != nil {
			return fmt.Errorf("read %s: %w", f.Path, err)
		}
		lines, trailingNewline := splitLinesWithMeta(string(data))
		newLines, err := applyHunksToLines(lines, f.Hunks)
		if err != nil {
			return fmt.Errorf("apply to %s: %w", f.Path, err)
		}
		updated := joinLinesWithMeta(newLines, trailingNewline)
		if err := os.WriteFile(f.ResolvedPath, []byte(updated), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", f.Path, err)
		}
	}
	return nil
}

// applyHunksToLines applies a sequence of hunks to an in-memory slice of lines.
func applyHunksToLines(lines []string, hunks []parsedHunk) ([]string, error) {
	out := make([]string, len(lines))
	copy(out, lines)

	offset := 0
	for _, h := range hunks {
		oldIdx := h.OldStart - 1 + offset
		if oldIdx < 0 || oldIdx > len(out) {
			return nil, fmt.Errorf("hunk start out of range")
		}

		idx := oldIdx
		for _, hl := range h.Lines {
			if hl == "" {
				continue
			}
			switch hl[0] {
			case ' ':
				if idx >= len(out) || out[idx] != hl[1:] {
					return nil, fmt.Errorf("context mismatch at line %d", idx+1)
				}
				idx++
			case '-':
				if idx >= len(out) || out[idx] != hl[1:] {
					return nil, fmt.Errorf("remove mismatch at line %d", idx+1)
				}
				out = append(out[:idx], out[idx+1:]...)
				offset--
			case '+':
				if idx < 0 || idx > len(out) {
					return nil, fmt.Errorf("add out of range at line %d", idx+1)
				}
				out = append(out[:idx], append([]string{hl[1:]}, out[idx:]...)...)
				idx++
				offset++
			default:
				return nil, fmt.Errorf("unsupported hunk line %q", hl)
			}
		}
	}
	return out, nil
}

func splitLinesWithMeta(s string) ([]string, bool) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	trailingNewline := strings.HasSuffix(s, "\n")
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return []string{}, trailingNewline
	}
	return strings.Split(s, "\n"), trailingNewline
}

func joinLinesWithMeta(lines []string, trailingNewline bool) string {
	if len(lines) == 0 {
		if trailingNewline {
			return "\n"
		}
		return ""
	}
	out := strings.Join(lines, "\n")
	if trailingNewline {
		out += "\n"
	}
	return out
}

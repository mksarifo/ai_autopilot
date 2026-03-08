package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"

	"autopilot/internal/safeio"
)

// ReadFileArgs are the structured arguments for the read_file tool.
type ReadFileArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset,omitempty"` // starting line (0-based)
	Limit  int    `json:"limit,omitempty"`  // maximum number of lines to return
}

// ReadFileResult is the structured result of read_file.
type ReadFileResult struct {
	Path       string   `json:"path"`
	Offset     int      `json:"offset"`
	Lines      []string `json:"lines"`
	TotalLines int      `json:"total_lines"`
	EOF        bool     `json:"eof"`
}

// ReadFileTool implements the read_file tool.
type ReadFileTool struct {
	maxLines int
	maxBytes int64
}

func NewReadFileTool(maxLines int) *ReadFileTool {
	if maxLines <= 0 {
		maxLines = 2000
	}
	return &ReadFileTool{maxLines: maxLines, maxBytes: 2 * 1024 * 1024}
}

func (t *ReadFileTool) Name() string {
	return "read_file"
}

func (t *ReadFileTool) Call(ctx context.Context, repoRoot string, rawArgs json.RawMessage) (any, error) {
	var args ReadFileArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, fmt.Errorf("decode args: %w", err)
	}
	if args.Path == "" {
		return nil, fmt.Errorf("path must not be empty")
	}
	if args.Offset < 0 {
		args.Offset = 0
	}
	if args.Limit <= 0 || args.Limit > t.maxLines {
		args.Limit = t.maxLines
	}

	fullPath, err := ResolvePath(repoRoot, args.Path)
	if err != nil {
		return nil, fmt.Errorf("resolve path: %w", err)
	}

	st, err := os.Stat(fullPath)
	if err != nil {
		return nil, fmt.Errorf("stat file: %w", err)
	}
	if st.Size() > t.maxBytes {
		return nil, fmt.Errorf("file too large: %d bytes (max %d)", st.Size(), t.maxBytes)
	}

	f, err := os.Open(fullPath)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer safeio.Close(f)

	result := ReadFileResult{
		Path:   args.Path,
		Offset: args.Offset,
		Lines:  make([]string, 0, args.Limit),
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	lineIdx := 0
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		if lineIdx >= args.Offset && len(result.Lines) < args.Limit {
			result.Lines = append(result.Lines, scanner.Text())
		}
		lineIdx++
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan file: %w", err)
	}

	result.TotalLines = lineIdx
	result.EOF = args.Offset+len(result.Lines) >= lineIdx
	return result, nil
}

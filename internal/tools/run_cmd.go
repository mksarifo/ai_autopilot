package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// RunCmdArgs contains structured arguments for the run_cmd tool.
type RunCmdArgs struct {
	Command        []string `json:"command"`
	Dir            string   `json:"dir,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
}

// RunCmdResult contains structured output for a command execution.
type RunCmdResult struct {
	Command         []string `json:"command"`
	ExitCode        int      `json:"exit_code"`
	StdoutLines     []string `json:"stdout_lines"`
	StderrLines     []string `json:"stderr_lines"`
	StdoutTruncated bool     `json:"stdout_truncated"`
	StderrTruncated bool     `json:"stderr_truncated"`
	DurationMS      int64    `json:"duration_ms"`
}

// RunCmdTool executes allowlisted commands inside the repository root.
type RunCmdTool struct {
	maxDuration   time.Duration
	allowlist     [][]string
	maxOutputLine int
}

func NewRunCmdTool(maxDuration time.Duration, allowlist [][]string, maxOutputLine int) *RunCmdTool {
	if maxDuration <= 0 {
		maxDuration = 15 * time.Second
	}
	if maxOutputLine <= 0 {
		maxOutputLine = 200
	}
	copied := make([][]string, 0, len(allowlist))
	for _, prefix := range allowlist {
		if len(prefix) == 0 {
			continue
		}
		p := make([]string, len(prefix))
		copy(p, prefix)
		copied = append(copied, p)
	}
	return &RunCmdTool{maxDuration: maxDuration, allowlist: copied, maxOutputLine: maxOutputLine}
}

func (t *RunCmdTool) Name() string {
	return "run_cmd"
}

func (t *RunCmdTool) Call(ctx context.Context, repoRoot string, rawArgs json.RawMessage) (any, error) {
	var args RunCmdArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, fmt.Errorf("decode args: %w", err)
	}
	if len(args.Command) == 0 || strings.TrimSpace(args.Command[0]) == "" {
		return nil, errors.New("command must not be empty")
	}
	if !t.isAllowed(args.Command) {
		return nil, fmt.Errorf("command %q is not allowed", strings.Join(args.Command, " "))
	}

	runTimeout := t.maxDuration
	if args.TimeoutSeconds > 0 {
		req := time.Duration(args.TimeoutSeconds) * time.Second
		if req < runTimeout {
			runTimeout = req
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	workDir := repoRoot
	if strings.TrimSpace(args.Dir) != "" {
		resolved, err := ResolvePath(repoRoot, args.Dir)
		if err != nil {
			return nil, fmt.Errorf("resolve dir: %w", err)
		}
		workDir = resolved
	}

	cmd := exec.CommandContext(runCtx, args.Command[0], args.Command[1:]...)
	cmd.Dir = workDir

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}

	result := RunCmdResult{
		Command:     append([]string(nil), args.Command...),
		StdoutLines: make([]string, 0, 16),
		StderrLines: make([]string, 0, 16),
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start command: %w", err)
	}

	started := time.Now()

	var mu sync.Mutex
	var wg sync.WaitGroup
	consume := func(r io.Reader, isStdout bool) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
		for sc.Scan() {
			mu.Lock()
			if isStdout {
				if len(result.StdoutLines) < t.maxOutputLine {
					result.StdoutLines = append(result.StdoutLines, sc.Text())
				} else {
					result.StdoutTruncated = true
				}
			} else {
				if len(result.StderrLines) < t.maxOutputLine {
					result.StderrLines = append(result.StderrLines, sc.Text())
				} else {
					result.StderrTruncated = true
				}
			}
			mu.Unlock()
		}
	}

	wg.Add(2)
	go consume(stdout, true)
	go consume(stderr, false)

	waitErr := cmd.Wait()
	wg.Wait()
	result.DurationMS = time.Since(started).Milliseconds()

	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			result.ExitCode = exitErr.ExitCode()
			if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				return result, fmt.Errorf("command timed out after %s", runTimeout)
			}
			return result, nil
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("command timed out after %s", runTimeout)
		}
		return nil, fmt.Errorf("run command: %w", waitErr)
	}

	result.ExitCode = 0
	return result, nil
}

func (t *RunCmdTool) isAllowed(command []string) bool {
	for _, prefix := range t.allowlist {
		if len(prefix) > len(command) {
			continue
		}
		matched := true
		for i := range prefix {
			if command[i] != prefix[i] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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
	executor      CommandExecutor
}

func NewRunCmdTool(maxDuration time.Duration, allowlist [][]string, maxOutputLine int) *RunCmdTool {
	return NewRunCmdToolWithExecutor(maxDuration, allowlist, maxOutputLine, NewHostCommandExecutor())
}

func NewRunCmdToolWithExecutor(maxDuration time.Duration, allowlist [][]string, maxOutputLine int, executor CommandExecutor) *RunCmdTool {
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
	if executor == nil {
		executor = NewHostCommandExecutor()
	}
	return &RunCmdTool{
		maxDuration:   maxDuration,
		allowlist:     copied,
		maxOutputLine: maxOutputLine,
		executor:      executor,
	}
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

	result, err := t.executor.Execute(runCtx, CommandExecution{
		Command:        args.Command,
		WorkDir:        workDir,
		MaxOutputLines: t.maxOutputLine,
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return result, fmt.Errorf("command timed out after %s", runTimeout)
		}
		return result, err
	}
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

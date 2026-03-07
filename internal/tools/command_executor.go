package tools

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

// CommandExecution describes one command invocation for a command executor.
type CommandExecution struct {
	Command        []string
	WorkDir        string
	MaxOutputLines int
}

// CommandExecutor executes shell commands for run_cmd.
type CommandExecutor interface {
	Execute(ctx context.Context, exec CommandExecution) (RunCmdResult, error)
}

// HostCommandExecutor executes commands directly on the host.
type HostCommandExecutor struct{}

// NewHostCommandExecutor returns the default host-backed command executor.
func NewHostCommandExecutor() CommandExecutor {
	return HostCommandExecutor{}
}

// Execute runs a command in the current host environment.
func (HostCommandExecutor) Execute(ctx context.Context, execReq CommandExecution) (RunCmdResult, error) {
	cmd := exec.CommandContext(ctx, execReq.Command[0], execReq.Command[1:]...)
	cmd.Dir = execReq.WorkDir

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return RunCmdResult{}, fmt.Errorf("stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return RunCmdResult{}, fmt.Errorf("stderr pipe: %w", err)
	}

	maxOutputLines := execReq.MaxOutputLines
	if maxOutputLines <= 0 {
		maxOutputLines = 200
	}

	result := RunCmdResult{
		Command:     append([]string(nil), execReq.Command...),
		StdoutLines: make([]string, 0, 16),
		StderrLines: make([]string, 0, 16),
	}
	if err := cmd.Start(); err != nil {
		return RunCmdResult{}, fmt.Errorf("start command: %w", err)
	}

	started := time.Now()
	var (
		mu        sync.Mutex
		wg        sync.WaitGroup
		scanErrMu sync.Mutex
		scanErr   error
	)

	recordScanErr := func(err error) {
		if err == nil {
			return
		}
		scanErrMu.Lock()
		defer scanErrMu.Unlock()
		if scanErr == nil {
			scanErr = err
		}
	}

	consume := func(r io.Reader, isStdout bool) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
		for sc.Scan() {
			mu.Lock()
			if isStdout {
				if len(result.StdoutLines) < maxOutputLines {
					result.StdoutLines = append(result.StdoutLines, sc.Text())
				} else {
					result.StdoutTruncated = true
				}
			} else {
				if len(result.StderrLines) < maxOutputLines {
					result.StderrLines = append(result.StderrLines, sc.Text())
				} else {
					result.StderrTruncated = true
				}
			}
			mu.Unlock()
		}
		if err := sc.Err(); err != nil {
			recordScanErr(err)
		}
	}

	wg.Add(2)
	go consume(stdout, true)
	go consume(stderr, false)

	waitErr := cmd.Wait()
	wg.Wait()
	result.DurationMS = time.Since(started).Milliseconds()

	scanErrMu.Lock()
	streamErr := scanErr
	scanErrMu.Unlock()
	if streamErr != nil {
		return result, fmt.Errorf("read command output: %w", streamErr)
	}

	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			result.ExitCode = exitErr.ExitCode()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return result, ctx.Err()
			}
			return result, nil
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return result, ctx.Err()
		}
		return result, fmt.Errorf("run command: %w", waitErr)
	}

	result.ExitCode = 0
	return result, nil
}

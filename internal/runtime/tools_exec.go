package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/logging"
	"autopilot/internal/tools"
)

func (r *Runtime) executeToolCall(ctx context.Context, p loopParams, spec agents.Spec, call *ToolCallEnvelope, events chan<- Event) (*ToolResultEnvelope, bool, error) {
	callName := normalizeToolName(call.Name)
	if callName != call.Name {
		events <- Event{
			Type:    EventTypeStatus,
			AgentID: p.AgentID,
			Message: fmt.Sprintf("normalized tool %q to %q", call.Name, callName),
		}
		r.logInfo(
			"tool_name_normalized",
			logging.F("agent", p.AgentID),
			logging.F("from", call.Name),
			logging.F("to", callName),
		)
	}
	if !isToolAllowed(spec.AllowedTools, callName) {
		return nil, false, errorf(
			ErrorCodeToolNotAllowed,
			"execute_tool_call",
			"tool %q is not allowed for agent %q (allowed: %s)",
			callName,
			spec.ID,
			formatToolList(spec.AllowedTools),
		)
	}
	if callName != "delegate_agent" {
		if _, ok := r.tools.Get(callName); !ok {
			return nil, false, errorf(
				ErrorCodeToolNotAllowed,
				"execute_tool_call",
				"tool %q is not available in runtime (registered: %s)",
				callName,
				formatToolList(r.tools.Names()),
			)
		}
	}
	if call.Args == nil {
		return nil, false, errorf(ErrorCodeToolArgs, "execute_tool_call", "tool_call missing args")
	}
	var err error
	normalizedArgs, err := normalizeToolCallArgsForTool(callName, *call.Args)
	if err != nil {
		return nil, false, wrap(ErrorCodeToolArgs, "execute_tool_call", err)
	}
	normalizedArgs, err = canonicalizeToolArgs(call.Name, normalizedArgs, p.Prompt, p.WorkspaceRel)
	if err != nil {
		return nil, false, wrap(ErrorCodeToolArgs, "execute_tool_call", err)
	}
	normalizedArgs, err = relativizeAbsoluteToolPaths(callName, normalizedArgs, p.WorkspaceRoot)
	if err != nil {
		return nil, false, wrap(ErrorCodeToolArgs, "execute_tool_call", err)
	}
	normalizedArgs, adjusted, err := alignToolArgsToWriteScope(callName, normalizedArgs, p.WriteScopePrefixes)
	if err != nil {
		return nil, false, wrap(ErrorCodeToolArgs, "execute_tool_call", err)
	}
	if adjusted {
		events <- Event{
			Type:    EventTypeStatus,
			AgentID: p.AgentID,
			Message: fmt.Sprintf("normalized %s path into allowed workflow scope", callName),
		}
	}
	if err := enforceWriteScope(callName, normalizedArgs, p.WriteScopePrefixes); err != nil {
		return nil, false, errorf(ErrorCodeToolNotAllowed, "execute_tool_call", "%v", err)
	}
	if err := enforceBlockedWriteScope(callName, normalizedArgs, p.BlockedWritePrefixes); err != nil {
		return nil, false, errorf(ErrorCodeToolNotAllowed, "execute_tool_call", "%v", err)
	}
	callCopy := *call
	callCopy.Name = callName
	callCopy.Args = &normalizedArgs

	var result any
	var writeSucceeded bool

	switch callCopy.Name {
	case "delegate_agent":
		if p.DisableDelegation {
			events <- Event{
				Type:    EventTypeStatus,
				AgentID: p.AgentID,
				Message: "delegate_agent is disabled for this workflow",
			}
			return nil, false, errorf(
				ErrorCodeToolNotAllowed,
				"execute_tool_call",
				"delegate_agent is disabled for this workflow",
			)
		}
		result, writeSucceeded, err = r.executeDelegateAgent(ctx, p, &callCopy, events)
	default:
		result, writeSucceeded, err = r.executeRegisteredTool(ctx, p, &callCopy, events)
	}
	if err != nil {
		if code, ok := ErrorCodeOf(err); ok {
			return nil, false, wrap(code, "execute_tool_call", err)
		}
		return nil, false, wrap(ErrorCodeToolExecution, "execute_tool_call", err)
	}

	resultBytes, err := json.Marshal(result)
	if err != nil {
		return nil, false, wrapf(ErrorCodeInternalEncoding, "execute_tool_call", err, "marshal tool result")
	}

	raw := json.RawMessage(resultBytes)
	return &ToolResultEnvelope{
		Type:   EnvelopeTypeToolResult,
		ID:     callCopy.ID,
		Name:   callCopy.Name,
		Result: &raw,
	}, writeSucceeded, nil
}

func (r *Runtime) executeRegisteredTool(ctx context.Context, p loopParams, call *ToolCallEnvelope, events chan<- Event) (any, bool, error) {
	tool, ok := r.tools.Get(call.Name)
	if !ok {
		return nil, false, errorf(ErrorCodeInternalInvariant, "execute_registered_tool", "tool %q is not registered", call.Name)
	}

	events <- Event{Type: EventTypeTool, AgentID: p.AgentID, ToolName: call.Name}
	r.logDebug(
		"tool_call",
		logging.F("agent", p.AgentID),
		logging.F("tool", call.Name),
		logging.F("id", call.ID),
	)
	if r.toolNeedsConfirmation(call.Name) {
		approved, err := r.confirmSensitiveToolCall(ctx, p, call, events)
		if err != nil {
			return nil, false, wrap(ErrorCodeToolConfirmation, "execute_registered_tool", err)
		}
		if !approved {
			return map[string]any{
				"tool":     call.Name,
				"id":       call.ID,
				"approved": false,
				"reason":   "rejected_by_user",
			}, false, nil
		}
	}

	if call.Name == "apply_patch" {
		return r.executeApplyPatchWithConfirmation(ctx, p, tool, call, events)
	}
	if call.Name == "write_file" {
		return r.executeWriteFileWithConflictRecovery(ctx, p, tool, call, events)
	}
	result, err := tool.Call(ctx, p.WorkspaceRoot, *call.Args)
	if err != nil {
		if call.Name == "project_tree" && strings.Contains(strings.ToLower(err.Error()), "stat base path") {
			fallbackArgs := json.RawMessage(`{}`)
			result, retryErr := tool.Call(ctx, p.WorkspaceRoot, fallbackArgs)
			if retryErr == nil {
				events <- Event{
					Type:    EventTypeStatus,
					AgentID: p.AgentID,
					Message: "project_tree path not found; retried from workspace root",
				}
				r.logWarn(
					"tool_error_recovery",
					logging.F("agent", p.AgentID),
					logging.F("tool", call.Name),
					logging.F("id", call.ID),
					logging.F("err", err),
					logging.F("recovery", "project_tree fallback to root"),
				)
				return result, false, nil
			}
		}
		return nil, false, wrap(ErrorCodeToolExecution, "execute_registered_tool", err)
	}
	return result, false, nil
}

func (r *Runtime) toolNeedsConfirmation(toolName string) bool {
	if r == nil || len(r.sensitiveTools) == 0 {
		return false
	}
	_, ok := r.sensitiveTools[strings.TrimSpace(strings.ToLower(toolName))]
	return ok
}

func (r *Runtime) confirmSensitiveToolCall(ctx context.Context, p loopParams, call *ToolCallEnvelope, events chan<- Event) (bool, error) {
	summary := sensitiveToolSummary(call.Name, call.Args)
	events <- Event{
		Type:      EventTypeToolConfirm,
		AgentID:   p.AgentID,
		ToolName:  call.Name,
		ConfirmID: call.ID,
		Message:   summary,
	}
	r.logInfo(
		"tool_confirm_requested",
		logging.F("agent", p.AgentID),
		logging.F("tool", call.Name),
		logging.F("id", call.ID),
		logging.F("summary", summary),
	)

	approved, err := r.waitForToolApproval(ctx, p.ToolApprovals, call.ID, call.Name)
	if err != nil {
		return false, err
	}
	if approved {
		r.logInfo(
			"tool_confirm_approved",
			logging.F("agent", p.AgentID),
			logging.F("tool", call.Name),
			logging.F("id", call.ID),
		)
	} else {
		r.logWarn(
			"tool_confirm_rejected",
			logging.F("agent", p.AgentID),
			logging.F("tool", call.Name),
			logging.F("id", call.ID),
		)
	}
	return approved, nil
}

func (r *Runtime) waitForToolApproval(ctx context.Context, approvals <-chan ToolApproval, callID, toolName string) (bool, error) {
	if approvals == nil {
		return false, errorf(ErrorCodeToolConfirmation, "wait_tool_approval", "tool approval channel is not available")
	}
	timer := time.NewTimer(r.toolConfirmTimeout)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-timer.C:
			return false, errorf(ErrorCodeToolConfirmation, "wait_tool_approval", "tool approval timed out after %s", r.toolConfirmTimeout)
		case d, ok := <-approvals:
			if !ok {
				return false, errorf(ErrorCodeToolConfirmation, "wait_tool_approval", "tool approval channel closed")
			}
			if d.ID != "" && d.ID != callID {
				continue
			}
			if strings.TrimSpace(d.Tool) != "" && !strings.EqualFold(strings.TrimSpace(d.Tool), strings.TrimSpace(toolName)) {
				continue
			}
			return d.Approve, nil
		}
	}
}

func sensitiveToolSummary(toolName string, args *json.RawMessage) string {
	toolName = strings.TrimSpace(strings.ToLower(toolName))
	if toolName == "run_cmd" && args != nil {
		var parsed tools.RunCmdArgs
		if err := json.Unmarshal(*args, &parsed); err == nil {
			cmd := strings.TrimSpace(strings.Join(parsed.Command, " "))
			if cmd == "" {
				cmd = "<empty>"
			}
			if strings.TrimSpace(parsed.Dir) == "" {
				return fmt.Sprintf("Confirm run_cmd: %s", cmd)
			}
			return fmt.Sprintf("Confirm run_cmd: %s (dir=%s)", cmd, strings.TrimSpace(parsed.Dir))
		}
	}
	return fmt.Sprintf("Confirm execution of sensitive tool %q", toolName)
}

func (r *Runtime) executeWriteFileWithConflictRecovery(ctx context.Context, p loopParams, tool tools.Tool, call *ToolCallEnvelope, events chan<- Event) (any, bool, error) {
	var args tools.WriteFileArgs
	argsDecoded := json.Unmarshal(*call.Args, &args) == nil
	if argsDecoded && p.State != nil {
		path := strings.TrimSpace(args.Path)
		if path != "" && args.Content != "" {
			if p.State.LastWriteAttempt == nil {
				p.State.LastWriteAttempt = make(map[string]writeAttempt)
			}
			p.State.LastWriteAttempt[p.AgentID] = writeAttempt{
				Path:    path,
				Content: args.Content,
			}
		}
	}
	if argsDecoded && strings.TrimSpace(args.Path) != "" {
		exists, err := workspaceFileExists(p.WorkspaceRoot, args.Path)
		if err != nil {
			return nil, false, err
		}
		if exists && args.Overwrite && !promptRequestsFullReplacement(p.Prompt) {
			return nil, false, fmt.Errorf(
				`unsafe overwrite blocked for existing file %q: prompt appears incremental; use apply_patch`,
				args.Path,
			)
		}
	}

	result, err := tool.Call(ctx, p.WorkspaceRoot, *call.Args)
	if err == nil {
		return result, true, nil
	}
	if argsDecoded && isMissingParentDirError(err) && strings.TrimSpace(args.Path) != "" && !args.CreateDirs {
		args.CreateDirs = true
		retryRaw, marshalErr := json.Marshal(args)
		if marshalErr != nil {
			return nil, false, err
		}
		events <- Event{
			Type:    EventTypeStatus,
			AgentID: p.AgentID,
			Message: fmt.Sprintf("auto-retrying write_file with create_dirs=true for %s", args.Path),
		}
		r.logWarn(
			"write_file_parent_recovery",
			logging.F("agent", p.AgentID),
			logging.F("path", args.Path),
		)
		retryResult, retryErr := tool.Call(ctx, p.WorkspaceRoot, retryRaw)
		if retryErr == nil {
			return retryResult, true, nil
		}
		err = retryErr
	}
	if !isWriteConflictError(err) {
		return nil, false, err
	}
	if p.State == nil {
		p.State = &sessionState{}
	}
	if p.State.WriteConflicts == nil {
		p.State.WriteConflicts = make(map[string]int)
	}

	if !argsDecoded {
		return nil, false, err
	}
	if strings.TrimSpace(args.Path) == "" || args.Overwrite {
		return nil, false, err
	}

	key := strings.ToLower(strings.TrimSpace(p.AgentID + "|" + args.Path))
	p.State.WriteConflicts[key]++
	if p.State.WriteConflicts[key] < 2 {
		return nil, false, err
	}
	if !promptRequestsFullReplacement(p.Prompt) {
		return nil, false, fmt.Errorf(
			`write_file conflict on existing file %q: use apply_patch for incremental edits`,
			args.Path,
		)
	}

	args.Overwrite = true
	retryRaw, marshalErr := json.Marshal(args)
	if marshalErr != nil {
		return nil, false, err
	}
	events <- Event{
		Type:    EventTypeStatus,
		AgentID: p.AgentID,
		Message: fmt.Sprintf("auto-retrying write_file with overwrite=true for %s after repeated conflict", args.Path),
	}
	r.logWarn(
		"write_file_conflict_recovery",
		logging.F("agent", p.AgentID),
		logging.F("path", args.Path),
		logging.F("attempt", p.State.WriteConflicts[key]),
	)
	retryResult, retryErr := tool.Call(ctx, p.WorkspaceRoot, retryRaw)
	if retryErr != nil {
		return nil, false, retryErr
	}
	return retryResult, true, nil
}

func isWriteConflictError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already exists") && strings.Contains(msg, "overwrite=false")
}

func isMissingParentDirError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "parent directory does not exist")
}

func workspaceFileExists(workspaceRoot, relPath string) (bool, error) {
	full, err := tools.ResolvePath(workspaceRoot, relPath)
	if err != nil {
		return false, fmt.Errorf("resolve path: %w", err)
	}
	info, statErr := os.Stat(full)
	if statErr == nil {
		return !info.IsDir(), nil
	}
	if errors.Is(statErr, os.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("stat path %q: %w", relPath, statErr)
}

func synthesizeApplyPatchDiffFromArgs(raw json.RawMessage, workspaceRoot string) (diff string, targetPath string, ok bool, err error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", "", false, nil
	}

	path := firstStringValue(obj, "path", "file_path", "filepath", "file", "target_path", "target", "name", "filename")
	content, contentFound := firstRawStringValue(obj, "content", "text", "body", "data", "new_content", "replacement")
	if strings.TrimSpace(path) == "" || !contentFound {
		return "", "", false, nil
	}

	fullPath, err := tools.ResolvePath(workspaceRoot, path)
	if err != nil {
		return "", "", false, fmt.Errorf("resolve apply_patch fallback path %q: %w", path, err)
	}
	previous, readErr := os.ReadFile(fullPath)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return "", "", false, fmt.Errorf("apply_patch fallback requires existing file %q; use write_file to create it", path)
		}
		return "", "", false, fmt.Errorf("read apply_patch fallback path %q: %w", path, readErr)
	}

	diff = buildFullFileReplacementUnifiedDiff(path, string(previous), content)
	if strings.TrimSpace(diff) == "" {
		return "", "", false, nil
	}
	return diff, path, true, nil
}

func synthesizeApplyPatchDiffFromLastWriteAttempt(state *sessionState, agentID, workspaceRoot string) (diff string, targetPath string, ok bool, err error) {
	if state == nil || state.LastWriteAttempt == nil {
		return "", "", false, nil
	}
	attempt, exists := state.LastWriteAttempt[agentID]
	if !exists {
		return "", "", false, nil
	}
	if strings.TrimSpace(attempt.Path) == "" || attempt.Content == "" {
		return "", "", false, nil
	}
	payload := map[string]any{
		"path":    attempt.Path,
		"content": attempt.Content,
	}
	raw, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return "", "", false, fmt.Errorf("marshal last write attempt fallback: %w", marshalErr)
	}
	return synthesizeApplyPatchDiffFromArgs(raw, workspaceRoot)
}

func buildFullFileReplacementUnifiedDiff(path, previous, next string) string {
	p := filepath.ToSlash(strings.TrimSpace(path))
	p = strings.TrimPrefix(p, "./")
	if p == "" {
		p = path
	}

	oldLines := splitForUnifiedDiff(previous)
	newLines := splitForUnifiedDiff(next)

	var b strings.Builder
	b.WriteString("--- a/")
	b.WriteString(p)
	b.WriteString("\n")
	b.WriteString("+++ b/")
	b.WriteString(p)
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf("@@ -1,%d +1,%d @@\n", len(oldLines), len(newLines)))
	for _, line := range oldLines {
		b.WriteString("-")
		b.WriteString(line)
		b.WriteString("\n")
	}
	for _, line := range newLines {
		b.WriteString("+")
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}

func splitForUnifiedDiff(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func isRecoverableApplyPatchError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(msg, "parse diff:") ||
		strings.Contains(msg, "diff must not be empty") ||
		strings.Contains(msg, "validate patch:") ||
		strings.Contains(msg, "context mismatch") ||
		strings.Contains(msg, "remove mismatch")
}

func (r *Runtime) recoverApplyPatchDiff(
	p loopParams,
	callArgs json.RawMessage,
	patchArgs tools.ApplyPatchArgs,
	events chan<- Event,
	reason string,
) (json.RawMessage, tools.ApplyPatchArgs, bool, error) {
	diff, targetPath, ok, err := synthesizeApplyPatchDiffFromArgs(callArgs, p.WorkspaceRoot)
	if err != nil {
		return nil, patchArgs, false, err
	}
	if !ok {
		diff, targetPath, ok, err = synthesizeApplyPatchDiffFromLastWriteAttempt(p.State, p.AgentID, p.WorkspaceRoot)
		if err != nil {
			return nil, patchArgs, false, err
		}
	}
	if !ok {
		return callArgs, patchArgs, false, nil
	}

	patchArgs.Diff = diff
	rebuilt, marshalErr := json.Marshal(patchArgs)
	if marshalErr != nil {
		return nil, patchArgs, false, fmt.Errorf("marshal synthesized apply_patch args: %w", marshalErr)
	}
	events <- Event{
		Type:    EventTypeStatus,
		AgentID: p.AgentID,
		Message: fmt.Sprintf("apply_patch %s; synthesized full-file diff for %s", strings.TrimSpace(reason), targetPath),
	}
	r.logWarn(
		"apply_patch_recovery",
		logging.F("agent", p.AgentID),
		logging.F("path", targetPath),
		logging.F("reason", strings.TrimSpace(reason)),
	)
	return rebuilt, patchArgs, true, nil
}

func (r *Runtime) executeApplyPatchWithConfirmation(ctx context.Context, p loopParams, tool tools.Tool, call *ToolCallEnvelope, events chan<- Event) (any, bool, error) {
	var patchArgs tools.ApplyPatchArgs
	if err := json.Unmarshal(*call.Args, &patchArgs); err != nil {
		return nil, false, fmt.Errorf("decode apply_patch args: %w", err)
	}
	callArgs := append(json.RawMessage(nil), (*call.Args)...)
	if strings.TrimSpace(patchArgs.Diff) == "" {
		var err error
		callArgs, patchArgs, _, err = r.recoverApplyPatchDiff(p, callArgs, patchArgs, events, "diff missing")
		if err != nil {
			return nil, false, err
		}
	}

	if !patchArgs.Apply || patchArgs.DryRun {
		preview, err := tool.Call(ctx, p.WorkspaceRoot, callArgs)
		return preview, false, err
	}

	previewArgs := patchArgs
	previewArgs.Apply = false
	previewArgs.DryRun = true
	previewRaw, err := json.Marshal(previewArgs)
	if err != nil {
		return nil, false, fmt.Errorf("marshal apply_patch preview args: %w", err)
	}

	preview, err := tool.Call(ctx, p.WorkspaceRoot, previewRaw)
	if err != nil && isRecoverableApplyPatchError(err) {
		var recovered bool
		callArgs, patchArgs, recovered, err = r.recoverApplyPatchDiff(p, callArgs, patchArgs, events, "preview invalid")
		if err != nil {
			return nil, false, err
		}
		if recovered {
			previewArgs = patchArgs
			previewArgs.Apply = false
			previewArgs.DryRun = true
			previewRaw, err = json.Marshal(previewArgs)
			if err != nil {
				return nil, false, fmt.Errorf("marshal apply_patch preview args: %w", err)
			}
			preview, err = tool.Call(ctx, p.WorkspaceRoot, previewRaw)
		}
	}
	if err != nil {
		return nil, false, fmt.Errorf("apply_patch preview failed: %w", err)
	}

	events <- Event{Type: EventTypePatchPreview, AgentID: p.AgentID, PatchID: call.ID, PatchPreview: preview}
	r.logInfo("patch_preview", logging.F("agent", p.AgentID), logging.F("patch_id", call.ID))
	approved, waitErr := r.waitForPatchDecision(ctx, p.PatchDecisions, call.ID)
	if waitErr != nil {
		return map[string]any{
			"approved": false,
			"reason":   waitErr.Error(),
			"preview":  preview,
		}, false, nil
	}
	if !approved {
		r.logInfo("patch_rejected", logging.F("agent", p.AgentID), logging.F("patch_id", call.ID))
		return map[string]any{
			"approved": false,
			"reason":   "rejected_by_user",
			"preview":  preview,
		}, false, nil
	}

	applied, err := tool.Call(ctx, p.WorkspaceRoot, callArgs)
	if err != nil && isRecoverableApplyPatchError(err) {
		var recovered bool
		callArgs, patchArgs, recovered, err = r.recoverApplyPatchDiff(p, callArgs, patchArgs, events, "apply invalid")
		if err != nil {
			return nil, false, err
		}
		if recovered {
			previewArgs = patchArgs
			previewArgs.Apply = false
			previewArgs.DryRun = true
			previewRaw, err = json.Marshal(previewArgs)
			if err != nil {
				return nil, false, fmt.Errorf("marshal apply_patch recovery preview args: %w", err)
			}
			preview, err = tool.Call(ctx, p.WorkspaceRoot, previewRaw)
			if err != nil {
				return nil, false, fmt.Errorf("apply_patch recovery preview failed: %w", err)
			}
			applied, err = tool.Call(ctx, p.WorkspaceRoot, callArgs)
		}
	}
	if err != nil {
		return nil, false, fmt.Errorf("apply_patch apply failed: %w", err)
	}
	r.logInfo("patch_applied", logging.F("agent", p.AgentID), logging.F("patch_id", call.ID))
	return map[string]any{
		"approved":     true,
		"preview":      preview,
		"apply_result": applied,
	}, true, nil
}

func (r *Runtime) waitForPatchDecision(ctx context.Context, decisions <-chan PatchDecision, patchID string) (bool, error) {
	if decisions == nil {
		return false, errorf(ErrorCodePatchConfirmation, "wait_patch_decision", "patch confirmation channel is not available")
	}
	timer := time.NewTimer(r.patchConfirmTimeout)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-timer.C:
			return false, errorf(ErrorCodePatchConfirmation, "wait_patch_decision", "patch confirmation timed out after %s", r.patchConfirmTimeout)
		case d, ok := <-decisions:
			if !ok {
				return false, errorf(ErrorCodePatchConfirmation, "wait_patch_decision", "patch confirmation channel closed")
			}
			if d.ID != "" && d.ID != patchID {
				continue
			}
			return d.Approve, nil
		}
	}
}

func (r *Runtime) executeDelegateAgent(ctx context.Context, p loopParams, call *ToolCallEnvelope, events chan<- Event) (any, bool, error) {
	if p.Depth >= r.maxDelegateDepth {
		return nil, false, errorf(ErrorCodeDelegateLoop, "execute_delegate_agent", "delegate depth exceeded (max %d)", r.maxDelegateDepth)
	}

	var rawArgs map[string]any
	if err := json.Unmarshal(*call.Args, &rawArgs); err != nil {
		return nil, false, wrapf(ErrorCodeDelegateInput, "execute_delegate_agent", err, "decode delegate_agent args")
	}
	args := delegateAgentArgs{
		AgentID: firstStringValue(rawArgs, "agent_id", "agent", "agentid", "target_agent", "delegate_to", "to"),
		Prompt:  firstStringValue(rawArgs, "prompt", "task", "instruction", "message", "input", "query", "request"),
	}
	if args.Prompt == "" {
		args.Prompt = strings.TrimSpace(p.Prompt)
	}
	if args.AgentID == "" {
		if inferred := r.inferDelegateAgentID(args.Prompt, p.Prompt); inferred != "" {
			args.AgentID = inferred
			r.logWarn(
				"delegate_args_recovery",
				logging.F("agent", p.AgentID),
				logging.F("tool", call.Name),
				logging.F("id", call.ID),
				logging.F("inferred_agent", args.AgentID),
			)
			events <- Event{
				Type:    EventTypeStatus,
				AgentID: p.AgentID,
				Message: fmt.Sprintf("delegate_agent missing agent_id; inferred %s", args.AgentID),
			}
		}
	}
	if args.AgentID == "" {
		return nil, false, errorf(ErrorCodeDelegateInput, "execute_delegate_agent", "delegate_agent requires agent_id")
	}
	if args.Prompt == "" {
		return nil, false, errorf(ErrorCodeDelegateInput, "execute_delegate_agent", "delegate_agent requires prompt")
	}
	targetSpec, ok := r.agents[args.AgentID]
	if !ok {
		if fallback := r.pickAvailableDelegateAgent(
			agents.AgentEditor,
			agents.AgentArchitect,
			agents.AgentTester,
			agents.AgentReviewer,
			agents.AgentSecurityAnalyst,
		); fallback != "" {
			events <- Event{
				Type:    EventTypeStatus,
				AgentID: p.AgentID,
				Message: fmt.Sprintf("delegate target %q is undefined; using %q", args.AgentID, fallback),
			}
			r.logWarn(
				"delegate_target_recovery",
				logging.F("agent", p.AgentID),
				logging.F("requested_agent", args.AgentID),
				logging.F("fallback_agent", fallback),
			)
			args.AgentID = fallback
			targetSpec = r.agents[args.AgentID]
		} else {
			return nil, false, errorf(ErrorCodeDelegateInput, "execute_delegate_agent", "delegate target agent %q is not defined", args.AgentID)
		}
	}
	if _, err := r.ResolveEffectiveModelChain(args.AgentID); err != nil {
		return nil, false, wrap(ErrorCodeInvalidInput, "execute_delegate_agent", err)
	}
	if p.State == nil {
		p.State = &sessionState{
			Strikes:               make(map[string]int),
			SkipNotified:          make(map[string]bool),
			DelegateAttempts:      make(map[string]int),
			DelegateFailures:      make(map[string]string),
			DelegateResults:       make(map[string]loopResult),
			DelegateSuccessInLoop: make(map[string]loopResult),
			LastToolError:         make(map[string]string),
			ToolErrorCounts:       make(map[string]int),
			WriteConflicts:        make(map[string]int),
			LastWriteAttempt:      make(map[string]writeAttempt),
			ModelSuccesses:        make(map[string]int),
		}
	}
	if p.State.DelegateAttempts == nil {
		p.State.DelegateAttempts = make(map[string]int)
	}
	if p.State.DelegateFailures == nil {
		p.State.DelegateFailures = make(map[string]string)
	}
	if p.State.DelegateResults == nil {
		p.State.DelegateResults = make(map[string]loopResult)
	}
	if p.State.DelegateSuccessInLoop == nil {
		p.State.DelegateSuccessInLoop = make(map[string]loopResult)
	}
	if p.State.LastToolError == nil {
		p.State.LastToolError = make(map[string]string)
	}
	if p.State.WriteConflicts == nil {
		p.State.WriteConflicts = make(map[string]int)
	}
	if p.State.LastWriteAttempt == nil {
		p.State.LastWriteAttempt = make(map[string]writeAttempt)
	}
	if p.State.ModelSuccesses == nil {
		p.State.ModelSuccesses = make(map[string]int)
	}
	if strings.TrimSpace(p.LoopID) == "" {
		p.State.NextLoopID++
		p.LoopID = fmt.Sprintf("%s#%d#%d", p.AgentID, p.Depth, p.State.NextLoopID)
	}
	pairKey := delegatePairKey(p.AgentID, args.AgentID)
	loopTargetKey := p.LoopID + "->" + strings.ToLower(strings.TrimSpace(args.AgentID))
	if cachedLoop, ok := p.State.DelegateSuccessInLoop[loopTargetKey]; ok {
		events <- Event{
			Type:    EventTypeStatus,
			AgentID: p.AgentID,
			Message: fmt.Sprintf("delegate target %s already succeeded in this loop; reusing result", args.AgentID),
		}
		return map[string]any{
			"agent_id":        args.AgentID,
			"final":           cachedLoop.FinalContent,
			"write_succeeded": cachedLoop.WriteSucceeded,
			"cached":          true,
		}, cachedLoop.WriteSucceeded, nil
	}
	promptKey := delegatePromptKey(args.Prompt)
	delegateKey := pairKey + "|" + promptKey
	if cached, ok := p.State.DelegateResults[delegateKey]; ok {
		events <- Event{
			Type:    EventTypeStatus,
			AgentID: p.AgentID,
			Message: fmt.Sprintf("reusing successful delegate result for %s", args.AgentID),
		}
		return map[string]any{
			"agent_id":        args.AgentID,
			"final":           cached.FinalContent,
			"write_succeeded": cached.WriteSucceeded,
			"cached":          true,
		}, cached.WriteSucceeded, nil
	}
	p.State.DelegateAttempts[pairKey]++
	if p.State.DelegateAttempts[pairKey] > r.maxRepeatDelegations {
		return nil, false, wrapf(
			ErrorCodeDelegateLoop,
			"execute_delegate_agent",
			fmt.Errorf("%w for %s after %d attempts", errDelegateLoopDetected, args.AgentID, p.State.DelegateAttempts[pairKey]),
			"delegate loop detected",
		)
	}
	delegatePrompt := args.Prompt
	delegateNeedsWrite := requiresWriteTools(args.Prompt, p.History)
	editorHasWriteTools := isToolAllowed(targetSpec.AllowedTools, "write_file") || isToolAllowed(targetSpec.AllowedTools, "apply_patch")
	if args.AgentID == agents.AgentEditor && delegateNeedsWrite && editorHasWriteTools {
		delegatePrompt += "\n\nWrite constraints: when calling write_file, args must include non-empty " +
			`"path"` + " and " + `"content"` + ". Do not emit empty path."
	}
	if prevFailure := strings.TrimSpace(p.State.DelegateFailures[pairKey]); prevFailure != "" {
		delegatePrompt += "\n\nPrevious attempt failed with: " + prevFailure + "\n" +
			"Do not repeat the same failing tool call. If write_file failed because the file exists, " +
			"use overwrite=true for full replacement or use apply_patch with a non-empty diff " +
			"(or provide path+content so runtime can synthesize the diff)."
	}

	events <- Event{Type: EventTypeStatus, AgentID: p.AgentID, Message: fmt.Sprintf("delegating to %s", args.AgentID)}
	r.logInfo(
		"delegate",
		logging.F("from_agent", p.AgentID),
		logging.F("to_agent", args.AgentID),
		logging.F("depth", p.Depth+1),
	)
	childHistory := isolateDelegateHistory(p.History)
	childResult, err := r.runAgentLoop(ctx, loopParams{
		AgentID:              args.AgentID,
		Prompt:               delegatePrompt,
		Depth:                p.Depth + 1,
		LoopID:               "",
		WorkspaceRel:         p.WorkspaceRel,
		WorkspaceRoot:        p.WorkspaceRoot,
		History:              childHistory,
		PatchDecisions:       p.PatchDecisions,
		ToolApprovals:        p.ToolApprovals,
		AutoReflect:          p.AutoReflect,
		DisableDelegation:    p.DisableDelegation,
		DisableTools:         p.DisableTools,
		WriteScopePrefixes:   p.WriteScopePrefixes,
		BlockedWritePrefixes: p.BlockedWritePrefixes,
		State:                p.State,
	}, events)
	if err != nil {
		failure := strings.TrimSpace(err.Error())
		if lastToolErr := strings.TrimSpace(p.State.LastToolError[args.AgentID]); lastToolErr != "" {
			failure = lastToolErr
		}
		p.State.DelegateFailures[pairKey] = failure
		return nil, false, wrap(ErrorCodeToolExecution, "execute_delegate_agent", err)
	}
	delete(p.State.DelegateFailures, pairKey)
	p.State.DelegateResults[delegateKey] = childResult
	p.State.DelegateSuccessInLoop[loopTargetKey] = childResult
	p.State.DelegateAttempts[pairKey] = 0
	delete(p.State.LastToolError, args.AgentID)

	return map[string]any{
		"agent_id":        args.AgentID,
		"final":           childResult.FinalContent,
		"write_succeeded": childResult.WriteSucceeded,
	}, childResult.WriteSucceeded, nil
}

func normalizeToolCallArgsForTool(toolName string, raw json.RawMessage) (json.RawMessage, error) {
	normalized, err := normalizeToolCallArgs(raw)
	if err == nil {
		return normalized, nil
	}

	payload, ok := extractWrappedJSONString(raw)
	if !ok {
		return nil, err
	}
	payload = strings.TrimSpace(payload)
	if payload == "" {
		if stripped, strippedOK := stripWrappedJSONField(raw); strippedOK {
			switch toolName {
			case "read_file", "project_tree":
				// Allow canonicalizers to infer missing fields (for example
				// read_file path from prompt) instead of hard-failing on
				// empty schema-wrapper payloads.
				return stripped, nil
			}
		}
		return nil, err
	}

	switch toolName {
	case "write_file":
		rebuilt, marshalErr := json.Marshal(map[string]any{"content": payload})
		if marshalErr == nil {
			return rebuilt, nil
		}
	case "apply_patch":
		rebuilt, marshalErr := json.Marshal(map[string]any{"diff": payload})
		if marshalErr == nil {
			return rebuilt, nil
		}
	case "read_file":
		if inferred := inferStandalonePathPayload(payload); inferred != "" {
			rebuilt, marshalErr := json.Marshal(map[string]any{"path": inferred})
			if marshalErr == nil {
				return rebuilt, nil
			}
		}
		if inferred, ok := inferPathFromPrompt(payload); ok {
			rebuilt, marshalErr := json.Marshal(map[string]any{"path": inferred})
			if marshalErr == nil {
				return rebuilt, nil
			}
		}
		// Let canonicalizers infer path from prompt hint when wrapper payload is prose.
		return json.RawMessage(`{}`), nil
	case "project_tree":
		if inferred := inferStandalonePathPayload(payload); inferred != "" {
			rebuilt, marshalErr := json.Marshal(map[string]any{"path": inferred})
			if marshalErr == nil {
				return rebuilt, nil
			}
		}
		if inferred, ok := inferPathFromPrompt(payload); ok {
			rebuilt, marshalErr := json.Marshal(map[string]any{"path": inferred})
			if marshalErr == nil {
				return rebuilt, nil
			}
		}
		// project_tree defaults path to ".", so tolerate free-form wrapper payloads.
		return json.RawMessage(`{}`), nil
	}
	return nil, err
}

func extractWrappedJSONString(raw json.RawMessage) (string, bool) {
	var obj map[string]json.RawMessage
	if unmarshalErr := json.Unmarshal(raw, &obj); unmarshalErr != nil {
		return "", false
	}
	encoded, ok := obj["json"]
	if !ok {
		return "", false
	}
	var payload string
	if unmarshalErr := json.Unmarshal(encoded, &payload); unmarshalErr != nil {
		return "", false
	}
	return payload, true
}

func stripWrappedJSONField(raw json.RawMessage) (json.RawMessage, bool) {
	var obj map[string]json.RawMessage
	if unmarshalErr := json.Unmarshal(raw, &obj); unmarshalErr != nil {
		return nil, false
	}
	if _, ok := obj["json"]; !ok {
		return nil, false
	}
	delete(obj, "json")
	if len(obj) == 0 {
		return json.RawMessage(`{}`), true
	}
	rebuilt, marshalErr := json.Marshal(obj)
	if marshalErr != nil {
		return nil, false
	}
	return rebuilt, true
}

func enforceWriteScope(toolName string, args json.RawMessage, prefixes []string) error {
	if len(prefixes) == 0 {
		return nil
	}
	switch toolName {
	case "write_file":
		path, err := extractWritePath(args)
		if err != nil {
			return err
		}
		return ensurePathInPrefixes(path, prefixes)
	case "apply_patch":
		paths, err := extractApplyPatchPaths(args)
		if err != nil {
			return err
		}
		for _, p := range paths {
			if err := ensurePathInPrefixes(p, prefixes); err != nil {
				return err
			}
		}
	}
	return nil
}

func enforceBlockedWriteScope(toolName string, args json.RawMessage, blocked []string) error {
	if len(blocked) == 0 {
		return nil
	}
	switch toolName {
	case "write_file":
		path, err := extractWritePath(args)
		if err != nil {
			return err
		}
		if isPathInPrefixes(path, blocked) {
			return fmt.Errorf("path %q is blocked for writes: [%s]", path, strings.Join(blocked, ", "))
		}
	case "apply_patch":
		paths, err := extractApplyPatchPaths(args)
		if err != nil {
			return err
		}
		for _, p := range paths {
			if isPathInPrefixes(p, blocked) {
				return fmt.Errorf("path %q is blocked for writes: [%s]", p, strings.Join(blocked, ", "))
			}
		}
	}
	return nil
}

func extractWritePath(args json.RawMessage) (string, error) {
	var obj map[string]any
	if err := json.Unmarshal(args, &obj); err != nil {
		return "", fmt.Errorf("decode write_file args: %w", err)
	}
	path, _ := obj["path"].(string)
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("write_file path is required and must stay within allowed write scope")
	}
	return path, nil
}

func extractApplyPatchPaths(args json.RawMessage) ([]string, error) {
	var obj map[string]any
	if err := json.Unmarshal(args, &obj); err != nil {
		return nil, fmt.Errorf("decode apply_patch args: %w", err)
	}
	diff, _ := obj["diff"].(string)
	diff = strings.TrimSpace(diff)
	if diff == "" {
		return nil, nil
	}
	paths := make([]string, 0, 4)
	seen := map[string]struct{}{}
	for _, line := range strings.Split(strings.ReplaceAll(diff, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "+++ ") {
			continue
		}
		p := strings.TrimSpace(strings.TrimPrefix(line, "+++ "))
		if p == "" || p == "/dev/null" {
			continue
		}
		if len(p) > 2 && (strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/")) {
			p = p[2:]
		}
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

func ensurePathInPrefixes(path string, prefixes []string) error {
	p := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return fmt.Errorf("path %q is outside allowed write scope: [%s]", path, strings.Join(prefixes, ", "))
	}
	if strings.HasPrefix(p, "../") || strings.Contains(p, "/../") {
		return fmt.Errorf("path %q is outside allowed write scope: [%s]", path, strings.Join(prefixes, ", "))
	}

	for _, prefix := range prefixes {
		prefix = filepath.ToSlash(filepath.Clean(strings.TrimSpace(prefix)))
		prefix = strings.TrimPrefix(prefix, "./")
		prefix = strings.Trim(prefix, "/")
		if prefix == "" || prefix == "." {
			return nil
		}
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return nil
		}
	}
	return fmt.Errorf("path %q is outside allowed write scope: [%s]", path, strings.Join(prefixes, ", "))
}

func isPathInPrefixes(path string, prefixes []string) bool {
	p := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return false
	}
	for _, prefix := range prefixes {
		pr := filepath.ToSlash(filepath.Clean(strings.TrimSpace(prefix)))
		pr = strings.TrimPrefix(pr, "./")
		pr = strings.Trim(pr, "/")
		if pr == "" || pr == "." {
			return true
		}
		if p == pr || strings.HasPrefix(p, pr+"/") {
			return true
		}
		if strings.HasPrefix(pr, ".") {
			alias := strings.TrimPrefix(pr, ".")
			if alias != "" && (p == alias || strings.HasPrefix(p, alias+"/")) {
				return true
			}
		}
	}
	return false
}

func relativizeAbsoluteToolPaths(toolName string, raw json.RawMessage, workspaceRoot string) (json.RawMessage, error) {
	if strings.TrimSpace(workspaceRoot) == "" {
		return raw, nil
	}
	switch toolName {
	case "read_file", "write_file", "apply_patch":
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, fmt.Errorf("decode %s args: %w", toolName, err)
		}
		path, _ := obj["path"].(string)
		rel, changed, err := absolutetoRepoRelative(path, workspaceRoot)
		if err != nil {
			return nil, err
		}
		if changed {
			obj["path"] = rel
			rebuilt, err := json.Marshal(obj)
			if err != nil {
				return nil, fmt.Errorf("encode %s args: %w", toolName, err)
			}
			return rebuilt, nil
		}
	case "rg_search":
		var args struct {
			Pattern    string   `json:"pattern"`
			Glob       string   `json:"glob,omitempty"`
			Paths      []string `json:"paths,omitempty"`
			MaxResults int      `json:"max_results,omitempty"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, fmt.Errorf("decode rg_search args: %w", err)
		}
		changed := false
		for i, p := range args.Paths {
			rel, pathChanged, err := absolutetoRepoRelative(p, workspaceRoot)
			if err != nil {
				return nil, err
			}
			if pathChanged {
				args.Paths[i] = rel
				changed = true
			}
		}
		if changed {
			rebuilt, err := json.Marshal(args)
			if err != nil {
				return nil, fmt.Errorf("encode rg_search args: %w", err)
			}
			return rebuilt, nil
		}
	}
	return raw, nil
}

func absolutetoRepoRelative(path, workspaceRoot string) (string, bool, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return path, false, nil
	}
	if !filepath.IsAbs(path) {
		return path, false, nil
	}
	rel, err := tools.ToRepoRelative(workspaceRoot, path)
	if err != nil {
		return "", false, fmt.Errorf("absolute path %q is outside workspace", path)
	}
	return rel, true, nil
}

func alignToolArgsToWriteScope(toolName string, raw json.RawMessage, prefixes []string) (json.RawMessage, bool, error) {
	if len(prefixes) == 0 {
		return raw, false, nil
	}
	switch toolName {
	case "write_file":
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, false, fmt.Errorf("decode write_file args: %w", err)
		}
		changed := false
		path, _ := obj["path"].(string)
		normalized, pathChanged := alignPathToPrefixes(path, prefixes)
		if pathChanged {
			obj["path"] = normalized
			changed = true
		}
		if _, ok := obj["overwrite"]; !ok {
			obj["overwrite"] = true
			changed = true
		}
		if _, ok := obj["create_dirs"]; !ok {
			obj["create_dirs"] = true
			changed = true
		}
		if !changed {
			return raw, false, nil
		}
		rebuilt, err := json.Marshal(obj)
		if err != nil {
			return nil, false, fmt.Errorf("encode write_file args: %w", err)
		}
		return rebuilt, true, nil
	case "apply_patch":
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, false, fmt.Errorf("decode apply_patch args: %w", err)
		}
		changed := false
		if path, ok := obj["path"].(string); ok {
			if normalized, pathChanged := alignPathToPrefixes(path, prefixes); pathChanged {
				obj["path"] = normalized
				changed = true
			}
		}
		if !changed {
			return raw, false, nil
		}
		rebuilt, err := json.Marshal(obj)
		if err != nil {
			return nil, false, fmt.Errorf("encode apply_patch args: %w", err)
		}
		return rebuilt, true, nil
	default:
		return raw, false, nil
	}
}

func alignPathToPrefixes(path string, prefixes []string) (string, bool) {
	p := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return path, false
	}
	for _, prefix := range prefixes {
		pr := filepath.ToSlash(filepath.Clean(strings.TrimSpace(prefix)))
		pr = strings.TrimPrefix(pr, "./")
		pr = strings.Trim(pr, "/")
		if pr == "" || pr == "." {
			return p, false
		}
		if p == pr || strings.HasPrefix(p, pr+"/") {
			return p, false
		}
		if !strings.HasPrefix(pr, ".") {
			continue
		}
		alias := strings.TrimPrefix(pr, ".")
		if alias == "" {
			continue
		}
		if p == alias || strings.HasPrefix(p, alias+"/") {
			return "." + p, true
		}
	}
	return p, false
}

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"autopilot/internal/agents"
	"autopilot/internal/logging"
	"autopilot/internal/models"
)

func (r *Runtime) runAgentLoop(ctx context.Context, p loopParams, events chan<- Event) (loopResult, error) {
	spec, ok := r.agents[p.AgentID]
	if !ok {
		return loopResult{}, errorf(ErrorCodeUnknownAgent, "run_loop", "unknown agent %q", p.AgentID)
	}

	chain, err := r.ResolveEffectiveModelChain(p.AgentID)
	if err != nil {
		return loopResult{}, wrap(ErrorCodeInvalidInput, "run_loop", err)
	}

	maxSteps := spec.MaxSteps
	if maxSteps <= 0 {
		maxSteps = r.defaultMaxSteps
	}
	stepTimeout := spec.StepTimeout
	if stepTimeout <= 0 {
		stepTimeout = r.defaultStepTimeout
	}
	if strings.TrimSpace(p.WorkspaceRel) == "" {
		p.WorkspaceRel = "."
	}
	if strings.TrimSpace(p.WorkspaceRoot) == "" {
		p.WorkspaceRoot = r.repoRoot
	}

	events <- Event{Type: EventTypeAgentSwitch, AgentID: p.AgentID, Message: fmt.Sprintf("agent=%s depth=%d", p.AgentID, p.Depth)}

	messages := make([]models.Message, 0, 2+len(p.History))
	messages = append(messages, models.Message{Role: models.RoleSystem, Content: spec.SystemPrompt})
	messages = append(messages, models.Message{
		Role:    models.RoleSystem,
		Content: r.toolGuardrailPrompt(p.AgentID, spec.AllowedTools),
	})
	messages = append(messages, p.History...)
	messages = append(messages, models.Message{Role: models.RoleUser, Content: p.Prompt})
	writeIntent := requiresWriteTools(p.Prompt, p.History)
	if p.DisableTools {
		// Clarification/review workflows intentionally disable tools; write intent
		// enforcement must not block final responses in those sessions.
		writeIntent = false
	}
	madeWriteToolCall := false
	nudgedForWrite := false
	finalSelfChecked := !p.AutoReflect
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
	if p.State.Strikes == nil {
		p.State.Strikes = make(map[string]int)
	}
	if p.State.SkipNotified == nil {
		p.State.SkipNotified = make(map[string]bool)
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
	if p.State.ToolErrorCounts == nil {
		p.State.ToolErrorCounts = make(map[string]int)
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

	for step := 0; step < maxSteps; step++ {
		select {
		case <-ctx.Done():
			return loopResult{}, ctx.Err()
		default:
		}

		activeChain := r.filterEligibleModelChain(chain, p.State.Strikes, p.State.SkipNotified, p.AgentID, events)
		if len(activeChain) == 0 {
			return loopResult{}, errorf(ErrorCodeModelRouting, "run_loop", "all model targets skipped by strike policy for agent %s", p.AgentID)
		}

		modelCtx, modelCancel := context.WithTimeout(ctx, stepTimeout)
		selection, err := r.router.Stream(modelCtx, activeChain, models.Request{
			Messages:          messages,
			FirstTokenTimeout: r.firstTokenTimeout,
			ResponseFormat:    strictEnvelopeResponseFormat(),
		})
		if err != nil {
			modelCancel()
			return loopResult{}, wrapf(ErrorCodeModelRouting, "run_loop", err, "stream request failed for agent %s", p.AgentID)
		}
		events <- Event{
			Type:          EventTypeModel,
			AgentID:       p.AgentID,
			ModelProvider: selection.Provider,
			ModelName:     selection.Model,
			Step:          step + 1,
			Message:       fmt.Sprintf("%s/%s", selection.Provider, selection.Model),
		}
		stream := selection.Events
		if stream == nil {
			modelCancel()
			r.recordModelStrike(p.State, selection.Provider, selection.Model, "nil stream", p.AgentID, events)
			if step+1 < maxSteps {
				continue
			}
			return loopResult{}, errorf(ErrorCodeModelContent, "run_loop", "selected model %s/%s returned nil stream", selection.Provider, selection.Model)
		}

		var buf []byte
		for ev := range stream {
			if ev.Kind == models.StreamEventKindContent {
				events <- Event{Type: EventTypeToken, AgentID: p.AgentID, Token: ev.Content}
				buf = append(buf, ev.Content...)
			}
		}
		streamCtxErr := modelCtx.Err()
		streamDeadlineExceeded := errors.Is(streamCtxErr, context.DeadlineExceeded)
		modelCancel()
		if errors.Is(streamCtxErr, context.Canceled) && ctx.Err() != nil {
			return loopResult{}, ctx.Err()
		}

		if len(buf) == 0 {
			reason := "empty response"
			if streamDeadlineExceeded {
				reason = "timeout while streaming response"
			}
			r.recordModelStrike(p.State, selection.Provider, selection.Model, reason, p.AgentID, events)
			if step+1 < maxSteps {
				continue
			}
			if streamDeadlineExceeded {
				return loopResult{}, errorf(ErrorCodeModelRouting, "run_loop", "model stream timed out for agent %s", p.AgentID)
			}
			return loopResult{}, errorf(ErrorCodeModelContent, "run_loop", "model returned no content for agent %s", p.AgentID)
		}

		env, recovered, err := parseEnvelopeWithRecovery(buf)
		if err != nil {
			rawText := strings.TrimSpace(string(buf))
			if rawText != "" {
				if streamDeadlineExceeded && isLikelyTruncatedJSONError(err) {
					r.recordModelStrike(p.State, selection.Provider, selection.Model, "timeout while streaming response", p.AgentID, events)
					events <- Event{
						Type:    EventTypeStatus,
						AgentID: p.AgentID,
						Message: "model response timed out mid-output; retrying",
					}
					if step+1 < maxSteps {
						continue
					}
					return loopResult{}, errorf(ErrorCodeModelRouting, "run_loop", "model stream timed out for agent %s", p.AgentID)
				}
				r.recordModelStrike(p.State, selection.Provider, selection.Model, "protocol-invalid envelope", p.AgentID, events)
				r.logWarn(
					"protocol_warning",
					logging.F("agent", p.AgentID),
					logging.F("provider", selection.Provider),
					logging.F("model", selection.Model),
					logging.F("raw_len", len(rawText)),
					logging.F("err", err),
				)
				events <- Event{
					Type:    EventTypeStatus,
					AgentID: p.AgentID,
					Message: "model returned invalid envelope; requesting strict JSON retry",
				}
				messages = append(messages, models.Message{Role: models.RoleAssistant, Content: rawText})
				if step+1 >= maxSteps {
					return loopResult{}, wrapf(ErrorCodeModelProtocol, "run_loop", err, "invalid model envelope from agent %s after %d steps", p.AgentID, maxSteps)
				}
				messages = append(messages, models.Message{
					Role:    models.RoleUser,
					Content: protocolRepairInstruction(err),
				})
				continue
			}
			r.recordModelStrike(p.State, selection.Provider, selection.Model, "protocol-invalid envelope", p.AgentID, events)
			return loopResult{}, wrap(ErrorCodeModelProtocol, "run_loop", err)
		}
		if recovered {
			r.logDebug(
				"protocol_recovery",
				logging.F("agent", p.AgentID),
				logging.F("provider", selection.Provider),
				logging.F("model", selection.Model),
				logging.F("raw_len", len(buf)),
			)
			events <- Event{
				Type:    EventTypeStatus,
				AgentID: p.AgentID,
				Message: "normalized envelope from noisy model output",
			}
		}
		r.recordModelSuccess(p.State, p.AgentID, selection.Provider, selection.Model)
		events <- Event{Type: EventTypeEnvelope, AgentID: p.AgentID, Envelope: env}

		if env.Final == nil {
			if normalizedFinal, ok := extractMisclassifiedFinalFromToolCall(env.ToolCall); ok {
				events <- Event{
					Type:    EventTypeStatus,
					AgentID: p.AgentID,
					Message: "normalized tool_call(name=final) into final response",
				}
				env.Final = &FinalEnvelope{
					Type:    EnvelopeTypeFinal,
					Content: normalizedFinal,
				}
			}
		}

		if env.Final != nil {
			if strings.TrimSpace(env.Final.Content) == "" {
				if madeWriteToolCall {
					env.Final.Content = "Completed requested changes."
					events <- Event{
						Type:    EventTypeStatus,
						AgentID: p.AgentID,
						Message: "model returned empty final content; synthesized completion summary",
					}
				} else if step+1 < maxSteps {
					events <- Event{
						Type:    EventTypeStatus,
						AgentID: p.AgentID,
						Message: "model returned empty final content; requesting retry",
					}
					messages = append(messages, models.Message{Role: models.RoleAssistant, Content: string(env.Raw)})
					messages = append(messages, models.Message{
						Role: models.RoleUser,
						Content: "Final envelope content must be non-empty. " +
							"Return a final envelope with a concise non-empty content summary, or return a tool_call if more work is needed.",
					})
					continue
				} else {
					return loopResult{}, errorf(ErrorCodeModelProtocol, "run_loop", "final envelope must contain content")
				}
			}
			if writeIntent && !madeWriteToolCall {
				if !nudgedForWrite && step+1 < maxSteps {
					nudgedForWrite = true
					events <- Event{
						Type:    EventTypeStatus,
						AgentID: p.AgentID,
						Message: "write intent detected; requesting tool_call before final",
					}
					r.logDebug("write_intent_nudge", logging.F("agent", p.AgentID))
					messages = append(messages, models.Message{
						Role: models.RoleUser,
						Content: "You must perform file writes via tool_call (write_file or apply_patch) before finalizing. " +
							"Return a tool_call envelope now.",
					})
					continue
				}
				return loopResult{}, errorf(ErrorCodeWriteRequired, "run_loop", "model finalized without successful write operations")
			}
			if !finalSelfChecked && step+1 < maxSteps {
				finalSelfChecked = true
				events <- Event{
					Type:    EventTypeStatus,
					AgentID: p.AgentID,
					Message: "running self-check before finalizing",
				}
				r.logDebug("self_reflection", logging.F("agent", p.AgentID), logging.F("step", step+1))
				messages = append(messages, models.Message{Role: models.RoleAssistant, Content: string(env.Raw)})
				messages = append(messages, models.Message{
					Role:    models.RoleUser,
					Content: selfReflectionInstruction(),
				})
				continue
			}
			return loopResult{
				FinalContent:   env.Final.Content,
				WriteSucceeded: madeWriteToolCall,
			}, nil
		}
		if env.ToolResult != nil {
			return loopResult{}, errorf(ErrorCodeModelProtocol, "run_loop", "unexpected tool_result envelope from model")
		}
		if env.ToolCall == nil {
			return loopResult{}, errorf(ErrorCodeModelProtocol, "run_loop", "model response did not include final or tool_call envelope")
		}
		if p.DisableTools {
			msg := fmt.Sprintf(
				"tools are disabled for this workflow; model attempted tool_call %q",
				strings.TrimSpace(env.ToolCall.Name),
			)
			events <- Event{
				Type:    EventTypeStatus,
				AgentID: p.AgentID,
				Message: msg,
			}
			return loopResult{}, errorf(
				ErrorCodeToolNotAllowed,
				"run_loop",
				"%s",
				msg,
			)
		}

		messages = append(messages, models.Message{Role: models.RoleAssistant, Content: string(env.Raw)})

		if err := r.enforceToolExecutionPolicy(p.State); err != nil {
			r.logWarn("tool_rate_policy", logging.F("agent", p.AgentID), logging.F("err", err))
			return loopResult{}, wrap(ErrorCodeToolRateLimit, "run_loop", err)
		}

		toolTimeout := stepTimeout
		if env.ToolCall != nil && env.ToolCall.Name == "apply_patch" {
			if r.patchConfirmTimeout > toolTimeout {
				toolTimeout = r.patchConfirmTimeout
			}
		}
		if env.ToolCall != nil && r.toolNeedsConfirmation(env.ToolCall.Name) {
			if r.toolConfirmTimeout > toolTimeout {
				toolTimeout = r.toolConfirmTimeout
			}
		}
		toolCtx, toolCancel := context.WithTimeout(ctx, toolTimeout)
		toolResultEnv, writeSucceeded, err := r.executeToolCall(toolCtx, p, spec, env.ToolCall, events)
		toolCancel()
		toolHint := ""
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return loopResult{}, err
			}
			if p.DisableDelegation && env.ToolCall.Name == "delegate_agent" {
				return loopResult{}, wrapf(
					ErrorCodeToolNotAllowed,
					"run_loop",
					err,
					"delegate_agent is disabled for this workflow",
				)
			}
			if len(p.WriteScopePrefixes) > 0 && (env.ToolCall.Name == "write_file" || env.ToolCall.Name == "apply_patch") &&
				strings.Contains(strings.ToLower(err.Error()), "outside allowed write scope") {
				return loopResult{}, wrapf(
					ErrorCodeToolNotAllowed,
					"run_loop",
					err,
					"write blocked by workflow path scope",
				)
			}
			if p.State != nil {
				if p.State.LastToolError == nil {
					p.State.LastToolError = make(map[string]string)
				}
				p.State.LastToolError[p.AgentID] = fmt.Sprintf("%s: %v", env.ToolCall.Name, err)
			}
			if errors.Is(err, errDelegateLoopDetected) {
				return loopResult{}, err
			}
			if errors.Is(err, errRepeatedToolLoopDetected) {
				return loopResult{}, err
			}
			if shouldAbortOnRepeatedToolError(p.State, env.ToolCall.Name, err, r.maxRepeatedToolErrors) {
				r.logWarn(
					"tool_loop_guard",
					logging.F("agent", p.AgentID),
					logging.F("tool", env.ToolCall.Name),
					logging.F("err", err),
				)
				return loopResult{}, wrapf(ErrorCodeToolFailureLoop, "run_loop", fmt.Errorf("%w for tool %q: %v", errRepeatedToolLoopDetected, env.ToolCall.Name, err), "repeated tool failure loop detected")
			}
			r.logWarn(
				"tool_error",
				logging.F("agent", p.AgentID),
				logging.F("tool", env.ToolCall.Name),
				logging.F("id", env.ToolCall.ID),
				logging.F("err", err),
			)
			events <- Event{
				Type:    EventTypeStatus,
				AgentID: p.AgentID,
				Message: fmt.Sprintf("tool %s failed: %v", env.ToolCall.Name, err),
			}
			toolResultEnv, err = toolErrorResultEnvelope(env.ToolCall, err)
			if err != nil {
				return loopResult{}, wrap(ErrorCodeInternalEncoding, "run_loop", err)
			}
			toolHint = toolRecoveryHint(env.ToolCall.Name, err, spec.AllowedTools, r.tools.Names())
		} else {
			resetToolErrorLoopState(p.State)
			if writeSucceeded {
				madeWriteToolCall = true
			}
		}

		encodedToolResult, err := json.Marshal(toolResultEnv)
		if err != nil {
			return loopResult{}, wrapf(ErrorCodeInternalEncoding, "run_loop", err, "encode tool_result")
		}
		if toolResultEnv == nil || toolResultEnv.Result == nil {
			return loopResult{}, errorf(ErrorCodeInternalInvariant, "run_loop", "internal tool_result envelope missing result payload")
		}
		parsedToolResult := &ParsedEnvelope{
			Raw:        append(json.RawMessage(nil), encodedToolResult...),
			ToolResult: toolResultEnv,
		}
		events <- Event{Type: EventTypeEnvelope, AgentID: p.AgentID, Envelope: parsedToolResult}
		if env.ToolCall.Name == "delegate_agent" {
			if delegatedFinal, delegatedWrite, delegatedCached, ok := extractDelegateResult(toolResultEnv); ok {
				if delegatedWrite {
					madeWriteToolCall = true
				}
				// Avoid repeated orchestration churn once delegation produced a
				// concrete outcome for the current turn.
				if p.AgentID == agents.AgentOrchestrator && (delegatedWrite || !writeIntent) {
					events <- Event{
						Type:    EventTypeStatus,
						AgentID: p.AgentID,
						Message: "delegation succeeded; finalizing orchestrator response",
					}
					delegatedFinal = strings.TrimSpace(delegatedFinal)
					if delegatedFinal == "" {
						delegatedFinal = "Delegated task completed."
					}
					return loopResult{
						FinalContent:   delegatedFinal,
						WriteSucceeded: madeWriteToolCall,
					}, nil
				}
				if delegatedCached && (delegatedWrite || !writeIntent) {
					events <- Event{
						Type:    EventTypeStatus,
						AgentID: p.AgentID,
						Message: "delegate result already succeeded; finalizing to avoid repeated delegation loop",
					}
					delegatedFinal = strings.TrimSpace(delegatedFinal)
					if delegatedFinal == "" {
						delegatedFinal = "Delegated task completed."
					}
					return loopResult{
						FinalContent:   delegatedFinal,
						WriteSucceeded: madeWriteToolCall,
					}, nil
				}
				if delegatedCached && writeIntent && !delegatedWrite {
					return loopResult{}, errorf(ErrorCodeWriteRequired, "run_loop", "delegated result did not perform required write operations")
				}
			}
		}

		messages = append(messages, models.Message{Role: models.RoleUser, Content: string(encodedToolResult)})
		if toolHint != "" {
			messages = append(messages, models.Message{Role: models.RoleUser, Content: toolHint})
		}
	}

	return loopResult{}, errorf(ErrorCodeMaxSteps, "run_loop", "max steps exceeded for agent %s", p.AgentID)
}

func isLikelyTruncatedJSONError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(msg, "unexpected eof") ||
		strings.Contains(msg, "unexpected end of json input")
}

func toolErrorResultEnvelope(call *ToolCallEnvelope, toolErr error) (*ToolResultEnvelope, error) {
	payload := map[string]any{
		"ok":         false,
		"error":      toolErr.Error(),
		"error_type": "tool_execution_error",
	}
	resultBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal tool error result: %w", err)
	}
	raw := json.RawMessage(resultBytes)
	return &ToolResultEnvelope{
		Type:   EnvelopeTypeToolResult,
		ID:     call.ID,
		Name:   call.Name,
		Result: &raw,
	}, nil
}

func extractDelegateResult(env *ToolResultEnvelope) (string, bool, bool, bool) {
	if env == nil || env.Result == nil {
		return "", false, false, false
	}
	var payload struct {
		Final          string `json:"final"`
		WriteSucceeded bool   `json:"write_succeeded"`
		Cached         bool   `json:"cached"`
	}
	if err := json.Unmarshal(*env.Result, &payload); err != nil {
		return "", false, false, false
	}
	if strings.TrimSpace(payload.Final) == "" {
		return "", false, false, false
	}
	return payload.Final, payload.WriteSucceeded, payload.Cached, true
}

func extractMisclassifiedFinalFromToolCall(call *ToolCallEnvelope) (string, bool) {
	if call == nil {
		return "", false
	}
	if !strings.EqualFold(strings.TrimSpace(call.Name), "final") {
		return "", false
	}
	if call.Args == nil {
		return "", false
	}
	var obj map[string]any
	if err := json.Unmarshal(*call.Args, &obj); err != nil {
		return "", false
	}
	if content, ok := firstNonEmptyString(obj, "content", "text", "message", "final"); ok {
		return content, true
	}
	rawJSON, _ := obj["json"].(string)
	rawJSON = strings.TrimSpace(rawJSON)
	if rawJSON == "" {
		return "", false
	}
	var nested map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &nested); err == nil {
		if content, ok := firstNonEmptyString(nested, "content", "text", "message", "final"); ok {
			return content, true
		}
		if typ, _ := nested["type"].(string); strings.EqualFold(strings.TrimSpace(typ), string(EnvelopeTypeFinal)) {
			if content, ok := firstNonEmptyString(nested, "content", "text", "message", "final"); ok {
				return content, true
			}
		}
	}
	if !strings.HasPrefix(rawJSON, "{") && !strings.HasPrefix(rawJSON, "[") {
		return rawJSON, true
	}
	return "", false
}

func firstNonEmptyString(obj map[string]any, keys ...string) (string, bool) {
	for _, key := range keys {
		v, _ := obj[key].(string)
		v = strings.TrimSpace(v)
		if v != "" {
			return v, true
		}
	}
	return "", false
}

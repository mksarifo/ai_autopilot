package runtime

import (
	"fmt"
	"strings"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/logging"
	"autopilot/internal/models"
)

var strictEnvelopeFormat = &models.ResponseFormat{
	Type: "json_schema",
	JSONSchema: &models.JSONSchemaSpec{
		Name:   "agent_envelope",
		Strict: true,
		Schema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			// OpenAI strict schema currently requires required to include
			// every property at this object level.
			"required": []string{"type", "content", "id", "name", "args"},
			"properties": map[string]any{
				"type": map[string]any{
					"type": "string",
					"enum": []string{"final", "tool_call"},
				},
				"content": map[string]any{
					"type": "string",
				},
				"id": map[string]any{
					"type": "string",
				},
				"name": map[string]any{
					"type": "string",
				},
				"args": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"json"},
					"properties": map[string]any{
						// Provider-side strict schema is limited for dynamic objects.
						// We carry tool args as a JSON string and unwrap it in runtime.
						"json": map[string]any{"type": "string"},
					},
				},
			},
		},
	},
}

func sanitizeHistory(in []models.Message) []models.Message {
	if len(in) == 0 {
		return nil
	}
	out := make([]models.Message, 0, len(in))
	for _, msg := range in {
		content := strings.TrimSpace(msg.Content)
		if content == "" {
			continue
		}
		if msg.Role != models.RoleUser && msg.Role != models.RoleAssistant {
			continue
		}
		out = append(out, models.Message{
			Role:    msg.Role,
			Content: content,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// isolateDelegateHistory intentionally strips parent conversational context
// before invoking a delegated agent to avoid cross-agent tool-call leakage.
func isolateDelegateHistory(_ []models.Message) []models.Message {
	return nil
}

func strictEnvelopeResponseFormat() *models.ResponseFormat {
	return strictEnvelopeFormat
}

func (r *Runtime) filterEligibleModelChain(chain []agents.ModelTarget, strikes map[string]int, skipNotified map[string]bool, agentID string, events chan<- Event) []agents.ModelTarget {
	if len(chain) == 0 {
		return nil
	}
	limit := r.providerStrikeLimit
	if limit <= 0 || len(strikes) == 0 {
		return chain
	}

	filtered := make([]agents.ModelTarget, 0, len(chain))
	for _, target := range chain {
		key := modelTargetKey(agentID, target.Provider, target.Model)
		label := modelTargetLabel(target.Provider, target.Model)
		if strikes[key] >= limit {
			if !skipNotified[key] {
				skipNotified[key] = true
				msg := fmt.Sprintf("skipping model target %s after %d/%d strikes", label, strikes[key], limit)
				r.logWarn(
					"model_skip",
					logging.F("agent", agentID),
					logging.F("target", label),
					logging.F("strikes", strikes[key]),
					logging.F("limit", limit),
				)
				events <- Event{Type: EventTypeStatus, AgentID: agentID, Message: msg}
			}
			continue
		}
		filtered = append(filtered, target)
	}

	// Avoid dead-ending a session when every target is strike-filtered.
	// In practice this happens with single-target agents after one transient
	// protocol error. Retry the least-struck target as a last resort.
	if len(filtered) == 0 {
		fallback := chain[0]
		fallbackKey := modelTargetKey(agentID, fallback.Provider, fallback.Model)
		minStrikes := strikes[fallbackKey]
		for _, target := range chain[1:] {
			key := modelTargetKey(agentID, target.Provider, target.Model)
			if s := strikes[key]; s < minStrikes {
				fallback = target
				fallbackKey = key
				minStrikes = s
			}
		}
		statusKey := "__strike_fallback__|" + agentID
		if !skipNotified[statusKey] {
			skipNotified[statusKey] = true
			label := modelTargetLabel(fallback.Provider, fallback.Model)
			msg := fmt.Sprintf("all model targets reached strike limit; retrying %s as last resort", label)
			r.logWarn(
				"model_strike_fallback",
				logging.F("agent", agentID),
				logging.F("target", label),
				logging.F("strikes", minStrikes),
				logging.F("limit", limit),
			)
			events <- Event{Type: EventTypeStatus, AgentID: agentID, Message: msg}
		}
		return []agents.ModelTarget{fallback}
	}
	return filtered
}

func (r *Runtime) recordModelStrike(state *sessionState, provider, model, reason, agentID string, events chan<- Event) {
	if state == nil {
		return
	}
	if state.Strikes == nil {
		state.Strikes = make(map[string]int)
	}
	if state.ModelSuccesses == nil {
		state.ModelSuccesses = make(map[string]int)
	}
	key := modelTargetKey(agentID, provider, model)
	label := modelTargetLabel(provider, model)
	if label == "/" {
		return
	}
	delta := modelStrikeWeight(reason, state.ModelSuccesses[key], r.providerStrikeLimit)
	if delta <= 0 {
		delta = 1
	}
	state.Strikes[key] += delta
	count := state.Strikes[key]
	limit := r.providerStrikeLimit
	if limit <= 0 {
		limit = 1
	}
	r.logWarn(
		"model_strike",
		logging.F("agent", agentID),
		logging.F("target", label),
		logging.F("count", count),
		logging.F("delta", delta),
		logging.F("limit", limit),
		logging.F("reason", reason),
	)
	if count >= limit {
		events <- Event{
			Type:    EventTypeStatus,
			AgentID: agentID,
			Message: fmt.Sprintf("model target %s reached strike limit (%d/%d): %s", label, count, limit, reason),
		}
		return
	}
	events <- Event{
		Type:    EventTypeStatus,
		AgentID: agentID,
		Message: fmt.Sprintf("model target %s strike %d/%d: %s", label, count, limit, reason),
	}
}

func (r *Runtime) recordModelSuccess(state *sessionState, agentID, provider, model string) {
	if state == nil {
		return
	}
	if state.Strikes == nil {
		state.Strikes = make(map[string]int)
	}
	if state.ModelSuccesses == nil {
		state.ModelSuccesses = make(map[string]int)
	}
	key := modelTargetKey(agentID, provider, model)
	if modelTargetLabel(provider, model) == "/" {
		return
	}
	state.ModelSuccesses[key]++
	// Decay strike debt after successful protocol-compliant output.
	if state.Strikes[key] > 0 {
		state.Strikes[key]--
	}
}

func modelStrikeWeight(reason string, successes int, strikeLimit int) int {
	reason = strings.ToLower(strings.TrimSpace(reason))
	if strikeLimit <= 0 {
		strikeLimit = 1
	}

	switch {
	case strings.Contains(reason, "protocol-invalid"):
		// Retry once before skipping when strike limit allows it.
		return 1
	case strings.Contains(reason, "empty response"),
		strings.Contains(reason, "nil stream"),
		strings.Contains(reason, "ended without content"),
		strings.Contains(reason, "closed before first content"):
		if successes >= 3 {
			return 1
		}
		return minInt(2, strikeLimit)
	case strings.Contains(reason, "timeout"),
		strings.Contains(reason, "deadline exceeded"),
		strings.Contains(reason, "temporarily rate-limited"):
		// For flaky network/provider conditions, degrade slower when this model
		// has already produced valid responses in this session.
		if successes >= 2 {
			return 1
		}
		return minInt(2, strikeLimit)
	default:
		return 1
	}
}

func (r *Runtime) enforceToolExecutionPolicy(state *sessionState) error {
	if state == nil {
		return nil
	}
	now := time.Now()
	if r.maxToolCalls > 0 && state.ToolCallsTotal >= r.maxToolCalls {
		return fmt.Errorf("tool call budget exceeded (%d/%d)", state.ToolCallsTotal, r.maxToolCalls)
	}
	if r.toolMinInterval > 0 && !state.LastToolCallAt.IsZero() {
		elapsed := now.Sub(state.LastToolCallAt)
		if elapsed < r.toolMinInterval {
			return fmt.Errorf("tool calls too frequent (%s < %s)", elapsed.Round(time.Millisecond), r.toolMinInterval)
		}
	}
	state.ToolCallsTotal++
	state.LastToolCallAt = now
	return nil
}

func modelTargetKey(agentID, provider, model string) string {
	return strings.TrimSpace(agentID) + "|" + modelTargetLabel(provider, model)
}

func modelTargetLabel(provider, model string) string {
	return strings.TrimSpace(provider) + "/" + strings.TrimSpace(model)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func protocolRepairInstruction(parseErr error) string {
	msg := ""
	if parseErr != nil {
		msg = parseErr.Error()
	}
	if strings.Contains(msg, "unknown envelope type") {
		return "Protocol violation: for this reply, `type` must be `\"final\"` or `\"tool_call\"` only. " +
			"For tool use, output exactly: " +
			"{\"type\":\"tool_call\",\"id\":\"call_1\",\"name\":\"<tool_name>\",\"args\":{...}}"
	}
	return "Protocol violation: in your next reply, return exactly one JSON envelope object with a non-empty `type`. " +
		"Allowed shapes are final or tool_call. Do not include any extra text."
}

func selfReflectionInstruction() string {
	return "Self-check your previous response against the user request and prior tool results. " +
		"If changes are still required, return a tool_call envelope. " +
		"If the result is already correct and complete, return a final envelope. " +
		"In this next reply, output exactly one JSON envelope and no extra text."
}

func toolRecoveryHint(toolName string, toolErr error, allowedTools []string, registeredTools []string) string {
	msg := ""
	if toolErr != nil {
		msg = strings.ToLower(toolErr.Error())
	}
	switch toolName {
	case "delegate_agent":
		if strings.Contains(msg, "requires agent_id") || strings.Contains(msg, "requires prompt") {
			return "For delegate_agent, args must include both fields: " +
				`{"agent_id":"editor","prompt":"<clear task for editor>"}.`
		}
		if strings.Contains(msg, `args field "json" must contain a json object`) {
			return "For delegate_agent with wrapped args, use exactly: " +
				`{"json":"{\"agent_id\":\"editor\",\"prompt\":\"<clear task>\"}"}` + "."
		}
	case "write_file":
		if strings.Contains(msg, "overwrite=false") {
			return "The target file already exists. For incremental edits, use apply_patch with a non-empty unified diff. " +
				"Use write_file with overwrite=true only for explicit full replacement."
		}
		if strings.Contains(msg, "unsafe overwrite blocked") || strings.Contains(msg, "use apply_patch for incremental edits") {
			return "Existing file update should use apply_patch. First call read_file on the target path, " +
				"then call apply_patch with a non-empty unified diff that preserves prior content."
		}
		if strings.Contains(msg, "path must not be empty") {
			return "write_file args must include at least: " +
				`{"path":"relative/path.ext","content":"..."}; ` +
				"set overwrite=true when replacing an existing file."
		}
		if strings.Contains(msg, `args field "json" must contain a json object`) {
			return "When using provider-safe wrapper, args must be: " +
				`{"json":"{\"path\":\"file.ext\",\"content\":\"...\",\"overwrite\":true}"}` +
				" with exactly one valid JSON object string."
		}
	case "apply_patch":
		if strings.Contains(msg, "diff must not be empty") {
			return "apply_patch requires a non-empty unified diff string in args.diff. " +
				"If your model cannot produce diff syntax, include path+content in apply_patch args to let runtime synthesize a replacement diff."
		}
	}
	if strings.Contains(msg, "is not allowed for agent") {
		return "Selected tool is not allowed for this agent. " +
			"Use one of these allowed tools exactly: " + formatToolList(allowedTools) + "."
	}
	if strings.Contains(msg, "is not available in runtime") {
		return "Selected tool is not registered in runtime. " +
			"Use one of the registered tools: " + formatToolList(registeredTools) + "."
	}
	return ""
}

package runtime

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/logging"
	"autopilot/internal/models"
	"autopilot/internal/tools"
)

// New creates a Runtime.
func New(router *models.Router, toolRegistry *tools.Registry, specs map[string]agents.Spec, repoRoot string, opts Options) *Runtime {
	if opts.DefaultMaxSteps <= 0 {
		opts.DefaultMaxSteps = 8
	}
	if opts.DefaultStepTimeout <= 0 {
		opts.DefaultStepTimeout = 12 * time.Second
	}
	if opts.FirstTokenTimeout <= 0 {
		opts.FirstTokenTimeout = 4 * time.Second
	}
	if opts.ProviderStrikeLimit <= 0 {
		opts.ProviderStrikeLimit = 1
	}
	if opts.MaxToolCalls <= 0 {
		opts.MaxToolCalls = 80
	}
	if opts.MaxRepeatDelegations <= 0 {
		opts.MaxRepeatDelegations = 3
	}
	if opts.MaxRepeatedToolErrors <= 0 {
		opts.MaxRepeatedToolErrors = 4
	}
	if opts.MaxDelegateDepth <= 0 {
		opts.MaxDelegateDepth = 2
	}
	if opts.PatchConfirmTimeout <= 0 {
		opts.PatchConfirmTimeout = 120 * time.Second
	}
	if opts.ToolConfirmTimeout <= 0 {
		opts.ToolConfirmTimeout = 90 * time.Second
	}
	if opts.SensitiveTools == nil {
		opts.SensitiveTools = []string{"run_cmd"}
	}

	copiedSpecs := make(map[string]agents.Spec, len(specs))
	toolGuardrailPrompts := make(map[string]string, len(specs))
	for id, spec := range specs {
		copySpec := spec
		copySpec.AllowedTools = append([]string(nil), spec.AllowedTools...)
		copySpec.ModelChain = append([]agents.ModelTarget(nil), spec.ModelChain...)
		copiedSpecs[id] = copySpec
		toolGuardrailPrompts[id] = buildToolGuardrailPrompt(copySpec.AllowedTools)
	}
	sensitiveTools := make(map[string]struct{})
	for _, name := range opts.SensitiveTools {
		name = strings.TrimSpace(strings.ToLower(name))
		if name == "" {
			continue
		}
		sensitiveTools[name] = struct{}{}
	}

	return &Runtime{
		router:                router,
		tools:                 toolRegistry,
		agents:                copiedSpecs,
		repoRoot:              repoRoot,
		defaultAgentID:        opts.DefaultAgentID,
		defaultModelChain:     append([]agents.ModelTarget(nil), opts.DefaultModelChain...),
		defaultMaxSteps:       opts.DefaultMaxSteps,
		defaultStepTimeout:    opts.DefaultStepTimeout,
		firstTokenTimeout:     opts.FirstTokenTimeout,
		providerStrikeLimit:   opts.ProviderStrikeLimit,
		maxToolCalls:          opts.MaxToolCalls,
		toolMinInterval:       opts.ToolMinInterval,
		maxRepeatDelegations:  opts.MaxRepeatDelegations,
		maxRepeatedToolErrors: opts.MaxRepeatedToolErrors,
		maxDelegateDepth:      opts.MaxDelegateDepth,
		patchConfirmTimeout:   opts.PatchConfirmTimeout,
		toolConfirmTimeout:    opts.ToolConfirmTimeout,
		sensitiveTools:        sensitiveTools,
		toolGuardrailPrompts:  toolGuardrailPrompts,
		logger:                opts.Logger,
	}
}

// ResolveEffectiveModelChain returns an agent's explicit model chain,
// or falls back to the runtime default chain when absent.
func (r *Runtime) ResolveEffectiveModelChain(agentID string) ([]agents.ModelTarget, error) {
	spec, ok := r.agents[agentID]
	if !ok {
		return nil, errorf(ErrorCodeUnknownAgent, "resolve_model_chain", "unknown agent %q", agentID)
	}
	if len(spec.ModelChain) > 0 {
		return append([]agents.ModelTarget(nil), spec.ModelChain...), nil
	}
	if len(r.defaultModelChain) > 0 {
		return append([]agents.ModelTarget(nil), r.defaultModelChain...), nil
	}
	return nil, errorf(ErrorCodeInvalidInput, "resolve_model_chain", "agent %q has no model_chain and no global default chain is configured", agentID)
}

// HasAgent reports whether a given agent id is registered in the runtime.
func (r *Runtime) HasAgent(agentID string) bool {
	if r == nil {
		return false
	}
	_, ok := r.agents[strings.TrimSpace(agentID)]
	return ok
}

// RunSession starts one agent session and emits events.
func (r *Runtime) RunSession(ctx context.Context, params SessionParams) (<-chan Event, error) {
	if r.router == nil {
		return nil, errorf(ErrorCodeInternalInvariant, "run_session", "runtime has no model router configured")
	}
	if r.tools == nil {
		return nil, errorf(ErrorCodeInternalInvariant, "run_session", "runtime has no tool registry configured")
	}
	if len(r.agents) == 0 {
		return nil, errorf(ErrorCodeInternalInvariant, "run_session", "runtime has no agents configured")
	}
	if params.UserInput == "" {
		return nil, errorf(ErrorCodeInvalidInput, "run_session", "user input must not be empty")
	}

	agentID := params.AgentID
	if agentID == "" {
		agentID = r.defaultAgentID
	}
	if agentID == "" {
		agentID = agents.AgentOrchestrator
	}
	if _, ok := r.agents[agentID]; !ok {
		return nil, errorf(ErrorCodeUnknownAgent, "run_session", "unknown agent %q", agentID)
	}
	requestedAgentID := agentID
	autoRouteReason := ""
	if params.AutoRoute {
		if routed, reason := r.routeAgentForPrompt(agentID, params.UserInput); routed != "" && routed != agentID {
			agentID = routed
			autoRouteReason = reason
			r.logInfo(
				"session_auto_route",
				logging.F("from_agent", requestedAgentID),
				logging.F("to_agent", agentID),
				logging.F("reason", autoRouteReason),
			)
		}
	}
	if _, err := r.ResolveEffectiveModelChain(agentID); err != nil {
		return nil, wrap(ErrorCodeInvalidInput, "run_session", err)
	}
	workspaceRel := strings.TrimSpace(params.Workspace)
	if workspaceRel == "" {
		workspaceRel = "."
	}
	workspaceRoot, err := tools.ResolvePath(r.repoRoot, workspaceRel)
	if err != nil {
		return nil, wrapf(ErrorCodeInvalidWorkspace, "run_session", err, "invalid workspace %q", workspaceRel)
	}

	events := make(chan Event)
	go func() {
		defer close(events)
		if autoRouteReason != "" && requestedAgentID != agentID {
			events <- Event{
				Type:    EventTypeStatus,
				AgentID: agentID,
				Message: fmt.Sprintf("auto-routed from %s to %s (%s)", requestedAgentID, agentID, autoRouteReason),
			}
		}
		r.logInfo(
			"session_start",
			logging.F("agent", agentID),
			logging.F("workspace", workspaceRel),
			logging.F("prompt_len", len(params.UserInput)),
		)
		events <- Event{Type: EventTypeSession, AgentID: agentID, SessionAction: "start"}
		loopOut, err := r.runAgentLoop(ctx, loopParams{
			AgentID:              agentID,
			Prompt:               params.UserInput,
			Depth:                0,
			WorkspaceRel:         workspaceRel,
			WorkspaceRoot:        workspaceRoot,
			History:              sanitizeHistory(params.History),
			PatchDecisions:       params.PatchDecisions,
			ToolApprovals:        params.ToolApprovals,
			AutoReflect:          params.AutoReflect,
			DisableDelegation:    params.DisableDelegation,
			DisableTools:         params.DisableTools,
			WriteScopePrefixes:   sanitizeWriteScopePrefixes(params.WriteScopePrefixes),
			BlockedWritePrefixes: sanitizeWriteScopePrefixes(params.BlockedWritePrefixes),
			State: &sessionState{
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
			},
		}, events)
		if err != nil {
			if isExpectedWorkflowToolBlock(err) {
				r.logWarn(
					"session_tool_blocked",
					logging.F("agent", agentID),
					logging.F("workspace", workspaceRel),
					logging.F("err", err),
				)
			} else {
				r.logError(
					"session_error",
					logging.F("agent", agentID),
					logging.F("workspace", workspaceRel),
					logging.F("err", err),
				)
			}
			events <- Event{Type: EventTypeSession, AgentID: agentID, SessionAction: "error"}
			events <- Event{Type: EventTypeError, AgentID: agentID, Err: err}
			return
		}
		r.logInfo(
			"session_done",
			logging.F("agent", agentID),
			logging.F("workspace", workspaceRel),
		)
		events <- Event{Type: EventTypeSession, AgentID: agentID, SessionAction: "done"}
		events <- Event{Type: EventTypeDone, AgentID: agentID, Content: loopOut.FinalContent}
	}()

	return events, nil
}

func sanitizeWriteScopePrefixes(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		p = filepath.ToSlash(filepath.Clean(p))
		p = strings.TrimPrefix(p, "./")
		p = strings.Trim(p, "/")
		if p == "" || p == "." {
			// "." means unrestricted; drop all explicit prefixes.
			return nil
		}
		if strings.HasPrefix(p, "../") || strings.Contains(p, "/../") {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isExpectedWorkflowToolBlock(err error) bool {
	if err == nil {
		return false
	}
	code, ok := ErrorCodeOf(err)
	if !ok || code != ErrorCodeToolNotAllowed {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(msg, "tools are disabled for this workflow")
}

func (r *Runtime) toolGuardrailPrompt(agentID string, allowedTools []string) string {
	if r == nil {
		return buildToolGuardrailPrompt(allowedTools)
	}
	if prompt := strings.TrimSpace(r.toolGuardrailPrompts[agentID]); prompt != "" {
		return prompt
	}
	prompt := buildToolGuardrailPrompt(allowedTools)
	if r.toolGuardrailPrompts == nil {
		r.toolGuardrailPrompts = make(map[string]string)
	}
	r.toolGuardrailPrompts[agentID] = prompt
	return prompt
}

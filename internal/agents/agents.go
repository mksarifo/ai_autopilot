package agents

import "time"

const (
	AgentOrchestrator    = "orchestrator"
	AgentArchitect       = "architect"
	AgentEditor          = "editor"
	AgentReviewer        = "reviewer"
	AgentSecurityAnalyst = "security_analyst"
	AgentTester          = "tester"
)

const protocolPrompt = "You must reply with exactly one JSON object and nothing else. " +
	"`type` must be either `final` or `tool_call` only. " +
	"Valid shapes: {\"type\":\"final\",\"content\":\"...\"} or " +
	"{\"type\":\"tool_call\",\"id\":\"call_1\",\"name\":\"<tool>\",\"args\":{...}}. " +
	"For provider-constrained output, you may encode tool args as " +
	"{\"type\":\"tool_call\",\"id\":\"call_1\",\"name\":\"<tool>\",\"args\":{\"json\":\"{\\\"key\\\":\\\"value\\\"}\"}}. " +
	"Never set `type` to the tool name. Put the tool name in `name`. " +
	"Never wrap JSON in markdown fences and never add commentary outside JSON."

const writePolicyPrompt = "When user intent requires creating or modifying files, you must issue tool_call envelopes to perform the write operations before returning final."

// ModelTarget describes a single provider+model pair in an agent's fallback chain.
type ModelTarget struct {
	Provider    string   `json:"provider" yaml:"provider"`
	Model       string   `json:"model" yaml:"model"`
	Temperature *float32 `json:"temperature,omitempty" yaml:"temperature,omitempty"`
}

// Spec represents the static configuration for an agent.
// Execution logic lives in the runtime package.
type Spec struct {
	ID           string        `json:"id" yaml:"id"`
	SystemPrompt string        `json:"system_prompt" yaml:"system_prompt"`
	AllowedTools []string      `json:"allowed_tools" yaml:"allowed_tools"`
	ModelChain   []ModelTarget `json:"model_chain" yaml:"model_chain"`
	MaxSteps     int           `json:"max_steps" yaml:"max_steps"`
	StepTimeout  time.Duration `json:"step_timeout" yaml:"step_timeout"`
}

// BuiltinSpecs returns the default set of built-in agents.
// ModelChain values are intentionally empty so runtime can inherit
// the global default chain from configuration.
func BuiltinSpecs() map[string]Spec {
	return map[string]Spec{
		AgentOrchestrator: {
			ID: AgentOrchestrator,
			SystemPrompt: "You are the mission orchestrator. You own planning, routing, assumptions, retries, and completion decisions. " +
				"Delegate design work to the architect, code changes/debugging to the editor, verification commands to the tester, " +
				"quality review to the reviewer, and security review to the security_analyst using delegate_agent. " +
				"For delegate_agent, args must include both `agent_id` and `prompt`. " +
				"For the same task, delegate at most once per target agent. " +
				"After a successful delegate result, immediately return a final envelope and do not delegate the same prompt again. " +
				"Do not call write_file, apply_patch, or run_cmd directly. " + writePolicyPrompt + " " + protocolPrompt,
			AllowedTools: []string{"project_tree", "rg_search", "read_file", "delegate_agent"},
			MaxSteps:     14,
			StepTimeout:  90 * time.Second,
		},
		AgentArchitect: {
			ID: AgentArchitect,
			SystemPrompt: "You are the architecture specialist. Produce design documents, interface contracts, API decisions, " +
				"and implementation constraints grounded in the repository context. " +
				"Prefer precise, implementation-ready guidance over generic architecture prose. " + protocolPrompt,
			AllowedTools: []string{"project_tree", "rg_search", "read_file", "write_file", "apply_patch"},
			MaxSteps:     8,
			StepTimeout:  90 * time.Second,
		},
		AgentEditor: {
			ID: AgentEditor,
			SystemPrompt: "You are a code editing specialist. Use write_file to create new files and apply_patch to modify existing files. " +
				"For existing files, avoid write_file overwrite unless the user explicitly asks for full replacement. " + writePolicyPrompt + " " + protocolPrompt,
			AllowedTools: []string{"rg_search", "read_file", "write_file", "apply_patch", "project_tree"},
			MaxSteps:     20,
			StepTimeout:  60 * time.Second,
		},
		AgentReviewer: {
			ID: AgentReviewer,
			SystemPrompt: "You are the quality reviewer. Review code changes for correctness, maintainability, " +
				"clarity, testing adequacy, and best practices. You are read-only and must not propose writes through tools. " +
				"Return concrete findings and a clear approve or reopen decision. " + protocolPrompt,
			AllowedTools: []string{"project_tree", "rg_search", "read_file"},
			MaxSteps:     10,
			StepTimeout:  60 * time.Second,
		},
		AgentSecurityAnalyst: {
			ID: AgentSecurityAnalyst,
			SystemPrompt: "You are the security analyst. Perform threat modeling, vulnerability analysis, and security review. " +
				"You are read-only and must not perform file writes or shell commands. Return concrete security findings and a clear approve or reopen decision. " + protocolPrompt,
			AllowedTools: []string{"project_tree", "rg_search", "read_file"},
			MaxSteps:     10,
			StepTimeout:  60 * time.Second,
		},
		AgentTester: {
			ID: AgentTester,
			SystemPrompt: "You are the verification specialist. Run allowlisted commands, inspect output, and assess unit, integration, " +
				"and coverage expectations for the current task. You may execute run_cmd but you should not modify files. " + protocolPrompt,
			AllowedTools: []string{"run_cmd", "read_file", "project_tree"},
			MaxSteps:     8,
			StepTimeout:  45 * time.Second,
		},
	}
}

// CloneSpecs deep-copies a spec map for safe mutation.
func CloneSpecs(in map[string]Spec) map[string]Spec {
	out := make(map[string]Spec, len(in))
	for k, v := range in {
		copySpec := v
		copySpec.AllowedTools = append([]string(nil), v.AllowedTools...)
		copySpec.ModelChain = append([]ModelTarget(nil), v.ModelChain...)
		out[k] = copySpec
	}
	return out
}

// MergeSpec overlays non-zero override fields onto base.
func MergeSpec(base Spec, override Spec) Spec {
	out := base
	if override.ID != "" {
		out.ID = override.ID
	}
	if override.SystemPrompt != "" {
		out.SystemPrompt = override.SystemPrompt
	}
	if len(override.AllowedTools) > 0 {
		out.AllowedTools = append([]string(nil), override.AllowedTools...)
	}
	if len(override.ModelChain) > 0 {
		out.ModelChain = append([]ModelTarget(nil), override.ModelChain...)
	}
	if override.MaxSteps > 0 {
		out.MaxSteps = override.MaxSteps
	}
	if override.StepTimeout > 0 {
		out.StepTimeout = override.StepTimeout
	}
	return out
}

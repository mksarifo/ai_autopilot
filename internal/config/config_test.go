package config

import (
	"os"
	"testing"
	"time"

	"autopilot/internal/agents"
)

func TestBuildAgentSpecs_MergeAndCustom(t *testing.T) {
	cfg := Default()
	cfg.Agents = map[string]agents.Spec{
		agents.AgentEditor: {
			ModelChain: []agents.ModelTarget{{Provider: "ollama", Model: "custom-editor"}},
		},
		"custom": {
			SystemPrompt: "custom prompt",
			AllowedTools: []string{"read_file"},
		},
	}

	specs, err := cfg.BuildAgentSpecs()
	if err != nil {
		t.Fatalf("BuildAgentSpecs: %v", err)
	}

	editor := specs[agents.AgentEditor]
	if len(editor.ModelChain) != 1 || editor.ModelChain[0].Model != "custom-editor" {
		t.Fatalf("editor model chain override not applied: %+v", editor.ModelChain)
	}

	custom := specs["custom"]
	if custom.ID != "custom" {
		t.Fatalf("expected custom ID to be set")
	}
	if custom.MaxSteps <= 0 {
		t.Fatalf("expected default max steps to be applied")
	}
}

func TestRunCmdAllowlistPrefixes(t *testing.T) {
	cfg := Default()
	cfg.Tools.RunCmdAllowlist = []string{"go test", "npm run"}
	prefixes := cfg.RunCmdAllowlistPrefixes()
	if len(prefixes) != 2 {
		t.Fatalf("expected 2 prefixes, got %d", len(prefixes))
	}
	if prefixes[0][0] != "go" || prefixes[0][1] != "test" {
		t.Fatalf("unexpected first prefix: %+v", prefixes[0])
	}
}

func TestResolveAPIKey_LiteralInAPIKeyEnvCompatibility(t *testing.T) {
	cfg := ProviderConfig{
		APIKeyEnv: "sk-test-literal-key",
	}
	key, ok := ResolveAPIKey(cfg)
	if !ok {
		t.Fatalf("expected key to resolve")
	}
	if key != "sk-test-literal-key" {
		t.Fatalf("unexpected key: %q", key)
	}
}

func TestResolveAPIKey_EnvVarPreferred(t *testing.T) {
	const envName = "AGENTTUI_TEST_OPENAI_KEY"
	t.Setenv(envName, "sk-from-env")

	cfg := ProviderConfig{
		APIKeyEnv: envName,
	}
	key, ok := ResolveAPIKey(cfg)
	if !ok {
		t.Fatalf("expected key to resolve")
	}
	if key != "sk-from-env" {
		t.Fatalf("unexpected key: %q", key)
	}

	// Sanity: no accidental leak to process environment outside test.
	if got := os.Getenv(envName); got != "sk-from-env" {
		t.Fatalf("unexpected env value: %q", got)
	}
}

func TestDefaultRuntimeReliabilityValues(t *testing.T) {
	cfg := Default()
	if cfg.ProjectName != "autopilot" {
		t.Fatalf("unexpected default project_name: %q", cfg.ProjectName)
	}
	if cfg.Logging.File != "autopilot.log" {
		t.Fatalf("unexpected default logging.file: %q", cfg.Logging.File)
	}
	if cfg.Logging.Level != "info" {
		t.Fatalf("unexpected default logging.level: %q", cfg.Logging.Level)
	}
	if cfg.Runtime.DefaultStepTimeout != 12*time.Second {
		t.Fatalf("unexpected default_step_timeout: %s", cfg.Runtime.DefaultStepTimeout)
	}
	if cfg.Runtime.ModelTemperature != 0.2 {
		t.Fatalf("unexpected model_temperature: %v", cfg.Runtime.ModelTemperature)
	}
	if cfg.Runtime.FirstTokenTimeout != 4*time.Second {
		t.Fatalf("unexpected first_token_timeout: %s", cfg.Runtime.FirstTokenTimeout)
	}
	if cfg.Runtime.ProviderStrikeLimit != 1 {
		t.Fatalf("unexpected provider_strike_limit: %d", cfg.Runtime.ProviderStrikeLimit)
	}
	if cfg.Runtime.AgentParallelSpawns[agents.AgentEditor] != 2 {
		t.Fatalf("unexpected agent_parallel_spawns.editor: %d", cfg.Runtime.AgentParallelSpawns[agents.AgentEditor])
	}
	if cfg.Runtime.ToolConfirmTimeout != 90*time.Second {
		t.Fatalf("unexpected tool_confirm_timeout: %s", cfg.Runtime.ToolConfirmTimeout)
	}
	if len(cfg.Runtime.SensitiveTools) != 1 || cfg.Runtime.SensitiveTools[0] != "run_cmd" {
		t.Fatalf("unexpected sensitive_tools: %#v", cfg.Runtime.SensitiveTools)
	}
	if cfg.Runtime.MaxRepeatDelegations != 3 {
		t.Fatalf("unexpected max_repeat_delegations: %d", cfg.Runtime.MaxRepeatDelegations)
	}
	if cfg.Runtime.MaxRepeatedToolErrors != 4 {
		t.Fatalf("unexpected max_repeated_tool_errors: %d", cfg.Runtime.MaxRepeatedToolErrors)
	}
}

func TestValidateRuntimeReliabilityBounds(t *testing.T) {
	cfg := Default()

	cfg.Runtime.FirstTokenTimeout = 0
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for first_token_timeout")
	}

	cfg = Default()
	cfg.Runtime.ProviderStrikeLimit = 0
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for provider_strike_limit")
	}

	cfg = Default()
	cfg.Runtime.AgentParallelSpawns = map[string]int{agents.AgentEditor: 0}
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for agent_parallel_spawns")
	}

	cfg = Default()
	cfg.Runtime.ModelTemperature = 0
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for model_temperature")
	}

	cfg = Default()
	cfg.Runtime.MaxRepeatDelegations = 0
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for max_repeat_delegations")
	}

	cfg = Default()
	cfg.Runtime.MaxRepeatedToolErrors = 0
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for max_repeated_tool_errors")
	}

	cfg = Default()
	cfg.Runtime.ToolConfirmTimeout = 0
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for tool_confirm_timeout")
	}

	cfg = Default()
	cfg.Runtime.SensitiveTools = []string{"run_cmd", ""}
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for sensitive_tools empty entry")
	}
}

func TestValidateRejectsInvalidLogLevel(t *testing.T) {
	cfg := Default()
	cfg.Logging.Level = "trace"
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for invalid logging.level")
	}
}

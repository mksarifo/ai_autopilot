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

func TestResolveAPIKey_HexLiteralInAPIKeyEnvCompatibility(t *testing.T) {
	cfg := ProviderConfig{
		APIKeyEnv: "7e2928f5aae602930b3a333b90a174789bd2010ff240bce6e14bc7dd51205084",
	}
	key, ok := ResolveAPIKey(cfg)
	if !ok {
		t.Fatalf("expected key to resolve")
	}
	if key != cfg.APIKeyEnv {
		t.Fatalf("unexpected key: %q", key)
	}
}

func TestResolveAPIKey_DoesNotTreatEnvVarNameAsLiteral(t *testing.T) {
	cfg := ProviderConfig{
		APIKeyEnv: "WAVESPEED_API_KEY",
	}
	key, ok := ResolveAPIKey(cfg)
	if ok {
		t.Fatalf("did not expect key to resolve from env var name literal: %q", key)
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
	if len(cfg.Models.DefaultChain) == 0 || cfg.Models.DefaultChain[0].Temperature == nil {
		t.Fatalf("expected model target temperature default to be set")
	}
	if got := *cfg.Models.DefaultChain[0].Temperature; got != defaultModelTargetTemperature {
		t.Fatalf("unexpected default target temperature: %v", got)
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
	if cfg.Specflow.DefaultExecutionMode != "autonomous" {
		t.Fatalf("unexpected specflow.default_execution_mode: %q", cfg.Specflow.DefaultExecutionMode)
	}
	if cfg.Specflow.ApprovalPolicy != "escalation_only" {
		t.Fatalf("unexpected specflow.approval_policy: %q", cfg.Specflow.ApprovalPolicy)
	}
	if cfg.Specflow.MaxTaskRetries != 3 || cfg.Specflow.SwarmWidth != 3 {
		t.Fatalf("unexpected specflow retry/sizing defaults: %+v", cfg.Specflow)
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

	cfg = Default()
	badTemp := float32(2.5)
	cfg.Models.DefaultChain[0].Temperature = &badTemp
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for models.default_chain temperature")
	}

	cfg = Default()
	cfg.Specflow.DefaultExecutionMode = "legacy"
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for specflow.default_execution_mode")
	}

	cfg = Default()
	cfg.Specflow.SwarmWidth = 0
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for specflow.swarm_width")
	}
}

func TestValidateRejectsInvalidLogLevel(t *testing.T) {
	cfg := Default()
	cfg.Logging.Level = "trace"
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for invalid logging.level")
	}
}

func TestApplyDefaults_OpenAICompatibleAndGemini(t *testing.T) {
	cfg := Default()
	cfg.Models.Providers.Gemini = ProviderConfig{}
	cfg.Models.Providers.OpenAICompatible = map[string]ProviderConfig{
		"wavespeed.ai": {},
	}
	cfg.applyDefaults()

	if cfg.Models.Providers.Gemini.BaseURL != "https://generativelanguage.googleapis.com/v1beta" {
		t.Fatalf("unexpected gemini base_url default: %q", cfg.Models.Providers.Gemini.BaseURL)
	}
	if cfg.Models.Providers.Gemini.APIKeyEnv != "GEMINI_API_KEY" {
		t.Fatalf("unexpected gemini api_key_env default: %q", cfg.Models.Providers.Gemini.APIKeyEnv)
	}
	wavespeed := cfg.Models.Providers.OpenAICompatible["wavespeed.ai"]
	if wavespeed.APIKeyEnv != "WAVESPEED_AI_API_KEY" {
		t.Fatalf("unexpected openai_compatible api_key_env default: %q", wavespeed.APIKeyEnv)
	}
	if wavespeed.Timeout <= 0 {
		t.Fatalf("expected openai_compatible timeout default to be set")
	}
}

func TestValidateRejectsReservedOpenAICompatibleProviderName(t *testing.T) {
	cfg := Default()
	cfg.Models.Providers.OpenAICompatible = map[string]ProviderConfig{
		"openai": {
			BaseURL: "https://example.com/v1",
		},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for reserved openai_compatible provider name")
	}
}

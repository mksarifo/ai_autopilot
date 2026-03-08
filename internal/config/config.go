package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/logging"
	"autopilot/internal/safeio"

	"gopkg.in/yaml.v3"
)

// Package config provides configuration loading for models, tools, runtime, and TUI.

type Config struct {
	ProjectName string                 `yaml:"project_name"`
	Env         map[string]string      `yaml:"env"`
	Logging     LoggingConfig          `yaml:"logging"`
	Models      ModelsConfig           `yaml:"models"`
	Agents      map[string]agents.Spec `yaml:"agents"`
	Tools       ToolsConfig            `yaml:"tools"`
	Runtime     RuntimeConfig          `yaml:"runtime"`
	Specflow    SpecflowConfig         `yaml:"specflow"`
	TUI         TUIConfig              `yaml:"tui"`
}

type LoggingConfig struct {
	File       string `yaml:"file"`
	Level      string `yaml:"level"`
	AlsoStderr bool   `yaml:"also_stderr"`
}

type ModelsConfig struct {
	DefaultChain []agents.ModelTarget `yaml:"default_chain"`
	Providers    ProviderConfigs      `yaml:"providers"`
}

type ProviderConfigs struct {
	Ollama           ProviderConfig            `yaml:"ollama"`
	OpenAI           ProviderConfig            `yaml:"openai"`
	OpenRouter       ProviderConfig            `yaml:"openrouter"`
	Gemini           ProviderConfig            `yaml:"gemini"`
	OpenAICompatible map[string]ProviderConfig `yaml:"openai_compatible"`
}

type ProviderConfig struct {
	Enabled      *bool         `yaml:"enabled"`
	BaseURL      string        `yaml:"base_url"`
	APIKey       string        `yaml:"api_key"`
	APIKeyEnv    string        `yaml:"api_key_env"`
	DefaultModel string        `yaml:"default_model"`
	Timeout      time.Duration `yaml:"timeout"`
}

type ToolsConfig struct {
	RgSearchTimeout       time.Duration `yaml:"rg_search_timeout"`
	ReadFileMaxLines      int           `yaml:"read_file_max_lines"`
	ApplyPatchMaxDiff     int64         `yaml:"apply_patch_max_diff_bytes"`
	RunCmdTimeout         time.Duration `yaml:"run_cmd_timeout"`
	RunCmdAllowlist       []string      `yaml:"run_cmd_allowlist"`
	RunCmdMaxOutputLines  int           `yaml:"run_cmd_max_output_lines"`
	ProjectTreeMaxDepth   int           `yaml:"project_tree_max_depth"`
	ProjectTreeMaxEntries int           `yaml:"project_tree_max_entries"`
}

type RuntimeConfig struct {
	DefaultAgent          string         `yaml:"default_agent"`
	DefaultMaxSteps       int            `yaml:"default_max_steps"`
	DefaultStepTimeout    time.Duration  `yaml:"default_step_timeout"`
	FirstTokenTimeout     time.Duration  `yaml:"first_token_timeout"`
	ProviderStrikeLimit   int            `yaml:"provider_strike_limit"`
	AgentParallelSpawns   map[string]int `yaml:"agent_parallel_spawns"`
	MaxToolCalls          int            `yaml:"max_tool_calls"`
	ToolMinInterval       time.Duration  `yaml:"tool_min_interval"`
	SensitiveTools        []string       `yaml:"sensitive_tools"`
	ToolConfirmTimeout    time.Duration  `yaml:"tool_confirm_timeout"`
	MaxRepeatDelegations  int            `yaml:"max_repeat_delegations"`
	MaxRepeatedToolErrors int            `yaml:"max_repeated_tool_errors"`
	MaxDelegateDepth      int            `yaml:"max_delegate_depth"`
	PatchConfirmTimeout   time.Duration  `yaml:"patch_confirm_timeout"`
}

type SpecflowConfig struct {
	DefaultExecutionMode string `yaml:"default_execution_mode"`
	ApprovalPolicy       string `yaml:"approval_policy"`
	AssumptionPolicy     string `yaml:"assumption_policy"`
	VerificationPolicy   string `yaml:"verification_policy"`
	EscalationPolicy     string `yaml:"escalation_policy"`
	MaxTaskRetries       int    `yaml:"max_task_retries"`
	SwarmWidth           int    `yaml:"swarm_width"`
}

type TUIConfig struct {
	MaxLogLines      int  `yaml:"max_log_lines"`
	ShowRawEnvelopes bool `yaml:"show_raw_envelopes"`
}

const defaultModelTargetTemperature float32 = 0.2

var customProviderNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,63}$`)

// Default returns a config with production-safe defaults.
func Default() Config {
	cfg := Config{
		ProjectName: "autopilot",
		Env:         map[string]string{},
		Logging: LoggingConfig{
			File:       "autopilot.log",
			Level:      "info",
			AlsoStderr: false,
		},
		Models: ModelsConfig{
			DefaultChain: []agents.ModelTarget{
				{Provider: "ollama", Model: "qwen3:8b", Temperature: float32Ptr(defaultModelTargetTemperature)},
				{Provider: "openai", Model: "gpt-4.1-mini", Temperature: float32Ptr(defaultModelTargetTemperature)},
				{Provider: "openrouter", Model: "openai/gpt-4.1-mini", Temperature: float32Ptr(defaultModelTargetTemperature)},
			},
			Providers: ProviderConfigs{
				Ollama: ProviderConfig{
					BaseURL:      "http://127.0.0.1:11434",
					DefaultModel: "qwen3:8b",
					Timeout:      120 * time.Second,
				},
				OpenAI: ProviderConfig{
					BaseURL:      "https://api.openai.com/v1",
					APIKeyEnv:    "OPENAI_API_KEY",
					DefaultModel: "gpt-4.1-mini",
					Timeout:      120 * time.Second,
				},
				OpenRouter: ProviderConfig{
					BaseURL:      "https://openrouter.ai/api/v1",
					APIKeyEnv:    "OPENROUTER_API_KEY",
					DefaultModel: "openai/gpt-4.1-mini",
					Timeout:      120 * time.Second,
				},
				Gemini: ProviderConfig{
					BaseURL:      "https://generativelanguage.googleapis.com/v1beta",
					APIKeyEnv:    "GEMINI_API_KEY",
					DefaultModel: "gemini-2.0-flash",
					Timeout:      120 * time.Second,
				},
				OpenAICompatible: map[string]ProviderConfig{},
			},
		},
		Agents: map[string]agents.Spec{},
		Tools: ToolsConfig{
			RgSearchTimeout:       10 * time.Second,
			ReadFileMaxLines:      2000,
			ApplyPatchMaxDiff:     2 * 1024 * 1024,
			RunCmdTimeout:         20 * time.Second,
			RunCmdAllowlist:       []string{"go test", "go vet", "go fmt", "npm test", "npm run", "pnpm test", "pnpm run", "cargo test", "pytest"},
			RunCmdMaxOutputLines:  200,
			ProjectTreeMaxDepth:   6,
			ProjectTreeMaxEntries: 500,
		},
		Runtime: RuntimeConfig{
			DefaultAgent:          agents.AgentOrchestrator,
			DefaultMaxSteps:       8,
			DefaultStepTimeout:    12 * time.Second,
			FirstTokenTimeout:     4 * time.Second,
			ProviderStrikeLimit:   1,
			AgentParallelSpawns:   map[string]int{agents.AgentEditor: 2},
			MaxToolCalls:          80,
			ToolMinInterval:       0,
			SensitiveTools:        []string{"run_cmd"},
			ToolConfirmTimeout:    90 * time.Second,
			MaxRepeatDelegations:  3,
			MaxRepeatedToolErrors: 4,
			MaxDelegateDepth:      2,
			PatchConfirmTimeout:   120 * time.Second,
		},
		Specflow: SpecflowConfig{
			DefaultExecutionMode: "autonomous",
			ApprovalPolicy:       "escalation_only",
			AssumptionPolicy:     "bounded_assumptions",
			VerificationPolicy:   "both",
			EscalationPolicy:     "stop_on_blocked",
			MaxTaskRetries:       3,
			SwarmWidth:           3,
		},
		TUI: TUIConfig{
			MaxLogLines:      1200,
			ShowRawEnvelopes: false,
		},
	}
	return cfg
}

// Load reads configuration from the given YAML file path.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config: %w", err)
	}
	defer safeio.Close(f)

	cfg := Default()
	dec := yaml.NewDecoder(f)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Env == nil {
		c.Env = map[string]string{}
	}
	if strings.TrimSpace(c.ProjectName) == "" {
		c.ProjectName = "autopilot"
	}
	if c.Agents == nil {
		c.Agents = map[string]agents.Spec{}
	}
	if strings.TrimSpace(c.Logging.File) == "" {
		c.Logging.File = "autopilot.log"
	}
	if strings.TrimSpace(c.Logging.Level) == "" {
		c.Logging.Level = "info"
	}
	if c.Runtime.DefaultAgent == "" {
		c.Runtime.DefaultAgent = agents.AgentOrchestrator
	}
	if c.Runtime.DefaultMaxSteps <= 0 {
		c.Runtime.DefaultMaxSteps = 8
	}
	if c.Runtime.DefaultStepTimeout <= 0 {
		c.Runtime.DefaultStepTimeout = 12 * time.Second
	}
	if c.Runtime.FirstTokenTimeout <= 0 {
		c.Runtime.FirstTokenTimeout = 4 * time.Second
	}
	if c.Runtime.ProviderStrikeLimit <= 0 {
		c.Runtime.ProviderStrikeLimit = 1
	}
	if c.Runtime.AgentParallelSpawns == nil {
		c.Runtime.AgentParallelSpawns = Default().Runtime.AgentParallelSpawns
	}
	if c.Runtime.MaxToolCalls <= 0 {
		c.Runtime.MaxToolCalls = 80
	}
	if c.Runtime.ToolMinInterval < 0 {
		c.Runtime.ToolMinInterval = 0
	}
	if c.Runtime.SensitiveTools == nil {
		c.Runtime.SensitiveTools = Default().Runtime.SensitiveTools
	}
	if c.Runtime.ToolConfirmTimeout <= 0 {
		c.Runtime.ToolConfirmTimeout = 90 * time.Second
	}
	if c.Runtime.MaxRepeatDelegations <= 0 {
		c.Runtime.MaxRepeatDelegations = 3
	}
	if c.Runtime.MaxRepeatedToolErrors <= 0 {
		c.Runtime.MaxRepeatedToolErrors = 4
	}
	if c.Runtime.MaxDelegateDepth <= 0 {
		c.Runtime.MaxDelegateDepth = 2
	}
	if c.Runtime.PatchConfirmTimeout <= 0 {
		c.Runtime.PatchConfirmTimeout = 120 * time.Second
	}
	if strings.TrimSpace(c.Specflow.DefaultExecutionMode) == "" {
		c.Specflow.DefaultExecutionMode = Default().Specflow.DefaultExecutionMode
	}
	if strings.TrimSpace(c.Specflow.ApprovalPolicy) == "" {
		c.Specflow.ApprovalPolicy = Default().Specflow.ApprovalPolicy
	}
	if strings.TrimSpace(c.Specflow.AssumptionPolicy) == "" {
		c.Specflow.AssumptionPolicy = Default().Specflow.AssumptionPolicy
	}
	if strings.TrimSpace(c.Specflow.VerificationPolicy) == "" {
		c.Specflow.VerificationPolicy = Default().Specflow.VerificationPolicy
	}
	if strings.TrimSpace(c.Specflow.EscalationPolicy) == "" {
		c.Specflow.EscalationPolicy = Default().Specflow.EscalationPolicy
	}
	if c.Specflow.MaxTaskRetries <= 0 {
		c.Specflow.MaxTaskRetries = Default().Specflow.MaxTaskRetries
	}
	if c.Specflow.SwarmWidth <= 0 {
		c.Specflow.SwarmWidth = Default().Specflow.SwarmWidth
	}
	if c.Tools.RgSearchTimeout <= 0 {
		c.Tools.RgSearchTimeout = 10 * time.Second
	}
	if c.Tools.ReadFileMaxLines <= 0 {
		c.Tools.ReadFileMaxLines = 2000
	}
	if c.Tools.ApplyPatchMaxDiff <= 0 {
		c.Tools.ApplyPatchMaxDiff = 2 * 1024 * 1024
	}
	if c.Tools.RunCmdTimeout <= 0 {
		c.Tools.RunCmdTimeout = 20 * time.Second
	}
	if c.Tools.RunCmdMaxOutputLines <= 0 {
		c.Tools.RunCmdMaxOutputLines = 200
	}
	if c.Tools.ProjectTreeMaxDepth <= 0 {
		c.Tools.ProjectTreeMaxDepth = 6
	}
	if c.Tools.ProjectTreeMaxEntries <= 0 {
		c.Tools.ProjectTreeMaxEntries = 500
	}
	if len(c.Tools.RunCmdAllowlist) == 0 {
		c.Tools.RunCmdAllowlist = Default().Tools.RunCmdAllowlist
	}
	if c.TUI.MaxLogLines <= 0 {
		c.TUI.MaxLogLines = 1200
	}
	if len(c.Models.DefaultChain) == 0 {
		c.Models.DefaultChain = Default().Models.DefaultChain
	}
	applyModelChainDefaults(c.Models.DefaultChain)
	for id, spec := range c.Agents {
		if len(spec.ModelChain) > 0 {
			applyModelChainDefaults(spec.ModelChain)
			c.Agents[id] = spec
		}
	}
	if c.Models.Providers.Ollama.BaseURL == "" {
		c.Models.Providers.Ollama.BaseURL = Default().Models.Providers.Ollama.BaseURL
	}
	if c.Models.Providers.Ollama.DefaultModel == "" {
		c.Models.Providers.Ollama.DefaultModel = Default().Models.Providers.Ollama.DefaultModel
	}
	if c.Models.Providers.Ollama.Timeout <= 0 {
		c.Models.Providers.Ollama.Timeout = Default().Models.Providers.Ollama.Timeout
	}
	if c.Models.Providers.OpenAI.BaseURL == "" {
		c.Models.Providers.OpenAI.BaseURL = Default().Models.Providers.OpenAI.BaseURL
	}
	if c.Models.Providers.OpenAI.APIKeyEnv == "" {
		c.Models.Providers.OpenAI.APIKeyEnv = Default().Models.Providers.OpenAI.APIKeyEnv
	}
	if c.Models.Providers.OpenAI.DefaultModel == "" {
		c.Models.Providers.OpenAI.DefaultModel = Default().Models.Providers.OpenAI.DefaultModel
	}
	if c.Models.Providers.OpenAI.Timeout <= 0 {
		c.Models.Providers.OpenAI.Timeout = Default().Models.Providers.OpenAI.Timeout
	}
	if c.Models.Providers.OpenRouter.BaseURL == "" {
		c.Models.Providers.OpenRouter.BaseURL = Default().Models.Providers.OpenRouter.BaseURL
	}
	if c.Models.Providers.OpenRouter.APIKeyEnv == "" {
		c.Models.Providers.OpenRouter.APIKeyEnv = Default().Models.Providers.OpenRouter.APIKeyEnv
	}
	if c.Models.Providers.OpenRouter.DefaultModel == "" {
		c.Models.Providers.OpenRouter.DefaultModel = Default().Models.Providers.OpenRouter.DefaultModel
	}
	if c.Models.Providers.OpenRouter.Timeout <= 0 {
		c.Models.Providers.OpenRouter.Timeout = Default().Models.Providers.OpenRouter.Timeout
	}
	if c.Models.Providers.Gemini.BaseURL == "" {
		c.Models.Providers.Gemini.BaseURL = Default().Models.Providers.Gemini.BaseURL
	}
	if c.Models.Providers.Gemini.APIKeyEnv == "" {
		c.Models.Providers.Gemini.APIKeyEnv = Default().Models.Providers.Gemini.APIKeyEnv
	}
	if c.Models.Providers.Gemini.DefaultModel == "" {
		c.Models.Providers.Gemini.DefaultModel = Default().Models.Providers.Gemini.DefaultModel
	}
	if c.Models.Providers.Gemini.Timeout <= 0 {
		c.Models.Providers.Gemini.Timeout = Default().Models.Providers.Gemini.Timeout
	}
	if c.Models.Providers.OpenAICompatible == nil {
		c.Models.Providers.OpenAICompatible = map[string]ProviderConfig{}
	}
	for name, pcfg := range c.Models.Providers.OpenAICompatible {
		if pcfg.BaseURL == "" {
			pcfg.BaseURL = Default().Models.Providers.OpenAI.BaseURL
		}
		if pcfg.APIKeyEnv == "" {
			pcfg.APIKeyEnv = defaultOpenAICompatibleAPIKeyEnv(name)
		}
		if pcfg.DefaultModel == "" {
			pcfg.DefaultModel = Default().Models.Providers.OpenAI.DefaultModel
		}
		if pcfg.Timeout <= 0 {
			pcfg.Timeout = Default().Models.Providers.OpenAI.Timeout
		}
		c.Models.Providers.OpenAICompatible[name] = pcfg
	}
}

func applyModelChainDefaults(chain []agents.ModelTarget) {
	for i := range chain {
		if chain[i].Temperature == nil {
			chain[i].Temperature = float32Ptr(defaultModelTargetTemperature)
		}
	}
}

func defaultOpenAICompatibleAPIKeyEnv(providerName string) string {
	providerName = strings.TrimSpace(strings.ToUpper(providerName))
	if providerName == "" {
		return "OPENAI_COMPATIBLE_API_KEY"
	}
	var b strings.Builder
	lastUnderscore := false
	for _, r := range providerName {
		switch {
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r)
			lastUnderscore = false
		case r >= '0' && r <= '9':
			b.WriteRune(r)
			lastUnderscore = false
		default:
			if !lastUnderscore {
				b.WriteByte('_')
				lastUnderscore = true
			}
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "OPENAI_COMPATIBLE"
	}
	return out + "_API_KEY"
}

func float32Ptr(v float32) *float32 {
	x := v
	return &x
}

// Validate performs consistency checks.
func (c *Config) Validate() error {
	if _, err := logging.ParseLevel(c.Logging.Level); err != nil {
		return fmt.Errorf("logging.level: %w", err)
	}
	if len(c.Models.DefaultChain) == 0 {
		return fmt.Errorf("models.default_chain must not be empty")
	}
	if c.Runtime.DefaultStepTimeout <= 0 {
		return fmt.Errorf("runtime.default_step_timeout must be > 0")
	}
	if c.Runtime.FirstTokenTimeout <= 0 {
		return fmt.Errorf("runtime.first_token_timeout must be > 0")
	}
	if c.Runtime.ProviderStrikeLimit < 1 {
		return fmt.Errorf("runtime.provider_strike_limit must be >= 1")
	}
	for agentID, limit := range c.Runtime.AgentParallelSpawns {
		if strings.TrimSpace(agentID) == "" {
			return fmt.Errorf("runtime.agent_parallel_spawns has empty agent id")
		}
		if limit < 1 {
			return fmt.Errorf("runtime.agent_parallel_spawns.%s must be >= 1", agentID)
		}
	}
	if c.Runtime.MaxToolCalls < 1 {
		return fmt.Errorf("runtime.max_tool_calls must be >= 1")
	}
	if c.Runtime.ToolMinInterval < 0 {
		return fmt.Errorf("runtime.tool_min_interval must be >= 0")
	}
	if c.Runtime.ToolConfirmTimeout <= 0 {
		return fmt.Errorf("runtime.tool_confirm_timeout must be > 0")
	}
	for i, toolName := range c.Runtime.SensitiveTools {
		if strings.TrimSpace(toolName) == "" {
			return fmt.Errorf("runtime.sensitive_tools[%d] must not be empty", i)
		}
	}
	if c.Runtime.MaxRepeatDelegations < 1 {
		return fmt.Errorf("runtime.max_repeat_delegations must be >= 1")
	}
	if c.Runtime.MaxRepeatedToolErrors < 1 {
		return fmt.Errorf("runtime.max_repeated_tool_errors must be >= 1")
	}
	if !oneOf(strings.TrimSpace(c.Specflow.DefaultExecutionMode), "interactive", "autonomous") {
		return fmt.Errorf("specflow.default_execution_mode must be one of interactive, autonomous")
	}
	if !oneOf(strings.TrimSpace(c.Specflow.ApprovalPolicy), "manual", "escalation_only", "auto") {
		return fmt.Errorf("specflow.approval_policy must be one of manual, escalation_only, auto")
	}
	if !oneOf(strings.TrimSpace(c.Specflow.AssumptionPolicy), "ask_first", "bounded_assumptions") {
		return fmt.Errorf("specflow.assumption_policy must be one of ask_first, bounded_assumptions")
	}
	if !oneOf(strings.TrimSpace(c.Specflow.VerificationPolicy), "task_level", "batch_level", "both") {
		return fmt.Errorf("specflow.verification_policy must be one of task_level, batch_level, both")
	}
	if !oneOf(strings.TrimSpace(c.Specflow.EscalationPolicy), "stop_on_blocked", "continue_on_noncritical") {
		return fmt.Errorf("specflow.escalation_policy must be one of stop_on_blocked, continue_on_noncritical")
	}
	if c.Specflow.MaxTaskRetries < 1 {
		return fmt.Errorf("specflow.max_task_retries must be >= 1")
	}
	if c.Specflow.SwarmWidth < 1 {
		return fmt.Errorf("specflow.swarm_width must be >= 1")
	}
	for i, mt := range c.Models.DefaultChain {
		if strings.TrimSpace(mt.Provider) == "" || strings.TrimSpace(mt.Model) == "" {
			return fmt.Errorf("models.default_chain[%d] must include provider and model", i)
		}
		if mt.Temperature != nil && (*mt.Temperature <= 0 || *mt.Temperature > 2) {
			return fmt.Errorf("models.default_chain[%d].temperature must be > 0 and <= 2", i)
		}
	}
	for id, spec := range c.Agents {
		if spec.ID != "" && spec.ID != id {
			return fmt.Errorf("agents.%s has mismatched id %q", id, spec.ID)
		}
		for i, mt := range spec.ModelChain {
			if strings.TrimSpace(mt.Provider) == "" || strings.TrimSpace(mt.Model) == "" {
				return fmt.Errorf("agents.%s.model_chain[%d] must include provider and model", id, i)
			}
			if mt.Temperature != nil && (*mt.Temperature <= 0 || *mt.Temperature > 2) {
				return fmt.Errorf("agents.%s.model_chain[%d].temperature must be > 0 and <= 2", id, i)
			}
		}
	}
	if err := validateProviderBaseURL("models.providers.ollama.base_url", c.Models.Providers.Ollama.BaseURL); err != nil {
		return err
	}
	if err := validateProviderBaseURL("models.providers.openai.base_url", c.Models.Providers.OpenAI.BaseURL); err != nil {
		return err
	}
	if err := validateProviderBaseURL("models.providers.openrouter.base_url", c.Models.Providers.OpenRouter.BaseURL); err != nil {
		return err
	}
	if err := validateProviderBaseURL("models.providers.gemini.base_url", c.Models.Providers.Gemini.BaseURL); err != nil {
		return err
	}
	for name, pcfg := range c.Models.Providers.OpenAICompatible {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			return fmt.Errorf("models.providers.openai_compatible contains empty provider name")
		}
		if !customProviderNamePattern.MatchString(trimmed) {
			return fmt.Errorf("models.providers.openai_compatible.%s provider name is invalid (allowed: lowercase letters, numbers, '.', '-', '_')", name)
		}
		if isReservedProviderName(trimmed) {
			return fmt.Errorf("models.providers.openai_compatible.%s conflicts with reserved provider name", name)
		}
		fieldPrefix := fmt.Sprintf("models.providers.openai_compatible.%s", name)
		if err := validateProviderBaseURL(fieldPrefix+".base_url", pcfg.BaseURL); err != nil {
			return err
		}
	}
	return nil
}

func validateProviderBaseURL(field, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("%s must not be empty", field)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s invalid: %w", field, err)
	}
	if strings.TrimSpace(u.Scheme) == "" || strings.TrimSpace(u.Host) == "" {
		return fmt.Errorf("%s must include scheme and host", field)
	}
	return nil
}

func isReservedProviderName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "openai", "openrouter", "ollama", "gemini":
		return true
	default:
		return false
	}
}

// ApplyEnv sets environment variables from Config.Env.
func (c *Config) ApplyEnv() error {
	for k, v := range c.Env {
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("set env %s: %w", k, err)
		}
	}
	return nil
}

// BuildAgentSpecs merges built-in agents with user overrides.
func (c *Config) BuildAgentSpecs() (map[string]agents.Spec, error) {
	base := agents.CloneSpecs(agents.BuiltinSpecs())

	for id, override := range c.Agents {
		if override.ID == "" {
			override.ID = id
		}
		if existing, ok := base[id]; ok {
			base[id] = agents.MergeSpec(existing, override)
			continue
		}

		// New custom agent must define minimum required fields.
		if strings.TrimSpace(override.SystemPrompt) == "" {
			return nil, fmt.Errorf("agents.%s.system_prompt is required", id)
		}
		if len(override.AllowedTools) == 0 {
			return nil, fmt.Errorf("agents.%s.allowed_tools is required", id)
		}
		if override.MaxSteps <= 0 {
			override.MaxSteps = c.Runtime.DefaultMaxSteps
		}
		if override.StepTimeout <= 0 {
			override.StepTimeout = c.Runtime.DefaultStepTimeout
		}
		base[id] = override
	}

	for id, spec := range base {
		if spec.ID == "" {
			spec.ID = id
		}
		if spec.MaxSteps <= 0 {
			spec.MaxSteps = c.Runtime.DefaultMaxSteps
		}
		if spec.StepTimeout <= 0 {
			spec.StepTimeout = c.Runtime.DefaultStepTimeout
		}
		base[id] = spec
	}

	if _, ok := base[c.Runtime.DefaultAgent]; !ok {
		return nil, fmt.Errorf("runtime.default_agent %q is not defined", c.Runtime.DefaultAgent)
	}
	return base, nil
}

// ProviderEnabled determines whether a provider is enabled by config.
// nil means enabled-by-default.
func ProviderEnabled(cfg ProviderConfig) bool {
	if cfg.Enabled == nil {
		return true
	}
	return *cfg.Enabled
}

// ResolveAPIKey returns configured API key and whether one was found.
func ResolveAPIKey(cfg ProviderConfig) (string, bool) {
	if cfg.APIKey != "" {
		return cfg.APIKey, true
	}
	if cfg.APIKeyEnv != "" {
		if val := os.Getenv(cfg.APIKeyEnv); val != "" {
			return val, true
		}
		// Compatibility path: if users place a literal API key value into api_key_env,
		// accept it to avoid silent provider disablement.
		if looksLikeAPIKeyLiteral(cfg.APIKeyEnv) {
			return cfg.APIKeyEnv, true
		}
	}
	return "", false
}

func looksLikeAPIKeyLiteral(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || strings.Contains(v, " ") {
		return false
	}
	// Common provider key prefixes.
	if strings.HasPrefix(v, "sk-") || strings.HasPrefix(v, "or-") || strings.HasPrefix(v, "AIza") {
		return true
	}
	// Treat UPPER_SNAKE_CASE names as env var identifiers, not literal keys.
	if isLikelyEnvVarName(v) {
		return false
	}
	// Accept long token-like values often used by third-party OpenAI-compatible providers.
	if len(v) >= 32 && isHexString(v) {
		return true
	}
	return len(v) >= 24
}

func isLikelyEnvVarName(v string) bool {
	if v == "" {
		return false
	}
	hasLetter := false
	for _, r := range v {
		switch {
		case r >= 'A' && r <= 'Z':
			hasLetter = true
		case r >= '0' && r <= '9':
		case r == '_':
		default:
			return false
		}
	}
	return hasLetter
}

func isHexString(v string) bool {
	if v == "" {
		return false
	}
	for _, r := range v {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			continue
		}
		return false
	}
	return true
}

func oneOf(value string, allowed ...string) bool {
	value = strings.TrimSpace(strings.ToLower(value))
	for _, item := range allowed {
		if value == item {
			return true
		}
	}
	return false
}

// RunCmdAllowlistPrefixes parses configured allowlist strings into argv prefixes.
func (c *Config) RunCmdAllowlistPrefixes() [][]string {
	prefixes := make([][]string, 0, len(c.Tools.RunCmdAllowlist))
	for _, item := range c.Tools.RunCmdAllowlist {
		tokens := strings.Fields(item)
		if len(tokens) == 0 {
			continue
		}
		prefixes = append(prefixes, tokens)
	}
	return prefixes
}

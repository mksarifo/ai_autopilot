package main

import (
	"context"
	"fmt"
	"io"
	stdlog "log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/config"
	"autopilot/internal/logging"
	"autopilot/internal/models"
	"autopilot/internal/repo"
	"autopilot/internal/runtime"
	"autopilot/internal/safeio"
	"autopilot/internal/specflow"
	"autopilot/internal/tools"
	"autopilot/internal/tui"
)

var appLogger *logging.Logger
var appLoggerAlsoStderr bool

func main() {
	cwd, err := os.Getwd()
	if err != nil {
		fatalf("failed to determine working directory: %v", err)
	}

	root, err := repo.DetectRoot(cwd)
	if err != nil {
		fatalf("failed to detect repository root from %s: %v", cwd, err)
	}

	cfg, err := loadConfig(root.Path)
	if err != nil {
		fatalf("failed to load configuration: %v", err)
	}
	if err := cfg.ApplyEnv(); err != nil {
		fatalf("failed to apply env from configuration: %v", err)
	}

	logger, logFile, logPath, err := setupLogger(root.Path, cfg)
	if err != nil {
		fatalf("failed to initialize file logger: %v", err)
	}
	defer safeio.Close(logFile)
	appLogger = logger
	appLoggerAlsoStderr = cfg.Logging.AlsoStderr
	appLogger.Infow(
		"startup",
		logging.F("app", "autopilot"),
		logging.F("repo_root", root.Path),
		logging.F("log_file", logPath),
	)

	specs, err := cfg.BuildAgentSpecs()
	if err != nil {
		fatalf("invalid agent configuration: %v", err)
	}

	router := models.NewRouter()
	if err := registerModelClients(router, cfg); err != nil {
		fatalf("failed to configure model clients: %v", err)
	}

	registry, err := registerTools(cfg)
	if err != nil {
		fatalf("failed to configure tools: %v", err)
	}
	healthLines, healthDegraded := startupProviderHealth(cfg, appLogger)

	rt := runtime.New(router, registry, specs, root.Path, runtime.Options{
		DefaultAgentID:        cfg.Runtime.DefaultAgent,
		DefaultModelChain:     cfg.Models.DefaultChain,
		DefaultMaxSteps:       cfg.Runtime.DefaultMaxSteps,
		DefaultStepTimeout:    cfg.Runtime.DefaultStepTimeout,
		FirstTokenTimeout:     cfg.Runtime.FirstTokenTimeout,
		ProviderStrikeLimit:   cfg.Runtime.ProviderStrikeLimit,
		MaxToolCalls:          cfg.Runtime.MaxToolCalls,
		ToolMinInterval:       cfg.Runtime.ToolMinInterval,
		SensitiveTools:        cfg.Runtime.SensitiveTools,
		ToolConfirmTimeout:    cfg.Runtime.ToolConfirmTimeout,
		MaxRepeatDelegations:  cfg.Runtime.MaxRepeatDelegations,
		MaxRepeatedToolErrors: cfg.Runtime.MaxRepeatedToolErrors,
		MaxDelegateDepth:      cfg.Runtime.MaxDelegateDepth,
		PatchConfirmTimeout:   cfg.Runtime.PatchConfirmTimeout,
		Logger:                appLogger,
	})
	specCtl := specflow.NewControllerWithOptions(rt, root.Path, appLogger, specflow.Options{
		DefaultExecutionMode: specflow.ExecutionMode(strings.ToLower(strings.TrimSpace(cfg.Specflow.DefaultExecutionMode))),
		ApprovalPolicy:       strings.TrimSpace(cfg.Specflow.ApprovalPolicy),
		AssumptionPolicy:     strings.TrimSpace(cfg.Specflow.AssumptionPolicy),
		VerificationPolicy:   strings.TrimSpace(cfg.Specflow.VerificationPolicy),
		EscalationPolicy:     strings.TrimSpace(cfg.Specflow.EscalationPolicy),
		MaxTaskRetries:       cfg.Specflow.MaxTaskRetries,
		SwarmWidth:           cfg.Specflow.SwarmWidth,
	})
	specCtl.SetAgentParallelSpawnLimits(cfg.Runtime.AgentParallelSpawns)

	if err := tui.Run(rt, tui.Options{
		MaxLogLines:      cfg.TUI.MaxLogLines,
		ShowRawEnvelopes: cfg.TUI.ShowRawEnvelopes,
		DefaultAgentID:   cfg.Runtime.DefaultAgent,
		AgentIDs:         sortedAgentIDs(specs),
		StartupHealth:    healthLines,
		HealthDegraded:   healthDegraded,
		SpecController:   specCtl,
		Logger:           appLogger,
	}); err != nil {
		fatalf("tui failed: %v", err)
	}
	appLogger.Infow("shutdown", logging.F("app", "autopilot"), logging.F("status", "clean_exit"))
}

func loadConfig(repoRoot string) (*config.Config, error) {
	paths := []string{
		filepath.Join(repoRoot, "autopilot.yaml"),
		filepath.Join(repoRoot, "cmd", "autopilot", "autopilot.yaml"),
	}
	for _, cfgPath := range paths {
		if _, err := os.Stat(cfgPath); err == nil {
			return config.Load(cfgPath)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	cfg := config.Default()
	return &cfg, nil
}

func registerModelClients(router *models.Router, cfg *config.Config) error {
	registered := 0

	if config.ProviderEnabled(cfg.Models.Providers.Ollama) {
		httpClient := &http.Client{Timeout: cfg.Models.Providers.Ollama.Timeout}
		client, err := models.NewOllamaClient(
			cfg.Models.Providers.Ollama.BaseURL,
			cfg.Models.Providers.Ollama.DefaultModel,
			httpClient,
		)
		if err != nil {
			return fmt.Errorf("create ollama client: %w", err)
		}
		router.AddClient(client)
		registered++
	}

	if config.ProviderEnabled(cfg.Models.Providers.OpenAI) {
		if key, ok := config.ResolveAPIKey(cfg.Models.Providers.OpenAI); ok {
			httpClient := &http.Client{Timeout: cfg.Models.Providers.OpenAI.Timeout}
			client, err := models.NewOpenAIClient(
				key,
				cfg.Models.Providers.OpenAI.BaseURL,
				cfg.Models.Providers.OpenAI.DefaultModel,
				httpClient,
			)
			if err != nil {
				return fmt.Errorf("create openai client: %w", err)
			}
			router.AddClient(client)
			registered++
		}
	}

	if config.ProviderEnabled(cfg.Models.Providers.OpenRouter) {
		if key, ok := config.ResolveAPIKey(cfg.Models.Providers.OpenRouter); ok {
			httpClient := &http.Client{Timeout: cfg.Models.Providers.OpenRouter.Timeout}
			client, err := models.NewOpenRouterClient(
				key,
				cfg.Models.Providers.OpenRouter.BaseURL,
				cfg.Models.Providers.OpenRouter.DefaultModel,
				httpClient,
			)
			if err != nil {
				return fmt.Errorf("create openrouter client: %w", err)
			}
			router.AddClient(client)
			registered++
		}
	}

	if config.ProviderEnabled(cfg.Models.Providers.Gemini) {
		if key, ok := config.ResolveAPIKey(cfg.Models.Providers.Gemini); ok {
			httpClient := &http.Client{Timeout: cfg.Models.Providers.Gemini.Timeout}
			client, err := models.NewGeminiClient(
				key,
				cfg.Models.Providers.Gemini.BaseURL,
				cfg.Models.Providers.Gemini.DefaultModel,
				httpClient,
			)
			if err != nil {
				return fmt.Errorf("create gemini client: %w", err)
			}
			router.AddClient(client)
			registered++
		}
	}

	for _, providerName := range sortedProviderConfigKeys(cfg.Models.Providers.OpenAICompatible) {
		providerCfg := cfg.Models.Providers.OpenAICompatible[providerName]
		if !config.ProviderEnabled(providerCfg) {
			continue
		}
		if key, ok := config.ResolveAPIKey(providerCfg); ok {
			httpClient := &http.Client{Timeout: providerCfg.Timeout}
			client, err := models.NewOpenAICompatibleClient(
				providerName,
				key,
				providerCfg.BaseURL,
				providerCfg.DefaultModel,
				httpClient,
			)
			if err != nil {
				return fmt.Errorf("create openai-compatible client %q: %w", providerName, err)
			}
			router.AddClient(client)
			registered++
		}
	}

	if registered == 0 {
		return fmt.Errorf("no model clients enabled/configured")
	}
	return nil
}

func registerTools(cfg *config.Config) (*tools.Registry, error) {
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewRgSearchTool(cfg.Tools.RgSearchTimeout)); err != nil {
		return nil, err
	}
	if err := reg.Register(tools.NewReadFileTool(cfg.Tools.ReadFileMaxLines)); err != nil {
		return nil, err
	}
	if err := reg.Register(tools.NewProjectTreeTool(cfg.Tools.ProjectTreeMaxEntries, cfg.Tools.ProjectTreeMaxDepth)); err != nil {
		return nil, err
	}
	if err := reg.Register(tools.NewWriteFileTool(int(cfg.Tools.ApplyPatchMaxDiff))); err != nil {
		return nil, err
	}
	if err := reg.Register(tools.NewApplyPatchTool(cfg.Tools.ApplyPatchMaxDiff)); err != nil {
		return nil, err
	}
	if err := reg.Register(tools.NewRunCmdTool(cfg.Tools.RunCmdTimeout, cfg.RunCmdAllowlistPrefixes(), cfg.Tools.RunCmdMaxOutputLines)); err != nil {
		return nil, err
	}
	return reg, nil
}

func setupLogger(repoRoot string, cfg *config.Config) (*logging.Logger, *os.File, string, error) {
	logPath := strings.TrimSpace(cfg.Logging.File)
	if logPath == "" {
		logPath = "autopilot.log"
	}
	if !filepath.IsAbs(logPath) {
		logPath = filepath.Join(repoRoot, logPath)
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil, nil, "", fmt.Errorf("create log directory for %s: %w", logPath, err)
	}

	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, nil, "", fmt.Errorf("open log file %s: %w", logPath, err)
	}
	level, err := logging.ParseLevel(cfg.Logging.Level)
	if err != nil {
		safeio.Close(logFile)
		return nil, nil, "", err
	}
	var sink io.Writer = logFile
	if cfg.Logging.AlsoStderr {
		sink = io.MultiWriter(logFile, os.Stderr)
	}
	base := stdlog.New(sink, "", stdlog.LstdFlags|stdlog.Lmicroseconds)
	logger := logging.New(base, level)
	return logger, logFile, logPath, nil
}

func fatalf(format string, args ...any) {
	if appLogger != nil {
		appLogger.Errorw("fatal", logging.F("error", fmt.Sprintf(format, args...)))
		if appLoggerAlsoStderr {
			os.Exit(1)
		}
	}
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func sortedAgentIDs(specs map[string]agents.Spec) []string {
	out := make([]string, 0, len(specs))
	for id := range specs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func sortedProviderConfigKeys(m map[string]config.ProviderConfig) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for key := range m {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func startupProviderHealth(cfg *config.Config, logger *logging.Logger) ([]string, bool) {
	lines := make([]string, 0, 3)
	degraded := false

	check := func(provider string, pcfg config.ProviderConfig, requireKey bool, path string, authMode string) {
		if !config.ProviderEnabled(pcfg) {
			line := fmt.Sprintf("%s: disabled", provider)
			lines = append(lines, line)
			if logger != nil {
				logger.Infow(
					"startup_health",
					logging.F("provider", provider),
					logging.F("status", "disabled"),
				)
			}
			return
		}

		key := ""
		if requireKey {
			resolved, ok := config.ResolveAPIKey(pcfg)
			if !ok {
				degraded = true
				line := fmt.Sprintf("%s: missing api key", provider)
				lines = append(lines, line)
				if logger != nil {
					logger.Warnw(
						"startup_health",
						logging.F("provider", provider),
						logging.F("status", "missing_api_key"),
					)
				}
				return
			}
			key = resolved
		}

		checkCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		ok, detail := probeProviderEndpoint(checkCtx, pcfg.BaseURL, path, key, authMode)
		cancel()
		if !ok {
			degraded = true
		}
		line := fmt.Sprintf("%s: %s", provider, detail)
		lines = append(lines, line)
		if logger != nil {
			if ok {
				logger.Infow(
					"startup_health",
					logging.F("provider", provider),
					logging.F("status", detail),
					logging.F("ok", true),
				)
			} else {
				logger.Warnw(
					"startup_health",
					logging.F("provider", provider),
					logging.F("status", detail),
					logging.F("ok", false),
				)
			}
		}
	}

	check("openrouter", cfg.Models.Providers.OpenRouter, true, "/models", "bearer")
	check("openai", cfg.Models.Providers.OpenAI, true, "/models", "bearer")
	check("gemini", cfg.Models.Providers.Gemini, true, "/models", "query")
	for _, providerName := range sortedProviderConfigKeys(cfg.Models.Providers.OpenAICompatible) {
		check(providerName, cfg.Models.Providers.OpenAICompatible[providerName], true, "/models", "bearer")
	}
	check("ollama", cfg.Models.Providers.Ollama, false, "/api/tags", "none")
	return lines, degraded
}

func probeProviderEndpoint(ctx context.Context, baseURL, path, apiKey, authMode string) (bool, string) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false, "invalid base_url"
	}
	u.Path = joinURLPathLocal(u.Path, path)
	if strings.EqualFold(authMode, "query") && strings.TrimSpace(apiKey) != "" {
		q := u.Query()
		q.Set("key", apiKey)
		u.RawQuery = q.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return false, "request build failed"
	}
	if strings.EqualFold(authMode, "bearer") && apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, trimProbeError(err.Error())
	}
	defer safeio.Close(resp.Body)

	switch resp.StatusCode {
	case http.StatusOK:
		return true, "ok"
	case http.StatusUnauthorized, http.StatusForbidden:
		return false, fmt.Sprintf("auth failed (%d)", resp.StatusCode)
	case http.StatusTooManyRequests:
		return false, "rate limited (429)"
	default:
		return false, fmt.Sprintf("http %d", resp.StatusCode)
	}
}

func joinURLPathLocal(basePath, suffix string) string {
	basePath = strings.TrimRight(strings.TrimSpace(basePath), "/")
	suffix = strings.TrimSpace(suffix)
	if suffix == "" {
		if basePath == "" {
			return "/"
		}
		return basePath
	}
	if !strings.HasPrefix(suffix, "/") {
		suffix = "/" + suffix
	}
	if basePath == "" {
		return suffix
	}
	return basePath + suffix
}

func trimProbeError(msg string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return "unreachable"
	}
	if len(msg) > 80 {
		return msg[:80] + "..."
	}
	return msg
}

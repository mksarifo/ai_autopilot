package specflow

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/models"
	"autopilot/internal/runtime"
	"autopilot/internal/tools"
)

type scriptedSpecClient struct {
	mu        sync.Mutex
	responses []string
	reqs      []models.Request
	onStream  func(models.Request)
}

func (c *scriptedSpecClient) Provider() string { return "fake" }

func (c *scriptedSpecClient) Stream(_ context.Context, req models.Request) (<-chan models.StreamEvent, error) {
	c.mu.Lock()
	idx := len(c.reqs)
	c.reqs = append(c.reqs, req)
	resp := ""
	if idx < len(c.responses) {
		resp = c.responses[idx]
	}
	hook := c.onStream
	c.mu.Unlock()
	if hook != nil {
		hook(req)
	}

	ch := make(chan models.StreamEvent, 2)
	if resp != "" {
		ch <- models.StreamEvent{Kind: models.StreamEventKindContent, Content: resp}
	}
	ch <- models.StreamEvent{Kind: models.StreamEventKindDone}
	close(ch)
	return ch, nil
}

type autonomousSpecClient struct {
	mu          sync.Mutex
	reqs        []models.Request
	featureName string
}

func (c *autonomousSpecClient) Provider() string { return "fake" }

func (c *autonomousSpecClient) Stream(ctx context.Context, req models.Request) (<-chan models.StreamEvent, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, req)
	c.mu.Unlock()

	content := strings.ToLower(joinMessages(req.Messages))
	hasToolResult := strings.Contains(content, `"type":"tool_result"`)
	resp := c.responseFor(content, hasToolResult)

	ch := make(chan models.StreamEvent, 2)
	ch <- models.StreamEvent{Kind: models.StreamEventKindContent, Content: resp}
	ch <- models.StreamEvent{Kind: models.StreamEventKindDone}
	close(ch)
	return ch, nil
}

func (c *autonomousSpecClient) responseFor(content string, hasToolResult bool) string {
	switch {
	case strings.Contains(content, "generate a short, accurate, repository-safe feature name slug"):
		name := strings.TrimSpace(c.featureName)
		if name == "" {
			name = "autonomous-workflow"
		}
		return mustJSON(nil, map[string]any{"type": "final", "content": name})
	case strings.Contains(content, "enhance the feature request into an implementation-ready brief"):
		return mustJSON(nil, map[string]any{
			"type": "final",
			"content": strings.Join([]string{
				"Enhanced feature brief:",
				"- Build an autonomous coding workflow.",
				"",
				"Scope and boundaries:",
				"- Implement repository-local autonomous execution only.",
				"",
				"Technical assumptions and defaults:",
				"- Use deterministic local artifacts and bounded assumptions.",
				"",
				"Acceptance drivers and quality gates:",
				"- WHEN execution completes THEN all tasks SHALL be closed with verification evidence.",
			}, "\n"),
		})
	case strings.Contains(content, "create or update the requirements document"):
		if hasToolResult {
			return mustJSON(nil, map[string]any{"type": "final", "content": "requirements ready"})
		}
		return mustJSON(nil, map[string]any{
			"type": "tool_call",
			"id":   "req_write",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", c.featureName, "requirements.md")),
				"content":     buildValidRequirementsDoc("local storage"),
				"create_dirs": true,
				"overwrite":   true,
			},
		})
	case strings.Contains(content, "create or update the design document"):
		if hasToolResult {
			return mustJSON(nil, map[string]any{"type": "final", "content": "design ready"})
		}
		return mustJSON(nil, map[string]any{
			"type": "tool_call",
			"id":   "design_write",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", c.featureName, "design.md")),
				"content":     buildValidDesignDoc(),
				"create_dirs": true,
				"overwrite":   true,
			},
		})
	case strings.Contains(content, "create or update the implementation tasks document"):
		if hasToolResult {
			return mustJSON(nil, map[string]any{"type": "final", "content": "tasks ready"})
		}
		return mustJSON(nil, map[string]any{
			"type": "tool_call",
			"id":   "tasks_write",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", c.featureName, "tasks.md")),
				"content":     buildAutonomousTasksDoc(),
				"create_dirs": true,
				"overwrite":   true,
			},
		})
	case strings.Contains(content, "implement exactly one task from the approved implementation plan"):
		if hasToolResult {
			return mustJSON(nil, map[string]any{"type": "final", "content": "task implementation complete"})
		}
		taskNum := extractTaskNumber(content)
		return mustJSON(nil, map[string]any{
			"type": "tool_call",
			"id":   "task_write",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join("generated", strings.ReplaceAll(taskNum, ".", "_")+".txt")),
				"content":     fmt.Sprintf("task %s complete\n", taskNum),
				"create_dirs": true,
				"overwrite":   true,
			},
		})
	case strings.Contains(content, "verify the implementation for one task"):
		return mustJSON(nil, map[string]any{"type": "final", "content": "Decision: pass\nSummary: verification passed\nFindings:\n- none"})
	case strings.Contains(content, "review the implementation for one task"):
		return mustJSON(nil, map[string]any{"type": "final", "content": "Decision: approve\nSummary: review passed\nFindings:\n- none"})
	default:
		return mustJSON(nil, map[string]any{"type": "final", "content": "ok"})
	}
}

func joinMessages(messages []models.Message) string {
	parts := make([]string, 0, len(messages))
	for _, msg := range messages {
		parts = append(parts, msg.Content)
	}
	return strings.Join(parts, "\n")
}

func extractTaskNumber(content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(strings.ToLower(line))
		if strings.HasPrefix(line, "task to execute:") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "task to execute:"))
			line = strings.TrimSuffix(line, ".")
			fields := strings.Fields(line)
			if len(fields) > 0 {
				return fields[0]
			}
		}
	}
	return "task"
}

func mustJSON(t *testing.T, v any) string {
	if t != nil {
		t.Helper()
	}
	raw, err := json.Marshal(v)
	if err != nil {
		if t != nil {
			t.Fatalf("marshal json: %v", err)
		}
		panic(err)
	}
	return string(raw)
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return raw
}

func buildValidRequirementsDoc(storageMode string) string {
	var b strings.Builder
	b.WriteString("# Requirements Document\n\n")
	b.WriteString("## Introduction\n\n")
	b.WriteString(strings.Repeat("Detailed scope, assumptions, constraints, quality gates, and explicit non-goals for v1 implementation with measurable acceptance conditions. ", 10))
	b.WriteString("\n\n")
	b.WriteString("## Requirements\n\n")
	for i := 1; i <= 7; i++ {
		fmt.Fprintf(&b, "### Requirement %d: Requirement %d title\n\n", i, i)
		b.WriteString("**User Story:** As a user, I want robust task management, so that I can reliably organize work.\n\n")
		fmt.Fprintf(&b, "**Clarification Links:** Q%d\n\n", i)
		b.WriteString("#### Acceptance Criteria\n\n")
		fmt.Fprintf(&b, "1. WHEN persistence occurs THEN the system SHALL use %s with deterministic conflict behavior, consistency checks, and observability signals for operational diagnostics.\n", storageMode)
		b.WriteString("2. IF invalid data is received THEN the system SHALL reject it, return structured validation diagnostics, and preserve previous consistent state without partial writes.\n")
		b.WriteString("3. WHEN failures occur THEN the system SHALL provide retry/fallback behavior, durable error visibility, and explicit operator-facing diagnostics for recovery workflows.\n\n")
	}
	return b.String()
}

func buildValidDesignDoc() string {
	overview := strings.Repeat("Goals, non-goals, assumptions, and constraints for the feature implementation with explicit scope boundaries. ", 8)
	architecture := strings.Repeat("Runtime topology, boundaries, data flow, and control flow details for the implementation are defined here. ", 8)
	components := strings.Join([]string{
		"### FeatureService\nResponsibilities, public API, and error cases.",
		"### PersistenceAdapter\nStorage interfaces, lifecycle, and failure behavior.",
		"### PresentationLayer\nUI/state boundaries and rendering behavior.",
	}, "\n\n") + "\n\n" + strings.Repeat("Concrete interface contracts and sequencing details for implementation. ", 8)
	dataModels := strings.Repeat("Fields, types, constraints, and persistence mapping for the primary data model are fully defined. ", 8)
	errorHandling := strings.Repeat("Validation, retry, timeout, fallback, diagnostics, and operator-facing recovery behavior are documented for failure handling. ", 8)
	testing := strings.Repeat("Unit, integration, and e2e verification plans with quality gates are defined. ", 8)
	return strings.Join([]string{
		"## Overview",
		overview,
		"## Architecture",
		architecture,
		"## Components and Interfaces",
		components,
		"## Data Models",
		dataModels,
		"## Error Handling",
		errorHandling,
		"## Testing Strategy",
		testing,
	}, "\n\n")
}

func buildAutonomousTasksDoc() string {
	lines := []string{
		"# Implementation Plan",
		"",
		"- [ ] 1. Initialize project scaffolding and baseline structure [parallel:foundation]",
		"  - Create the generated workspace output directories and baseline wiring",
		"  - _Requirements: 1.1_",
		"- [ ] 1.1 Generate task output seed file [parallel:foundation]",
		"  - Update generated/task_01.txt with concrete implementation output",
		"  - _Requirements: 1.2_",
		"- [ ] 1.2 Generate task output metadata [parallel:foundation]",
		"  - Update generated/task_02.txt with concrete implementation output",
		"  - _Requirements: 1.3_",
		"- [ ] 2. Establish verification harness [parallel:foundation]",
		"  - Create deterministic verification placeholders for the workflow",
		"  - _Requirements: 2.1_",
		"- [ ] 2.1 Generate verification fixture one [parallel:foundation]",
		"  - Update generated/task_03.txt with concrete implementation output",
		"  - _Requirements: 2.2_",
		"- [ ] 2.2 Generate verification fixture two [parallel:foundation]",
		"  - Update generated/task_04.txt with concrete implementation output",
		"  - _Requirements: 2.3_",
		"- [ ] 3. Implement workflow control surfaces",
		"  - Add the core workflow control behavior and state transitions",
		"  - _Requirements: 3.1_",
		"- [ ] 3.1 Generate workflow controller output",
		"  - Update generated/task_05.txt with concrete implementation output",
		"  - _Requirements: 3.2_",
		"- [ ] 3.2 Generate workflow persistence output",
		"  - Update generated/task_06.txt with concrete implementation output",
		"  - _Requirements: 3.3_",
		"- [ ] 4. Finalize autonomous mission artifacts",
		"  - Complete mission summaries and final generated outputs",
		"  - _Requirements: 4.1_",
		"- [ ] 4.1 Generate autonomous summary artifact",
		"  - Update generated/task_07.txt with concrete implementation output",
		"  - _Requirements: 4.2_",
		"- [ ] 4.2 Generate autonomous completion artifact",
		"  - Update generated/task_08.txt with concrete implementation output",
		"  - _Requirements: 4.3_",
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestValidateRequirementsDocument(t *testing.T) {
	valid := `# Requirements Document

## Introduction

Detailed intro describing scope boundaries, assumptions, and explicit non-goals for v1.

## Requirements

### Requirement 1: Desktop runtime baseline

**User Story:** As a user, I want alerts, so that I can react quickly

**Clarification Links:** Q1, Q2

#### Acceptance Criteria

1. WHEN an error happens THEN the system SHALL log the event.
2. IF alert retries exceed threshold THEN the system SHALL pause notifications.
3. WHEN persistent failures occur THEN the system SHALL expose operator diagnostics.

### Requirement 2: Task create/update lifecycle

**User Story:** As a user, I want filtering, so that I can narrow results.

**Clarification Links:** Q2, Q4

#### Acceptance Criteria

1. WHEN a status filter is selected THEN the system SHALL only show matching items.
2. IF filter value is invalid THEN the system SHALL reject it with validation feedback.
3. WHEN filter state changes THEN the system SHALL persist the preference locally.

### Requirement 3: Data persistence guarantees

**User Story:** As a user, I want sorting, so that I can prioritize work.

**Clarification Links:** Q3, Q4

#### Acceptance Criteria

1. WHEN sort order is changed THEN the system SHALL persist the selection.
2. IF no sort is selected THEN the system SHALL default to newest-first.
3. WHEN persistence fails THEN the system SHALL preserve in-memory state and report error.

### Requirement 4: Validation and failure UX

**User Story:** As a user, I want persistence, so that data survives restarts.

**Clarification Links:** Q4, Q5

#### Acceptance Criteria

1. WHEN items are updated THEN the system SHALL write changes atomically.
2. IF storage is unavailable THEN the system SHALL surface a recoverable error.
3. WHEN invalid task payload is submitted THEN the system SHALL block commit and show field-level errors.

### Requirement 5: Accessibility and keyboard support

**User Story:** As a user, I want auditability, so that I can trace changes.

**Clarification Links:** Q5

#### Acceptance Criteria

1. WHEN an item changes THEN the system SHALL record timestamp and actor.
2. IF audit write fails THEN the system SHALL preserve primary operation and log failure.
3. WHEN keyboard-only navigation is used THEN the system SHALL support complete task workflows.

### Requirement 6: Observability and diagnostics

**User Story:** As an operator, I want telemetry, so that I can diagnose runtime issues quickly.

**Clarification Links:** Q6

#### Acceptance Criteria

1. WHEN critical failures occur THEN the system SHALL emit structured diagnostic events.
2. IF telemetry sink is unavailable THEN the system SHALL queue diagnostics for retry.
3. WHEN recovery succeeds THEN the system SHALL clear queued telemetry events.

### Requirement 7: Testability and quality gates

**User Story:** As a maintainer, I want reliable tests, so that regressions are detected before release.

**Clarification Links:** Q7

#### Acceptance Criteria

1. WHEN code is changed THEN the system SHALL include deterministic unit tests for affected modules.
2. IF integration boundaries change THEN the system SHALL include updated integration test scenarios.
3. WHEN acceptance flows are finalized THEN the system SHALL provide end-to-end verification coverage.
`
	if err := validateRequirementsDocument(valid); err != nil {
		t.Fatalf("expected valid requirements, got %v", err)
	}
	if err := validateRequirementsDocument("# Requirements Document\n\n## Introduction\n\n## Requirements\n"); err == nil {
		t.Fatalf("expected requirements validation failure for missing content")
	}
}

func TestValidateRequirementsDocument_AllowsRequirementHeaderWithoutSpaceBeforeNumber(t *testing.T) {
	valid := buildValidRequirementsDoc("local storage")
	valid = strings.ReplaceAll(valid, "### Requirement ", "### Requirement")
	if err := validateRequirementsDocument(valid); err != nil {
		t.Fatalf("expected Requirement1-style headers to validate, got %v", err)
	}
}

func TestValidateRequirementsClarificationAlignment(t *testing.T) {
	answers := map[string]string{
		"Storage strategy": "cloud sync",
	}
	if err := validateRequirementsClarificationAlignment("The system stores data in local storage only.", answers); err == nil {
		t.Fatalf("expected clarification alignment validation failure")
	}
	if err := validateRequirementsClarificationAlignment("The system uses cloud sync across devices.", answers); err != nil {
		t.Fatalf("expected clarification alignment pass, got %v", err)
	}
	if err := validateRequirementsClarificationAlignment("Any content", map[string]string{"Needs auth?": "yes"}); err != nil {
		t.Fatalf("expected boolean clarification answer to be ignored, got %v", err)
	}
}

func TestValidateFeedbackIncorporation(t *testing.T) {
	prev := "The app uses local storage only."
	if err := validateFeedbackIncorporation(prev, prev, "switch to cloud sync"); err == nil {
		t.Fatalf("expected unchanged document to fail feedback incorporation")
	}
	next := "The app uses cloud sync for data persistence."
	if err := validateFeedbackIncorporation(next, prev, "switch to cloud sync"); err != nil {
		t.Fatalf("expected feedback incorporation to pass, got %v", err)
	}
}

func TestParseReviewDecision_CaseInsensitiveLabels(t *testing.T) {
	raw := "decision: approve\nsummary: looks good\nfindings:\n- [low] minor note"
	got := parseReviewDecision("reviewer", raw)
	if got.Decision != "approve" {
		t.Fatalf("expected approve decision, got %q", got.Decision)
	}
	if got.Summary != "looks good" {
		t.Fatalf("expected parsed summary, got %q", got.Summary)
	}
	if len(got.Findings) != 1 {
		t.Fatalf("expected one finding, got %d", len(got.Findings))
	}
	if got.Findings[0].Severity != "low" || got.Findings[0].Summary != "minor note" {
		t.Fatalf("unexpected finding: %+v", got.Findings[0])
	}
}

func TestBuildTesterVerificationPrompt_NoStepsDisablesToolUse(t *testing.T) {
	prompt := buildTesterVerificationPrompt("feature", TaskNode{Number: "1"}, "editor summary")
	if !strings.Contains(prompt, "Do not use any tools in this case.") {
		t.Fatalf("expected no-tools guidance in tester prompt, got:\n%s", prompt)
	}
}

func TestVerifyAutonomousTask_RefreshesVerificationStepsFromWorkspace(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	workspaceRoot := filepath.Join(tmp, workspace)
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspaceRoot, "package.json"), []byte(`{"name":"app"}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}

	client := &scriptedSpecClient{responses: []string{
		mustJSON(t, map[string]any{"type": "final", "content": "Decision: pass\nSummary: verification passed\nFindings:\n- none"}),
		mustJSON(t, map[string]any{"type": "final", "content": "Decision: approve\nSummary: review passed\nFindings:\n- none"}),
	}}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentTester: {
			ID:           agents.AgentTester,
			SystemPrompt: "tester",
			AllowedTools: []string{"run_cmd"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentReviewer: {
			ID:           agents.AgentReviewer,
			SystemPrompt: "reviewer",
			AllowedTools: []string{"read_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentTester})

	ctl := NewController(rt, tmp, nil)
	task := TaskNode{
		ID:           "1",
		Number:       "1",
		Title:        "Add workspace manifests and scripts",
		AssignedRole: agents.AgentEditor,
		Status:       TaskNodeDone,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reopenReason, findings, evidence, err := ctl.verifyAutonomousTask(ctx, nil, workspaceRoot, workspace, "feature", task, "editor summary")
	if err != nil {
		t.Fatalf("verifyAutonomousTask: %v", err)
	}
	if reopenReason != "" {
		t.Fatalf("expected verification to pass, got reopen reason %q", reopenReason)
	}
	if len(findings) != 0 {
		t.Fatalf("expected no findings, got %#v", findings)
	}
	if len(evidence) != 2 {
		t.Fatalf("expected tester and reviewer evidence, got %d entries", len(evidence))
	}

	client.mu.Lock()
	reqs := append([]models.Request(nil), client.reqs...)
	client.mu.Unlock()
	if len(reqs) < 1 {
		t.Fatalf("expected at least one review request")
	}
	testerPrompt := joinMessages(reqs[0].Messages)
	if !strings.Contains(testerPrompt, "Required verification steps:") {
		t.Fatalf("expected refreshed verification steps in tester prompt, got:\n%s", testerPrompt)
	}
	if !strings.Contains(testerPrompt, "npm test") {
		t.Fatalf("expected workspace-derived npm verification step, got:\n%s", testerPrompt)
	}
	if strings.Contains(testerPrompt, "No explicit command verification steps were derived") {
		t.Fatalf("expected live workspace verification steps, got:\n%s", testerPrompt)
	}
}

func TestValidateDesignDocument(t *testing.T) {
	overview := strings.Repeat("Goals: fast desktop UX. Non-goals: multi-tenant cloud sync in v1. Assumptions: local storage first. Constraints: secure preload boundary. ", 6)
	architecture := strings.Repeat("Runtime topology defines renderer/main boundaries, IPC channels, and data flow sequence for create/update/delete operations with explicit module boundaries. ", 6)
	components := strings.Join([]string{
		"### AppShell\nResponsibilities, public interface, and lifecycle hooks.",
		"### TaskStore\nInterfaces for add/update/delete/list plus persistence adapter contract.",
		"### SyncService\nInterface boundaries for queue/retry/flush operations and conflict handling.",
		"Each interface documents inputs, outputs, errors, and side effects.",
	}, "\n\n") + "\n\n" + strings.Repeat("Component interaction details and interface constraints for implementation and testing. ", 6)
	dataModels := strings.Repeat("Schema and field definitions include task_id, title, status, priority, due_at, created_at, updated_at with type and constraint mapping for persistence layer. ", 6)
	errorHandling := strings.Repeat("Failure policy includes validation errors, timeout handling, retry with backoff, fallback to local queue, and diagnostic event emission for observability. ", 6)
	testing := strings.Repeat("Testing matrix covers unit tests, integration tests for IPC/store boundaries, and e2e flows with deterministic fixtures plus pass/fail quality gates. ", 6)
	valid := `## Overview
` + overview + `
## Architecture
` + architecture + `
## Components and Interfaces
` + components + `
## Data Models
` + dataModels + `
## Error Handling
` + errorHandling + `
## Testing Strategy
` + testing
	if err := validateDesignDocument(valid); err != nil {
		t.Fatalf("expected valid design, got %v", err)
	}
	if err := validateDesignDocument("## Overview\n## Architecture"); err == nil {
		t.Fatalf("expected design validation failure for missing sections")
	}
}

func TestBuildRequirementsPrompt_DoesNotReferencePromptsFile(t *testing.T) {
	prompt := buildRequirementsPrompt(
		".autopilot/specs/demo/requirements.md",
		"clarified",
		[]string{"What platforms?", "Need offline mode?"},
		map[string]string{"What platforms?": "macOS and Windows", "Need offline mode?": "yes"},
		"",
	)
	if strings.Contains(prompt, "Follow the Requirements phase structure from prompts/autopilot_spec.txt") {
		t.Fatalf("prompt should not ask model to follow prompts/autopilot_spec.txt by path")
	}
	if !strings.Contains(prompt, "must NOT create or modify any file under prompts/") {
		t.Fatalf("expected strict prompts/ write prohibition")
	}
	if strings.Contains(prompt, "Clarification Links") {
		t.Fatalf("did not expect prompt to require Clarification Links, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Enhanced clarification context to incorporate") {
		t.Fatalf("expected prompt to include enhanced clarification context, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "macOS and Windows") || !strings.Contains(prompt, "offline mode") {
		t.Fatalf("expected prompt to include captured clarification answers, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Execution protocol (MANDATORY)") {
		t.Fatalf("expected prompt to include explicit execution protocol, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Never output meta/protocol chatter") {
		t.Fatalf("expected prompt to prohibit protocol chatter, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Target document length: >=2200 characters.") {
		t.Fatalf("expected prompt to include explicit minimum length target, got:\n%s", prompt)
	}
}

func TestBuildDocRepairPrompt_TasksModeEnforcesStructure(t *testing.T) {
	prompt := buildDocRepairPrompt(
		PhaseTasks,
		"base prompt",
		".autopilot/specs/demo/tasks.md",
		".autopilot/specs/demo",
		fmt.Errorf("tasks document must include at least one checkbox task"),
		2,
	)
	if !strings.Contains(prompt, "tasks.md must start with '# Implementation Plan'") {
		t.Fatalf("expected tasks repair guardrail for heading, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "canonical format: '- [ ] 1. ...'") {
		t.Fatalf("expected canonical checkbox format reminder, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "at least 12 coding tasks") {
		t.Fatalf("expected exhaustive task-count reminder, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Return only JSON envelopes") {
		t.Fatalf("expected repair prompt to enforce JSON-only responses, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "first envelope in this retry must be that write_file tool_call") {
		t.Fatalf("expected repair prompt to force immediate write_file call, got:\n%s", prompt)
	}
}

func TestBuildDesignPrompt_IncludesProtocolGuardrails(t *testing.T) {
	prompt := buildDesignPrompt(
		".autopilot/specs/demo/requirements.md",
		".autopilot/specs/demo/design.md",
		"",
	)
	if !strings.Contains(prompt, "Execution protocol (MANDATORY)") {
		t.Fatalf("expected design prompt to include execution protocol, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Never output meta/protocol chatter") {
		t.Fatalf("expected design prompt to prohibit protocol chatter, got:\n%s", prompt)
	}
}

func TestBuildTasksPrompt_IncludesProtocolGuardrails(t *testing.T) {
	prompt := buildTasksPrompt(
		".autopilot/specs/demo/requirements.md",
		".autopilot/specs/demo/design.md",
		".autopilot/specs/demo/tasks.md",
		"",
		false,
		"",
	)
	if !strings.Contains(prompt, "Execution protocol (MANDATORY)") {
		t.Fatalf("expected tasks prompt to include execution protocol, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Never output meta/protocol chatter") {
		t.Fatalf("expected tasks prompt to prohibit protocol chatter, got:\n%s", prompt)
	}
}

func TestBuildTasksPrompt_RequiresBootstrapWhenWorkspaceUninitialized(t *testing.T) {
	prompt := buildTasksPrompt(
		".autopilot/specs/demo/requirements.md",
		".autopilot/specs/demo/design.md",
		".autopilot/specs/demo/tasks.md",
		"",
		true,
		"workspace appears uninitialized (no manifest/source indicators found in top-level scan)",
	)
	if !strings.Contains(prompt, "Workspace appears uninitialized: include explicit setup/scaffolding tasks first.") {
		t.Fatalf("expected bootstrap requirement in tasks prompt, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "The first top-level task MUST initialize/scaffold the project and baseline structure.") {
		t.Fatalf("expected first-task scaffolding rule, got:\n%s", prompt)
	}
}

func TestBuildTaskExecutionPrompt_EmbedsRequirementsAndDesignReferences(t *testing.T) {
	task := taskItem{
		Number:       "2.1",
		Title:        "Implement todo persistence adapter",
		Requirements: "_Requirements: 2.1, 3.2_",
	}
	prompt := buildTaskExecutionPrompt(
		".autopilot/specs/demo/requirements.md",
		"# Requirements Document\n\n## Requirements\n\n### Requirement 2: Persistence\n",
		".autopilot/specs/demo/design.md",
		"## Data Models\nTodo { id, title, completed }\n",
		".autopilot/specs/demo/tasks.md",
		task,
		1,
		nil,
	)
	if !strings.Contains(prompt, "Authoritative requirements reference") || !strings.Contains(prompt, "<<<REQUIREMENTS") {
		t.Fatalf("expected prompt to embed requirements reference, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Authoritative design reference") || !strings.Contains(prompt, "<<<DESIGN") {
		t.Fatalf("expected prompt to embed design reference, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Treat the embedded requirements and design references above as mandatory implementation constraints.") {
		t.Fatalf("expected prompt to require requirements/design-constrained execution, got:\n%s", prompt)
	}
}

func TestValidateTasksAndSetTaskStatus(t *testing.T) {
	var lines []string
	lines = append(lines, "# Implementation Plan", "")
	for i := 1; i <= 4; i++ {
		title := fmt.Sprintf("Task %d platform and module setup", i)
		if i <= 2 {
			title += " [parallel:foundation]"
		}
		lines = append(lines,
			fmt.Sprintf("- [ ] %d. %s", i, title),
			"  - Implement concrete code changes for top-level scope",
			fmt.Sprintf("  - _Requirements: %d.1_", i),
		)
		for j := 1; j <= 2; j++ {
			num := fmt.Sprintf("%d.%d", i, j)
			subtitle := fmt.Sprintf("%s subtask implementation detail", num)
			if i <= 2 {
				subtitle += " [parallel:foundation]"
			}
			lines = append(lines,
				fmt.Sprintf("- [ ] %s %s", num, subtitle),
				"  - Implement concrete code changes",
				fmt.Sprintf("  - _Requirements: %d.%d_", i, j),
			)
		}
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := validateTasksDocument(content); err != nil {
		t.Fatalf("expected valid tasks, got %v", err)
	}

	tmp := t.TempDir()
	tasksPath := filepath.Join(tmp, "tasks.md")
	if err := os.WriteFile(tasksPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write tasks: %v", err)
	}

	if err := setTaskStatus(tasksPath, "1", taskInProgress); err != nil {
		t.Fatalf("set in progress: %v", err)
	}
	if err := setTaskStatus(tasksPath, "1", taskDone); err != nil {
		t.Fatalf("set done: %v", err)
	}
	updated, err := os.ReadFile(tasksPath)
	if err != nil {
		t.Fatalf("read tasks: %v", err)
	}
	if !strings.Contains(string(updated), "- [x] 1. Task 1 platform and module setup [parallel:foundation]") {
		t.Fatalf("expected task marked done, got:\n%s", string(updated))
	}
}

func TestValidateTasksDocument_AllowsTopLevelRequirementRefs(t *testing.T) {
	var lines []string
	lines = append(lines, "# Implementation Plan", "")
	for i := 1; i <= 4; i++ {
		title := fmt.Sprintf("Task %d platform and module setup", i)
		if i <= 2 {
			title += " [parallel:foundation]"
		}
		lines = append(lines,
			fmt.Sprintf("- [ ] %d. %s", i, title),
			"  - Implement concrete code changes for top-level scope",
			fmt.Sprintf("  - _Requirements: %d_", i),
		)
		for j := 1; j <= 2; j++ {
			num := fmt.Sprintf("%d.%d", i, j)
			subtitle := fmt.Sprintf("%s subtask implementation detail", num)
			if i <= 2 {
				subtitle += " [parallel:foundation]"
			}
			lines = append(lines,
				fmt.Sprintf("- [ ] %s %s", num, subtitle),
				"  - Implement concrete code changes",
				fmt.Sprintf("  - _Requirements: %d_", i),
			)
		}
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := validateTasksDocument(content); err != nil {
		t.Fatalf("expected top-level requirement refs to validate, got %v", err)
	}
}

func TestValidateTasksDocument_AllowsSpacedTopLevelRequirementRefs(t *testing.T) {
	content := strings.Join([]string{
		"# Implementation Plan",
		"",
		"- [ ] 1. Initialize project scaffolding [parallel:foundation]",
		"  - Create baseline project structure",
		"  - _Requirements: 10, 8_",
		"- [ ] 1.1 Configure TypeScript and Vite [parallel:foundation]",
		"  - Enable strict mode and path aliases",
		"  - _Requirements: 10, 8_",
		"- [ ] 1.2 Configure styling foundation [parallel:foundation]",
		"  - Wire Tailwind and shared tokens",
		"  - _Requirements: 8, 10_",
		"- [ ] 2. Implement Supabase client setup [parallel:data]",
		"  - Create typed client wrapper",
		"  - _Requirements: 9, 10_",
		"- [ ] 2.1 Validate environment variables [parallel:data]",
		"  - Add startup validation for Supabase credentials",
		"  - _Requirements: 9, 10_",
		"- [ ] 2.2 Add auth-aware helpers [parallel:data]",
		"  - Implement authenticated query helpers",
		"  - _Requirements: 1, 9_",
		"- [ ] 3. Build todo CRUD API layer [parallel:api]",
		"  - Implement create, update, delete, and fetch functions",
		"  - _Requirements: 2, 3, 4_",
		"- [ ] 3.1 Add optimistic mutation helpers [parallel:api]",
		"  - Add rollback handling for failed writes",
		"  - _Requirements: 3, 5_",
		"- [ ] 3.2 Add realtime event integration [parallel:api]",
		"  - Merge Supabase events into the client cache",
		"  - _Requirements: 6, 10_",
		"- [ ] 4. Implement UI components [parallel:ui]",
		"  - Build form, list, item, and filter components",
		"  - _Requirements: 2, 3, 7, 8_",
		"- [ ] 4.1 Add responsive layout [parallel:ui]",
		"  - Support desktop and mobile breakpoints",
		"  - _Requirements: 8_",
		"- [ ] 4.2 Add test coverage [parallel:testing]",
		"  - Cover stores, API, and critical flows",
		"  - _Requirements: 10_",
	}, "\n") + "\n"
	if err := validateTasksDocument(content); err != nil {
		t.Fatalf("expected spaced top-level requirement refs to validate, got %v", err)
	}
}

func TestValidateTasksDocument_AllowsDeploymentConfigurationTasks(t *testing.T) {
	content := strings.Join([]string{
		"# Implementation Plan",
		"",
		"- [ ] 1. Initialize project scaffolding [parallel:foundation]",
		"  - Create baseline project structure",
		"  - _Requirements: 10_",
		"- [ ] 1.1 Configure TypeScript and Vite [parallel:foundation]",
		"  - Enable strict mode and path aliases",
		"  - _Requirements: 10_",
		"- [ ] 1.2 Configure shadcn-svelte and Tailwind [parallel:foundation]",
		"  - Set up shared design tokens and components",
		"  - _Requirements: 8, 10_",
		"- [ ] 2. Implement Supabase integration [parallel:data]",
		"  - Create client, auth helpers, and typed accessors",
		"  - _Requirements: 1, 9_",
		"- [ ] 2.1 Create schema migrations [parallel:data]",
		"  - Add todos table and indexes",
		"  - _Requirements: 2, 9_",
		"- [ ] 2.2 Configure RLS policies [parallel:data]",
		"  - Enforce per-user data isolation",
		"  - _Requirements: 1, 9_",
		"- [ ] 3. Build todo CRUD flows [parallel:app]",
		"  - Implement store, form, and list interactions",
		"  - _Requirements: 2, 3, 4_",
		"- [ ] 3.1 Add realtime sync handling [parallel:app]",
		"  - Merge realtime updates into the todo store",
		"  - _Requirements: 6, 10_",
		"- [ ] 3.2 Add filtering and sorting controls [parallel:app]",
		"  - Support all, active, completed, and sort modes",
		"  - _Requirements: 7, 8_",
		"- [ ] 4. Configure production deployment pipeline [parallel:ops]",
		"  - Add build, preview, and environment configuration scripts",
		"  - _Requirements: 10_",
		"- [ ] 4.1 Add CI build validation [parallel:ops]",
		"  - Run tests and production build on pull requests",
		"  - _Requirements: 10_",
		"- [ ] 4.2 Add deployment environment docs [parallel:ops]",
		"  - Document required variables and rollout steps for engineers",
		"  - _Requirements: 10_",
	}, "\n") + "\n"
	if err := validateTasksDocument(content); err != nil {
		t.Fatalf("expected deployment configuration tasks to validate, got %v", err)
	}
}

func TestParseRequirementRefs_AllowsTopLevelAndDottedRefs(t *testing.T) {
	got := parseRequirementRefs("_Requirements: 1, 2.3, 4_")
	want := []string{"1", "2.3", "4"}
	if len(got) != len(want) {
		t.Fatalf("expected %d requirement refs, got %d (%v)", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("unexpected requirement refs: got=%v want=%v", got, want)
		}
	}
}

func TestValidateTasksIncludeBootstrap(t *testing.T) {
	contentWithoutBootstrap := `# Implementation Plan

- [ ] 1. Implement todo create flow
  - Add create flow logic
  - _Requirements: 1.1_
- [ ] 2. Implement todo update flow
  - Add update flow logic
  - _Requirements: 1.2_
- [ ] 3. Implement todo delete flow
  - Add delete flow logic
  - _Requirements: 1.3_
- [ ] 4. Implement todo filtering
  - Add filtering logic
  - _Requirements: 1.4_
- [ ] 5. Implement todo persistence service
  - Add persistence service
  - _Requirements: 1.5_
- [ ] 6. Implement todo validation
  - Add validation logic
  - _Requirements: 1.6_
- [ ] 7. Implement todo tests
  - Add tests
  - _Requirements: 1.7_
- [ ] 8. Implement todo UI behavior
  - Add UI behavior
  - _Requirements: 1.8_
- [ ] 9. Implement todo keyboard support
  - Add keyboard support
  - _Requirements: 1.9_
- [ ] 10. Implement todo accessibility labels
  - Add accessibility labels
  - _Requirements: 2.1_
- [ ] 11. Implement todo observability
  - Add observability
  - _Requirements: 2.2_
- [ ] 12. Implement todo integration tests
  - Add integration tests
  - _Requirements: 2.3_
`
	if err := validateTasksIncludeBootstrap(contentWithoutBootstrap); err == nil {
		t.Fatalf("expected missing bootstrap validation failure")
	}
	contentWithBootstrap := strings.Replace(contentWithoutBootstrap, "- [ ] 1. Implement todo create flow", "- [ ] 1. Initialize project scaffolding and baseline structure", 1)
	if err := validateTasksIncludeBootstrap(contentWithBootstrap); err != nil {
		t.Fatalf("expected bootstrap validation pass, got %v", err)
	}
}

func TestSelectExecutionBatch_ParallelGroup(t *testing.T) {
	content := `# Implementation Plan

- [ ] 1. Setup base [parallel:base]
  - Do base setup
  - _Requirements: 1.1_
- [ ] 2. Setup tooling [parallel:base]
  - Do tooling setup
  - _Requirements: 1.2_
- [ ] 3. Integrate app
  - Integrate components
  - _Requirements: 1.3_
`
	items, _ := parseTaskItems(content)
	batch := selectExecutionBatch(items)
	if len(batch) != 2 {
		t.Fatalf("expected 2 tasks in parallel batch, got %d", len(batch))
	}
	if batch[0].Number != "1" || batch[1].Number != "2" {
		t.Fatalf("unexpected batch ordering: %+v", batch)
	}
}

func TestAllocateFeatureNameCollision(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(featureDir(tmp, "feature"), 0o755); err != nil {
		t.Fatalf("mkdir feature: %v", err)
	}
	if err := os.MkdirAll(featureDir(tmp, "feature-2"), 0o755); err != nil {
		t.Fatalf("mkdir feature-2: %v", err)
	}
	got, err := allocateFeatureName(tmp, "Feature")
	if err != nil {
		t.Fatalf("allocate feature name: %v", err)
	}
	if got != "feature-3" {
		t.Fatalf("expected feature-3, got %q", got)
	}
}

func TestSlugifyFeatureName_StripsImperativePrefix(t *testing.T) {
	got := slugifyFeatureName("create a todo app using electron")
	if got != "todo-electron" {
		t.Fatalf("unexpected slug: %q", got)
	}
}

func TestSlugifyFeatureName_CompactsLongPrompt(t *testing.T) {
	got := slugifyFeatureName("create a production-ready app using vuejs and vite for a todo list that uses supabase as backend with authentication and offline sync")
	if len(got) > 40 {
		t.Fatalf("expected compact slug <= 40 chars, got %q (%d chars)", got, len(got))
	}
	if strings.Contains(got, "using") || strings.Contains(got, "with") {
		t.Fatalf("expected filler tokens to be removed from slug, got %q", got)
	}
}

func TestFeatureNameCandidateFromModel_StripsLabels(t *testing.T) {
	got := featureNameCandidateFromModel("Feature name: Todo List Svelte Vite")
	if got != "todo-list-svelte-vite" {
		t.Fatalf("unexpected feature candidate: %q", got)
	}
}

func TestBuildFallbackClarificationQuestions_RangeAndContext(t *testing.T) {
	questions := buildFallbackClarificationQuestions("create a todo app using electron and supabase", "")
	if len(questions) < minClarificationQuestions || len(questions) > maxClarificationQuestions {
		t.Fatalf("expected %d-%d questions, got %d: %+v", minClarificationQuestions, maxClarificationQuestions, len(questions), questions)
	}
	joined := strings.ToLower(strings.Join(questions, "\n"))
	if !strings.Contains(joined, "desktop") {
		t.Fatalf("expected desktop-specific clarification question, got: %+v", questions)
	}
	if !strings.Contains(joined, "supabase") {
		t.Fatalf("expected supabase-specific clarification question, got: %+v", questions)
	}
}

func TestExtractClarificationQuestions_PadsAndCapsRange(t *testing.T) {
	clarification := `
Feature summary:
- Build a todo app with Electron.

Clarifying questions:
- Should tasks support due dates?
- Do we need reminders?

Assumptions if unanswered:
- Use local storage.
`
	questions := extractClarificationQuestions(clarification, "create a todo app using electron", "")
	if len(questions) < minClarificationQuestions || len(questions) > maxClarificationQuestions {
		t.Fatalf("expected %d-%d questions, got %d: %+v", minClarificationQuestions, maxClarificationQuestions, len(questions), questions)
	}
	joined := strings.ToLower(strings.Join(questions, "\n"))
	if !strings.Contains(joined, "desktop") {
		t.Fatalf("expected context-aware fallback augmentation, got: %+v", questions)
	}
}

func TestStateAtomicRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "workflow.json")
	in := State{
		Version:      workflowVersion,
		Active:       true,
		Workspace:    ".",
		FeatureName:  "demo",
		Phase:        PhaseRequirements,
		Mode:         RunModeUpdate,
		TaskAttempts: map[string]int{"1.1": 1},
		UpdatedAt:    time.Now().UTC(),
	}
	if err := writeStateAtomic(path, in); err != nil {
		t.Fatalf("write state: %v", err)
	}
	out, err := readState(path)
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if out.FeatureName != in.FeatureName || out.Phase != in.Phase || out.Mode != in.Mode {
		t.Fatalf("state mismatch: in=%+v out=%+v", in, out)
	}
}

func TestUseFeatureCreatesWorkflowState(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	if err := os.MkdirAll(filepath.Join(tmp, workspace), 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	ctl := NewController(&runtime.Runtime{}, tmp, nil)
	if err := ctl.UseFeature(workspace, "My Feature"); err != nil {
		t.Fatalf("use feature: %v", err)
	}
	statePath := workflowPath(filepath.Join(tmp, workspace), "my-feature")
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("expected workflow.json to exist: %v", err)
	}
	st, err := ctl.Status(workspace)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.FeatureName != "my-feature" {
		t.Fatalf("expected feature my-feature, got %q", st.FeatureName)
	}
}

func TestStart_ClarificationNormalFinal_NoWriteIntentFailure(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	if err := os.MkdirAll(filepath.Join(tmp, workspace), 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	featureName := "do-electron"
	client := &scriptedSpecClient{responses: []string{
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": featureName,
		}),
		mustJSON(t, map[string]any{
			"type": "final",
			"content": strings.Join([]string{
				"Enhanced feature brief:",
				"- Build an Electron todo app.",
				"",
				"Scope and boundaries:",
				"- v1 supports creating, toggling, and deleting tasks.",
				"",
				"Technical assumptions and defaults:",
				"- Use workspace-local project conventions.",
				"",
				"Acceptance drivers and quality gates:",
				"- WHEN a todo is added THEN it SHALL appear in the list.",
			}, "\n"),
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", featureName, "requirements.md")),
				"content":     buildValidRequirementsDoc("local storage"),
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "requirements written",
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"read_file", "write_file", "apply_patch", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentOrchestrator})

	ctl := NewController(rt, tmp, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := ctl.Start(ctx, workspace, "do electron")
	if err != nil {
		t.Fatalf("spec start: %v", err)
	}

	var (
		sawError             bool
		sawRequirementsReady bool
	)
	for ev := range events {
		if ev.Type == runtime.EventTypeError {
			sawError = true
		}
		if ev.Type == runtime.EventTypeStatus && strings.Contains(strings.ToLower(ev.Message), "requirements ready") {
			sawRequirementsReady = true
		}
	}
	if sawError {
		t.Fatalf("did not expect runtime error for normal clarification final")
	}
	if !sawRequirementsReady {
		t.Fatalf("expected requirements-ready status to be emitted")
	}

	st, err := ctl.Status(workspace)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.FeatureName != featureName {
		t.Fatalf("unexpected feature name: %q", st.FeatureName)
	}
	if st.Phase != PhaseRequirements {
		t.Fatalf("expected requirements phase, got %s", st.Phase)
	}
	if st.AwaitingClarificationQA || !st.AwaitingApproval || st.AwaitingFeedback {
		t.Fatalf("expected awaiting approval on requirements, got qa=%t approval=%t feedback=%t", st.AwaitingClarificationQA, st.AwaitingApproval, st.AwaitingFeedback)
	}
}

func TestRejectThenSubmitFeedback_RewritesRequirementsDoc(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	workspaceRoot := filepath.Join(tmp, workspace)
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	feature := "demo"
	reqPath := requirementsPath(workspaceRoot, feature)
	if err := os.MkdirAll(filepath.Dir(reqPath), 0o755); err != nil {
		t.Fatalf("mkdir requirements dir: %v", err)
	}
	initialContent := buildValidRequirementsDoc("local storage")
	if err := os.WriteFile(reqPath, []byte(initialContent), 0o644); err != nil {
		t.Fatalf("write initial requirements: %v", err)
	}

	st := State{
		Version:                workflowVersion,
		Active:                 true,
		Workspace:              workspace,
		FeatureName:            feature,
		Phase:                  PhaseRequirements,
		Mode:                   RunModeUpdate,
		AwaitingApproval:       true,
		AwaitingFeedback:       false,
		ClarificationQuestions: []string{"What persistence model is required?"},
		ClarificationAnswers:   map[string]string{"What persistence model is required?": "cloud sync"},
		TaskAttempts:           map[string]int{},
	}
	if err := writeStateAtomic(workflowPath(workspaceRoot, feature), st); err != nil {
		t.Fatalf("write workflow state: %v", err)
	}

	client := &scriptedSpecClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", feature, "requirements.md")),
				"content":     buildValidRequirementsDoc("cloud sync"),
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "requirements revised with cloud sync",
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}
	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"read_file", "write_file", "apply_patch", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentOrchestrator})

	ctl := NewController(rt, tmp, nil)
	if err := ctl.UseFeature(workspace, feature); err != nil {
		t.Fatalf("use feature: %v", err)
	}
	if err := ctl.Reject(workspace); err != nil {
		t.Fatalf("reject review: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, err := ctl.SubmitFeedback(ctx, workspace, "Use cloud sync instead of local storage.")
	if err != nil {
		t.Fatalf("submit feedback: %v", err)
	}

	var sawRuntimeError bool
	var runtimeErr string
	statuses := make([]string, 0, 16)
	for ev := range events {
		if ev.Type == runtime.EventTypeStatus {
			statuses = append(statuses, ev.Message)
		}
		if ev.Type == runtime.EventTypeError {
			sawRuntimeError = true
			if ev.Err != nil {
				runtimeErr = ev.Err.Error()
			}
		}
	}
	if sawRuntimeError {
		t.Fatalf("did not expect runtime error during feedback revision: %s\nstatuses:\n%s", runtimeErr, strings.Join(statuses, "\n"))
	}
	sawFeedbackAppliedStatus := false
	for _, s := range statuses {
		if strings.Contains(strings.ToLower(s), "feedback applied to requirements.md") {
			sawFeedbackAppliedStatus = true
			break
		}
	}
	if !sawFeedbackAppliedStatus {
		t.Fatalf("expected feedback-applied status event, got:\n%s", strings.Join(statuses, "\n"))
	}

	updatedRaw, err := os.ReadFile(reqPath)
	if err != nil {
		t.Fatalf("read revised requirements: %v", err)
	}
	updated := string(updatedRaw)
	if normalizeComparableContent(updated) == normalizeComparableContent(initialContent) {
		t.Fatalf("expected requirements.md to change after feedback")
	}
	if !strings.Contains(strings.ToLower(updated), "cloud sync") {
		t.Fatalf("expected revised requirements to include feedback intent, got:\n%s", updated)
	}

	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.reqs) == 0 {
		t.Fatalf("expected orchestrator request to be captured")
	}
	joined := strings.ToLower(client.reqs[0].Messages[0].Content + "\n" + client.reqs[0].Messages[len(client.reqs[0].Messages)-1].Content)
	if !strings.Contains(joined, "cloud sync") || !strings.Contains(joined, "user feedback") {
		t.Fatalf("expected orchestrator prompt to include user feedback, got:\n%s", joined)
	}
}

func TestStart_AutonomousMode_CompletesAndWritesTaskGraph(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	workspaceRoot := filepath.Join(tmp, workspace)
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	featureName := "autonomous-coding-workflow"
	client := &autonomousSpecClient{featureName: featureName}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}
	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"read_file", "project_tree", "rg_search", "write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentArchitect: {
			ID:           agents.AgentArchitect,
			SystemPrompt: "architect",
			AllowedTools: []string{"read_file", "project_tree", "rg_search", "write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "editor",
			AllowedTools: []string{"read_file", "project_tree", "rg_search", "write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentTester: {
			ID:           agents.AgentTester,
			SystemPrompt: "tester",
			AllowedTools: []string{"read_file", "project_tree", "run_cmd"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentReviewer: {
			ID:           agents.AgentReviewer,
			SystemPrompt: "reviewer",
			AllowedTools: []string{"read_file", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentSecurityAnalyst: {
			ID:           agents.AgentSecurityAnalyst,
			SystemPrompt: "security",
			AllowedTools: []string{"read_file", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentOrchestrator})

	ctl := NewControllerWithOptions(rt, tmp, nil, Options{
		DefaultExecutionMode: ExecutionModeAutonomous,
		ApprovalPolicy:       "escalation_only",
		AssumptionPolicy:     "bounded_assumptions",
		VerificationPolicy:   "both",
		EscalationPolicy:     "stop_on_blocked",
		MaxTaskRetries:       2,
		SwarmWidth:           1,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	events, err := ctl.Start(ctx, workspace, "Build an autonomous coding workflow")
	if err != nil {
		t.Fatalf("spec start: %v", err)
	}

	statuses := make([]string, 0, 64)
	for ev := range events {
		if ev.Type == runtime.EventTypeStatus {
			statuses = append(statuses, ev.Message)
		}
		if ev.Type == runtime.EventTypeError {
			client.mu.Lock()
			reqCount := len(client.reqs)
			lastReq := ""
			if reqCount > 0 {
				lastReq = joinMessages(client.reqs[reqCount-1].Messages)
			}
			client.mu.Unlock()
			t.Fatalf("unexpected autonomous runtime error: %v\nrequests=%d\nlast_request:\n%s\nstatuses:\n%s", ev.Err, reqCount, lastReq, strings.Join(statuses, "\n"))
		}
	}

	st, err := ctl.Status(workspace)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.ExecutionMode != ExecutionModeAutonomous {
		t.Fatalf("expected autonomous mode, got %s", st.ExecutionMode)
	}
	if st.Phase != PhaseCompleted || st.AutonomyState != AutonomyStateCompleted {
		t.Fatalf("expected completed autonomous state, got phase=%s autonomy=%s", st.Phase, st.AutonomyState)
	}
	if st.AwaitingApproval || st.AwaitingFeedback || st.AwaitingStartConfirmation || st.AwaitingClarificationQA {
		t.Fatalf(
			"expected autonomous workflow to clear interactive gates, got approval=%t feedback=%t start=%t clarification=%t",
			st.AwaitingApproval,
			st.AwaitingFeedback,
			st.AwaitingStartConfirmation,
			st.AwaitingClarificationQA,
		)
	}

	graph, err := readTaskGraph(taskGraphPath(workspaceRoot, featureName))
	if err != nil {
		t.Fatalf("read task graph: %v", err)
	}
	if len(graph.Tasks) != 12 {
		t.Fatalf("expected 12 task graph entries, got %d", len(graph.Tasks))
	}
	for _, task := range graph.Tasks {
		if task.Status != TaskNodeDone {
			t.Fatalf("expected task %s done, got %s", task.Number, task.Status)
		}
		if len(task.Evidence) == 0 {
			t.Fatalf("expected evidence for task %s", task.Number)
		}
	}

	client.mu.Lock()
	reqs := append([]models.Request(nil), client.reqs...)
	client.mu.Unlock()
	lastImplement := -1
	firstTester := -1
	firstReviewer := -1
	for idx, req := range reqs {
		content := strings.ToLower(joinMessages(req.Messages))
		switch {
		case strings.Contains(content, "implement exactly one task from the approved implementation plan"):
			lastImplement = idx
		case firstTester < 0 && strings.Contains(content, "verify the implementation for one task"):
			firstTester = idx
		case firstReviewer < 0 && strings.Contains(content, "review the implementation for one task"):
			firstReviewer = idx
		}
	}
	if lastImplement < 0 || firstTester < 0 || firstReviewer < 0 {
		t.Fatalf("expected implementation and final review prompts, got lastImplement=%d firstTester=%d firstReviewer=%d", lastImplement, firstTester, firstReviewer)
	}
	if firstTester <= lastImplement {
		t.Fatalf("expected tester to run after all implementation prompts, got lastImplement=%d firstTester=%d", lastImplement, firstTester)
	}
	if firstReviewer <= lastImplement {
		t.Fatalf("expected reviewer to run after all implementation prompts, got lastImplement=%d firstReviewer=%d", lastImplement, firstReviewer)
	}
}

func TestResume_StoppedWorkflowRegeneratesMissingDesignBeforeExecution(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	workspaceRoot := filepath.Join(tmp, workspace)
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	featureName := "resume-design"
	if err := os.MkdirAll(featureDir(workspaceRoot, featureName), 0o755); err != nil {
		t.Fatalf("mkdir feature dir: %v", err)
	}
	if err := os.WriteFile(requirementsPath(workspaceRoot, featureName), []byte(buildValidRequirementsDoc("sqlite")), 0o644); err != nil {
		t.Fatalf("write requirements: %v", err)
	}
	st := State{
		Version:          workflowVersion,
		Active:           true,
		Workspace:        workspace,
		FeatureName:      featureName,
		Phase:            PhaseStopped,
		Mode:             RunModeUpdate,
		ExecutionMode:    ExecutionModeInteractive,
		InitialPrompt:    "build a desktop todo app",
		ClarifiedSummary: "Enhanced feature brief:\n- Build a desktop todo app.",
		TaskAttempts:     map[string]int{},
	}
	if err := writeStateAtomic(workflowPath(workspaceRoot, featureName), st); err != nil {
		t.Fatalf("write workflow state: %v", err)
	}

	client := &scriptedSpecClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "design_write",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", featureName, "design.md")),
				"content":     buildValidDesignDoc(),
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "design ready",
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}
	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentArchitect: {
			ID:           agents.AgentArchitect,
			SystemPrompt: "architect",
			AllowedTools: []string{"read_file", "write_file", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrator",
			AllowedTools: []string{"read_file", "write_file", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentOrchestrator})

	ctl := NewController(rt, tmp, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := ctl.Resume(ctx, workspace)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	for ev := range events {
		if ev.Type == runtime.EventTypeError {
			t.Fatalf("unexpected runtime error on resume: %v", ev.Err)
		}
	}

	if _, err := os.Stat(designPath(workspaceRoot, featureName)); err != nil {
		t.Fatalf("expected design.md to be regenerated: %v", err)
	}
	if _, err := os.Stat(tasksPath(workspaceRoot, featureName)); !os.IsNotExist(err) {
		t.Fatalf("did not expect tasks.md to be created during design resume, err=%v", err)
	}

	status, err := ctl.Status(workspace)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Phase != PhaseDesign || !status.AwaitingApproval {
		t.Fatalf("expected resume to stop at design review, got phase=%s approval=%t", status.Phase, status.AwaitingApproval)
	}
}

func TestRecoverInterruptedAutonomousTasks_ResetsInProgressAndVerifying(t *testing.T) {
	tmp := t.TempDir()
	workspaceRoot := filepath.Join(tmp, "sandbox")
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	featureName := "recover-interrupted"
	if err := os.MkdirAll(featureDir(workspaceRoot, featureName), 0o755); err != nil {
		t.Fatalf("mkdir feature dir: %v", err)
	}
	tasksContent := buildAutonomousTasksDoc()
	if err := os.WriteFile(tasksPath(workspaceRoot, featureName), []byte(tasksContent), 0o644); err != nil {
		t.Fatalf("write tasks.md: %v", err)
	}
	graph, err := deriveTaskGraph(workspaceRoot, featureName, tasksContent)
	if err != nil {
		t.Fatalf("derive task graph: %v", err)
	}
	graph.Tasks[0].Status = TaskNodeInProgress
	graph.Tasks[1].Status = TaskNodeVerifying
	if err := writeTaskGraphAtomic(taskGraphPath(workspaceRoot, featureName), graph); err != nil {
		t.Fatalf("write task graph: %v", err)
	}
	if err := setTaskStatus(tasksPath(workspaceRoot, featureName), graph.Tasks[0].Number, taskInProgress); err != nil {
		t.Fatalf("set task 1 in progress: %v", err)
	}
	if err := setTaskStatus(tasksPath(workspaceRoot, featureName), graph.Tasks[1].Number, taskInProgress); err != nil {
		t.Fatalf("set task 2 in progress: %v", err)
	}

	ctl := NewController(nil, tmp, nil)
	recovered, err := ctl.recoverInterruptedAutonomousTasks(workspaceRoot, featureName)
	if err != nil {
		t.Fatalf("recover interrupted tasks: %v", err)
	}
	if recovered != 2 {
		t.Fatalf("expected 2 interrupted tasks recovered, got %d", recovered)
	}

	graph, err = readTaskGraph(taskGraphPath(workspaceRoot, featureName))
	if err != nil {
		t.Fatalf("read recovered task graph: %v", err)
	}
	if graph.Tasks[0].Status != TaskNodeRepairing || graph.Tasks[1].Status != TaskNodeRepairing {
		t.Fatalf("expected interrupted tasks to move to repairing, got %s and %s", graph.Tasks[0].Status, graph.Tasks[1].Status)
	}
	items, _ := parseTaskItems(string(mustReadFile(t, tasksPath(workspaceRoot, featureName))))
	if len(inProgressTasks(items)) != 0 {
		t.Fatalf("expected tasks.md in-progress markers to be cleared on recovery")
	}
}

func TestResume_AutonomousTransientEscalationClearsAndContinues(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	workspaceRoot := filepath.Join(tmp, workspace)
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	featureName := "resume-autonomous"
	if err := os.MkdirAll(featureDir(workspaceRoot, featureName), 0o755); err != nil {
		t.Fatalf("mkdir feature dir: %v", err)
	}
	if err := os.WriteFile(requirementsPath(workspaceRoot, featureName), []byte(buildValidRequirementsDoc("sqlite")), 0o644); err != nil {
		t.Fatalf("write requirements: %v", err)
	}
	if err := os.WriteFile(designPath(workspaceRoot, featureName), []byte(buildValidDesignDoc()), 0o644); err != nil {
		t.Fatalf("write design: %v", err)
	}
	tasksContent := buildAutonomousTasksDoc()
	if err := os.WriteFile(tasksPath(workspaceRoot, featureName), []byte(tasksContent), 0o644); err != nil {
		t.Fatalf("write tasks: %v", err)
	}
	graph, err := deriveTaskGraph(workspaceRoot, featureName, tasksContent)
	if err != nil {
		t.Fatalf("derive task graph: %v", err)
	}
	graph.Tasks[0].Status = TaskNodeBlocked
	graph.Tasks[0].Retries = 2
	graph.Tasks[0].LastError = "all model targets failed: fake/m1: context deadline exceeded"
	graph.Tasks[0].ReopenReason = graph.Tasks[0].LastError
	if err := writeTaskGraphAtomic(taskGraphPath(workspaceRoot, featureName), graph); err != nil {
		t.Fatalf("write task graph: %v", err)
	}

	escalation := &Escalation{
		Kind:      "blocked",
		Message:   "task 1 exhausted retry budget: all model targets failed: fake/m1: context deadline exceeded",
		TaskID:    graph.Tasks[0].ID,
		CreatedAt: time.Now().UTC(),
	}
	st := State{
		Version:            workflowVersion,
		Active:             true,
		Workspace:          workspace,
		FeatureName:        featureName,
		Phase:              PhaseStopped,
		Mode:               RunModeNew,
		ExecutionMode:      ExecutionModeAutonomous,
		ApprovalPolicy:     "escalation_only",
		AssumptionPolicy:   "bounded_assumptions",
		VerificationPolicy: "both",
		EscalationPolicy:   "stop_on_blocked",
		AutonomyState:      AutonomyStateEscalationPending,
		PendingEscalation:  escalation,
		LastError:          escalation.Message,
		TaskAttempts:       map[string]int{},
	}
	if err := writeStateAtomic(workflowPath(workspaceRoot, featureName), st); err != nil {
		t.Fatalf("write workflow state: %v", err)
	}

	client := &autonomousSpecClient{featureName: featureName}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}
	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"read_file", "project_tree", "rg_search", "write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentArchitect: {
			ID:           agents.AgentArchitect,
			SystemPrompt: "architect",
			AllowedTools: []string{"read_file", "project_tree", "rg_search", "write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "editor",
			AllowedTools: []string{"read_file", "project_tree", "rg_search", "write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentTester: {
			ID:           agents.AgentTester,
			SystemPrompt: "tester",
			AllowedTools: []string{"read_file", "project_tree", "run_cmd"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentReviewer: {
			ID:           agents.AgentReviewer,
			SystemPrompt: "reviewer",
			AllowedTools: []string{"read_file", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentSecurityAnalyst: {
			ID:           agents.AgentSecurityAnalyst,
			SystemPrompt: "security",
			AllowedTools: []string{"read_file", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentOrchestrator})

	ctl := NewControllerWithOptions(rt, tmp, nil, Options{
		DefaultExecutionMode: ExecutionModeAutonomous,
		ApprovalPolicy:       "escalation_only",
		AssumptionPolicy:     "bounded_assumptions",
		VerificationPolicy:   "both",
		EscalationPolicy:     "stop_on_blocked",
		MaxTaskRetries:       2,
		SwarmWidth:           1,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	events, err := ctl.Resume(ctx, workspace)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	for ev := range events {
		if ev.Type == runtime.EventTypeError {
			t.Fatalf("unexpected autonomous resume error: %v", ev.Err)
		}
	}

	status, err := ctl.Status(workspace)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Phase != PhaseCompleted || status.AutonomyState != AutonomyStateCompleted {
		t.Fatalf("expected completed autonomous resume, got phase=%s autonomy=%s", status.Phase, status.AutonomyState)
	}
	if status.PendingEscalation != nil {
		t.Fatalf("expected transient escalation to be cleared on resume")
	}
	graph, err = readTaskGraph(taskGraphPath(workspaceRoot, featureName))
	if err != nil {
		t.Fatalf("read task graph: %v", err)
	}
	for _, task := range graph.Tasks {
		if task.Status != TaskNodeDone {
			t.Fatalf("expected task %s done after resume, got %s", task.Number, task.Status)
		}
	}
}

func TestDeriveTaskWriteScope_FallsBackToRootForAmbiguousProse(t *testing.T) {
	tmp := t.TempDir()
	item := taskItem{Title: "Install and configure UI stack (shadcn-svelte + Tailwind)"}
	details := []string{
		"Install tailwindcss/postcss/autoprefixer and configure tailwind content paths",
		"Add npm scripts: dev/build/preview/test/lint/format",
		"Generate/implement Button, Input, Checkbox, Dialog/Sheet, Toast components",
		"Add server/client helpers for session retrieval and auth state",
		"Add .env.example and runtime env loading for Supabase URL/Anon key",
	}

	got := deriveTaskWriteScope(tmp, item, details)
	if len(got) != 1 || got[0] != "." {
		t.Fatalf("expected ambiguous prose to fall back to root scope, got %v", got)
	}
}

func TestDeriveTaskWriteScope_UsesExplicitFilePaths(t *testing.T) {
	tmp := t.TempDir()
	item := taskItem{Title: "Implement typed data access layer"}
	details := []string{
		"Create apps/api/src/repository/todoRepository.js with list/create/toggle helpers",
		"Add .github/workflows/ci.yml to run lint/test/build",
	}

	got := deriveTaskWriteScope(tmp, item, details)
	if len(got) != 2 {
		t.Fatalf("expected two explicit scopes, got %v", got)
	}
	if got[0] != ".github/workflows" || got[1] != "apps/api/src" {
		t.Fatalf("unexpected explicit scopes: %v", got)
	}
}

func TestDeriveTaskWriteScope_UsesExistingDirectoryHintsOnlyWhenConcrete(t *testing.T) {
	tmp := t.TempDir()
	existing := filepath.Join(tmp, "src", "lib", "components", "ui", "button")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatalf("mkdir existing scope: %v", err)
	}
	item := taskItem{Title: "Refine button component exports"}
	details := []string{
		"Update src/lib/components/ui/button to align variants and styles",
		"Do not treat read/user or client/server prose as filesystem scope",
	}

	got := deriveTaskWriteScope(tmp, item, details)
	if len(got) != 1 || got[0] != "src" {
		t.Fatalf("expected existing concrete directory scope, got %v", got)
	}
}

func TestDeriveTaskWriteScope_CollapsesSiblingCodePathsToSourceRoot(t *testing.T) {
	tmp := t.TempDir()
	item := taskItem{Title: "Define database schema types and domain models"}
	details := []string{
		"Implementation detail: Create src/types/db.ts (or generated types) for tables: goals, goal_items, etc. per design",
		"Implementation detail: Create src/lib/supabaseClient.ts exporting singleton createClient with typed Database if in design",
	}

	got := deriveTaskWriteScope(tmp, item, details)
	if len(got) != 1 || got[0] != "src" {
		t.Fatalf("expected sibling code paths to collapse to src root, got %v", got)
	}
}

func TestReadTaskGraph_SanitizesLegacyBogusWriteScopes(t *testing.T) {
	tmp := t.TempDir()
	workspaceRoot := filepath.Join(tmp, "sandbox")
	featureName := "sanitize-legacy-scope"
	if err := os.MkdirAll(featureDir(workspaceRoot, featureName), 0o755); err != nil {
		t.Fatalf("mkdir feature dir: %v", err)
	}

	graph := TaskGraph{
		Version:     taskGraphVersion,
		FeatureName: featureName,
		Tasks: []TaskNode{
			{
				ID:         "1",
				Number:     "1",
				Title:      "Add environment configuration + validation",
				Details:    []string{"Add .env.example and runtime env loading for Supabase URL/Anon key"},
				WriteScope: []string{"URL"},
				Status:     TaskNodePending,
			},
		},
	}
	graphPath := taskGraphPath(workspaceRoot, featureName)
	if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
		t.Fatalf("write task graph: %v", err)
	}

	loaded, err := readTaskGraph(graphPath)
	if err != nil {
		t.Fatalf("read task graph: %v", err)
	}
	if len(loaded.Tasks) != 1 {
		t.Fatalf("expected one task, got %d", len(loaded.Tasks))
	}
	if len(loaded.Tasks[0].WriteScope) != 1 || loaded.Tasks[0].WriteScope[0] != "." {
		t.Fatalf("expected legacy bogus scope to be repaired to root, got %v", loaded.Tasks[0].WriteScope)
	}
}

func TestGenerateTasks_PrefersWriteCapableAgentOverReadOnlyOrchestrator(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	workspaceRoot := filepath.Join(tmp, workspace)
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	feature := "writer-agent-selection"
	client := &scriptedSpecClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", feature, "tasks.md")),
				"content":     buildAutonomousTasksDoc(),
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "tasks written",
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent", "read_file", "project_tree"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentArchitect: {
			ID:           agents.AgentArchitect,
			SystemPrompt: "architect",
			AllowedTools: []string{"read_file", "write_file", "apply_patch", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentOrchestrator})

	ctl := NewController(rt, tmp, nil)
	if err := ctl.UseFeature(workspace, feature); err != nil {
		t.Fatalf("use feature: %v", err)
	}

	reqPath := requirementsPath(workspaceRoot, feature)
	if err := os.MkdirAll(filepath.Dir(reqPath), 0o755); err != nil {
		t.Fatalf("mkdir requirements dir: %v", err)
	}
	if err := os.WriteFile(reqPath, []byte(buildValidRequirementsDoc("sqlite")), 0o644); err != nil {
		t.Fatalf("write requirements: %v", err)
	}
	designDocPath := designPath(workspaceRoot, feature)
	if err := os.WriteFile(designDocPath, []byte(buildValidDesignDoc()), 0o644); err != nil {
		t.Fatalf("write design: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := make(chan runtime.Event, 64)
	err := ctl.generateTasks(ctx, out, workspaceRoot, workspace, feature, "")
	close(out)
	if err != nil {
		t.Fatalf("generateTasks: %v", err)
	}

	raw, err := os.ReadFile(tasksPath(workspaceRoot, feature))
	if err != nil {
		t.Fatalf("read tasks: %v", err)
	}
	if !strings.Contains(string(raw), "# Implementation Plan") {
		t.Fatalf("expected tasks.md to be written, got:\n%s", string(raw))
	}
}

func TestGenerateDesign_UpdatesWorkflowPhaseBeforeAgentRun(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	workspaceRoot := filepath.Join(tmp, workspace)
	if err := os.MkdirAll(workspaceRoot, 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	feature := "phase-sync"
	statePath := workflowPath(workspaceRoot, feature)
	initial := State{
		Version:       workflowVersion,
		Active:        true,
		Workspace:     workspace,
		FeatureName:   feature,
		Phase:         PhaseRequirements,
		ExecutionMode: ExecutionModeInteractive,
		AutonomyState: AutonomyStateIdle,
		TaskAttempts:  map[string]int{},
	}
	if err := writeStateAtomic(statePath, initial); err != nil {
		t.Fatalf("write workflow state: %v", err)
	}

	var seenPhase Phase
	client := &scriptedSpecClient{
		responses: []string{
			mustJSON(t, map[string]any{
				"type": "tool_call",
				"id":   "call_1",
				"name": "write_file",
				"args": map[string]any{
					"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", feature, "design.md")),
					"content":     buildValidDesignDoc(),
					"create_dirs": true,
					"overwrite":   true,
				},
			}),
			mustJSON(t, map[string]any{
				"type":    "final",
				"content": "design written",
			}),
		},
		onStream: func(models.Request) {
			if seenPhase != "" {
				return
			}
			st, err := readState(statePath)
			if err != nil {
				t.Fatalf("read workflow state during stream: %v", err)
			}
			seenPhase = st.Phase
		},
	}

	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentArchitect: {
			ID:           agents.AgentArchitect,
			SystemPrompt: "architect",
			AllowedTools: []string{"read_file", "write_file", "apply_patch", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentArchitect})

	ctl := NewController(rt, tmp, nil)
	if err := ctl.UseFeature(workspace, feature); err != nil {
		t.Fatalf("use feature: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := make(chan runtime.Event, 32)
	err := ctl.generateDesign(ctx, out, workspaceRoot, workspace, feature, "")
	close(out)
	if err != nil {
		t.Fatalf("generateDesign: %v", err)
	}
	if seenPhase != PhaseDesign {
		t.Fatalf("expected workflow phase to be %q during agent run, got %q", PhaseDesign, seenPhase)
	}
}

func TestBuildDocRepairPrompt_TaskSubtaskGuidance(t *testing.T) {
	prompt := buildDocRepairPrompt(
		PhaseTasks,
		"base prompt",
		".autopilot/specs/feature/tasks.md",
		".autopilot/specs",
		fmt.Errorf("tasks document must include at least 6 subtasks for granular breakdown"),
		2,
	)
	if !strings.Contains(prompt, "Include at least 6 real subtask checkbox lines") {
		t.Fatalf("expected subtask repair guidance, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "must literally contain numbered checkbox lines like '- [ ] 1.1 ...'") {
		t.Fatalf("expected literal subtask checkbox guidance, got:\n%s", prompt)
	}
}

func TestTaskGraphNextReadyBatch_SerializesOverlappingScopes(t *testing.T) {
	graph := TaskGraph{
		Tasks: []TaskNode{
			{ID: "1", Number: "1", Title: "one", ParallelGroup: "foundation", WriteScope: []string{"src/ui"}, Status: TaskNodePending},
			{ID: "2", Number: "2", Title: "two", ParallelGroup: "foundation", WriteScope: []string{"src/ui/components"}, Status: TaskNodePending},
			{ID: "3", Number: "3", Title: "three", ParallelGroup: "foundation", WriteScope: []string{"src/api"}, Status: TaskNodePending},
		},
	}
	batch := taskGraphNextReadyBatch(graph)
	if len(batch) != 2 {
		t.Fatalf("expected overlapping scope to be excluded from batch, got %d", len(batch))
	}
	if batch[0].ID != "1" || batch[1].ID != "3" {
		t.Fatalf("unexpected ready batch: %+v", batch)
	}
}

func TestStart_ClarificationFallbackWhenDelegationBlocked(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	if err := os.MkdirAll(filepath.Join(tmp, workspace), 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	client := &scriptedSpecClient{responses: []string{
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "todo-electron",
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "clarify",
			},
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", "todo-electron", "requirements.md")),
				"content":     buildValidRequirementsDoc("local storage"),
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "requirements written",
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"read_file", "write_file", "apply_patch", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentOrchestrator})

	ctl := NewController(rt, tmp, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := ctl.Start(ctx, workspace, "create a todo app using electron")
	if err != nil {
		t.Fatalf("spec start: %v", err)
	}

	var sawError bool
	for ev := range events {
		if ev.Type == runtime.EventTypeError {
			sawError = true
		}
	}
	if sawError {
		t.Fatalf("expected fallback clarification to avoid surfacing runtime error")
	}

	st, err := ctl.Status(workspace)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.FeatureName != "todo-electron" {
		t.Fatalf("unexpected feature name: %q", st.FeatureName)
	}
	if st.Phase != PhaseRequirements || st.AwaitingClarificationQA || !st.AwaitingApproval {
		t.Fatalf(
			"unexpected phase state: phase=%s awaiting_qa=%t awaiting_approval=%t",
			st.Phase,
			st.AwaitingClarificationQA,
			st.AwaitingApproval,
		)
	}
	if !strings.Contains(st.ClarifiedSummary, "Enhanced feature brief:") {
		t.Fatalf("expected fallback clarification summary, got: %q", st.ClarifiedSummary)
	}
}

func TestStart_ClarificationFallbackWhenModelMisclassifiesFinalAsTool(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	if err := os.MkdirAll(filepath.Join(tmp, workspace), 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	client := &scriptedSpecClient{responses: []string{
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "todo-electron",
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "final",
			"args": map[string]any{},
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", "todo-electron", "requirements.md")),
				"content":     buildValidRequirementsDoc("local storage"),
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "requirements written",
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"read_file", "write_file", "apply_patch", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentOrchestrator})

	ctl := NewController(rt, tmp, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := ctl.Start(ctx, workspace, "create a todo app using electron")
	if err != nil {
		t.Fatalf("spec start: %v", err)
	}

	var sawError bool
	for ev := range events {
		if ev.Type == runtime.EventTypeError {
			sawError = true
		}
	}
	if sawError {
		t.Fatalf("expected fallback clarification to avoid surfacing runtime error")
	}

	st, err := ctl.Status(workspace)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.FeatureName != "todo-electron" {
		t.Fatalf("unexpected feature name: %q", st.FeatureName)
	}
	if st.Phase != PhaseRequirements || st.AwaitingClarificationQA || !st.AwaitingApproval {
		t.Fatalf(
			"unexpected phase state: phase=%s awaiting_qa=%t awaiting_approval=%t",
			st.Phase,
			st.AwaitingClarificationQA,
			st.AwaitingApproval,
		)
	}
	if !strings.Contains(st.ClarifiedSummary, "Enhanced feature brief:") {
		t.Fatalf("expected fallback clarification summary, got: %q", st.ClarifiedSummary)
	}
}

func TestStart_ClarificationFallbackWhenModelEmitsClarifyToolCall(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	if err := os.MkdirAll(filepath.Join(tmp, workspace), 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	client := &scriptedSpecClient{responses: []string{
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "todo-electron",
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "clarify_1",
			"name": "clarify",
			"args": map[string]any{
				"summary": "draft",
			},
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "write_file",
			"args": map[string]any{
				"path":        filepath.ToSlash(filepath.Join(".autopilot", "specs", "todo-electron", "requirements.md")),
				"content":     buildValidRequirementsDoc("local storage"),
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "requirements written",
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := runtime.New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"read_file", "write_file", "apply_patch", "project_tree", "rg_search"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
	}, tmp, runtime.Options{DefaultAgentID: agents.AgentOrchestrator})

	ctl := NewController(rt, tmp, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := ctl.Start(ctx, workspace, "create a todo app using electron")
	if err != nil {
		t.Fatalf("spec start: %v", err)
	}

	var sawError bool
	for ev := range events {
		if ev.Type == runtime.EventTypeError {
			sawError = true
		}
	}
	if sawError {
		t.Fatalf("expected clarification fallback to avoid surfacing runtime error")
	}

	st, err := ctl.Status(workspace)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.FeatureName != "todo-electron" {
		t.Fatalf("unexpected feature name: %q", st.FeatureName)
	}
	if st.Phase != PhaseRequirements || st.AwaitingClarificationQA || !st.AwaitingApproval {
		t.Fatalf(
			"unexpected phase state: phase=%s awaiting_qa=%t awaiting_approval=%t",
			st.Phase,
			st.AwaitingClarificationQA,
			st.AwaitingApproval,
		)
	}
	if !strings.Contains(st.ClarifiedSummary, "Enhanced feature brief:") {
		t.Fatalf("expected fallback clarification summary, got: %q", st.ClarifiedSummary)
	}
}

func TestStateEnsureDefaults_ClearsLegacyClarificationApprovalFlags(t *testing.T) {
	st := &State{
		Version:                   1,
		Phase:                     PhaseClarification,
		AwaitingClarificationQA:   true,
		AwaitingApproval:          true,
		AwaitingStartConfirmation: true,
		AwaitingFeedback:          false,
	}
	st.ensureDefaults()

	if st.AwaitingClarificationQA {
		t.Fatalf("expected AwaitingClarificationQA to be false")
	}
	if st.AwaitingApproval {
		t.Fatalf("expected AwaitingApproval to be false for clarification phase")
	}
	if st.AwaitingStartConfirmation {
		t.Fatalf("expected AwaitingStartConfirmation to be false for clarification phase")
	}
}

func TestStateEnsureDefaults_ClearsLegacyInteractiveGatesForAutonomousMode(t *testing.T) {
	st := &State{
		Version:                   1,
		Phase:                     PhaseRequirements,
		ExecutionMode:             ExecutionModeAutonomous,
		AwaitingClarificationQA:   true,
		AwaitingApproval:          true,
		AwaitingStartConfirmation: true,
		AwaitingFeedback:          true,
	}
	st.ensureDefaults()

	if st.AwaitingClarificationQA || st.AwaitingApproval || st.AwaitingStartConfirmation || st.AwaitingFeedback {
		t.Fatalf(
			"expected autonomous mode to clear interactive gates, got qa=%t approval=%t start=%t feedback=%t",
			st.AwaitingClarificationQA,
			st.AwaitingApproval,
			st.AwaitingStartConfirmation,
			st.AwaitingFeedback,
		)
	}
}

func TestEmitStatusAlsoEmitsMissionUpdate(t *testing.T) {
	tmp := t.TempDir()
	workspace := "sandbox"
	if err := os.MkdirAll(filepath.Join(tmp, workspace), 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	ctl := NewController(&runtime.Runtime{}, tmp, nil)
	out := make(chan runtime.Event, 4)

	ctl.emitStatus(out, workspace, PhaseExecuting, "todo-app", "Running batch: 2.1, 2.2")
	close(out)

	var statusSeen bool
	var missionSeen *runtime.MissionUpdate
	for ev := range out {
		switch ev.Type {
		case runtime.EventTypeStatus:
			statusSeen = true
		case runtime.EventTypeMission:
			missionSeen = ev.Mission
		}
	}

	if !statusSeen {
		t.Fatalf("expected status event to be emitted")
	}
	if missionSeen == nil {
		t.Fatalf("expected mission update to be emitted")
	}
	if missionSeen.FeatureName != "todo-app" {
		t.Fatalf("unexpected mission feature: %q", missionSeen.FeatureName)
	}
	if missionSeen.Phase != string(PhaseExecuting) {
		t.Fatalf("unexpected mission phase: %q", missionSeen.Phase)
	}
	if missionSeen.Summary != "Running batch: 2.1, 2.2" {
		t.Fatalf("unexpected mission summary: %q", missionSeen.Summary)
	}
}

func TestBuildMissionUpdateFromSnapshotIncludesProgressAndEscalation(t *testing.T) {
	now := time.Now().UTC()
	snapshot := DashboardSnapshot{
		State: State{
			Workspace:      "sandbox",
			FeatureName:    "todo-app",
			Phase:          PhaseExecuting,
			ExecutionMode:  ExecutionModeAutonomous,
			AutonomyState:  AutonomyStateVerifying,
			LatestFindings: []ReviewFinding{{Role: "reviewer", Severity: "medium", Summary: "Add coverage for retry path"}},
			PendingEscalation: &Escalation{
				Kind:      "connectivity",
				Message:   "provider timeout",
				TaskID:    "2.1",
				CreatedAt: now,
			},
			UpdatedAt: now,
		},
		CurrentTaskIDs:    []string{"2.1"},
		CurrentTaskTitles: []string{"Implement sqlite persistence"},
		Progress: DashboardProgress{
			Total:      5,
			Done:       2,
			InProgress: 1,
			Verifying:  1,
			Pending:    1,
		},
	}

	update := buildMissionUpdateFromSnapshot(snapshot, "tester_verify_result", "Tester passed task 2.1", "go test ./...", "tester")
	if update.FeatureName != "todo-app" {
		t.Fatalf("unexpected feature name: %q", update.FeatureName)
	}
	if update.AutonomyState != string(AutonomyStateVerifying) {
		t.Fatalf("unexpected autonomy state: %q", update.AutonomyState)
	}
	if update.Progress.Total != 5 || update.Progress.Done != 2 || update.Progress.Verifying != 1 {
		t.Fatalf("unexpected mission progress: %#v", update.Progress)
	}
	if len(update.Findings) != 1 || update.Findings[0].Summary != "Add coverage for retry path" {
		t.Fatalf("unexpected findings payload: %#v", update.Findings)
	}
	if update.PendingEscalation == nil || update.PendingEscalation.TaskID != "2.1" {
		t.Fatalf("expected pending escalation in mission update, got %#v", update.PendingEscalation)
	}
	if len(update.CurrentTaskTitles) != 1 || update.CurrentTaskTitles[0] != "Implement sqlite persistence" {
		t.Fatalf("unexpected current task titles: %#v", update.CurrentTaskTitles)
	}
}

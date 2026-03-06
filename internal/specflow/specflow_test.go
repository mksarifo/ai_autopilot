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
}

func (c *scriptedSpecClient) Provider() string { return "fake" }

func (c *scriptedSpecClient) Stream(ctx context.Context, req models.Request) (<-chan models.StreamEvent, error) {
	c.mu.Lock()
	idx := len(c.reqs)
	c.reqs = append(c.reqs, req)
	resp := ""
	if idx < len(c.responses) {
		resp = c.responses[idx]
	}
	c.mu.Unlock()

	ch := make(chan models.StreamEvent, 2)
	if resp != "" {
		ch <- models.StreamEvent{Kind: models.StreamEventKindContent, Content: resp}
	}
	ch <- models.StreamEvent{Kind: models.StreamEventKindDone}
	close(ch)
	return ch, nil
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return string(raw)
}

func TestValidateRequirementsDocument(t *testing.T) {
	valid := `# Requirements Document

## Introduction

Sample intro.

## Requirements

### Requirement 1

**User Story:** As a user, I want alerts, so that I can react quickly

#### Acceptance Criteria

1. WHEN an error happens THEN the system SHALL log the event.
2. IF alert retries exceed threshold THEN the system SHALL pause notifications.

### Requirement 2

**User Story:** As a user, I want filtering, so that I can narrow results.

#### Acceptance Criteria

1. WHEN a status filter is selected THEN the system SHALL only show matching items.
2. IF filter value is invalid THEN the system SHALL reject it with validation feedback.

### Requirement 3

**User Story:** As a user, I want sorting, so that I can prioritize work.

#### Acceptance Criteria

1. WHEN sort order is changed THEN the system SHALL persist the selection.
2. IF no sort is selected THEN the system SHALL default to newest-first.

### Requirement 4

**User Story:** As a user, I want persistence, so that data survives restarts.

#### Acceptance Criteria

1. WHEN items are updated THEN the system SHALL write changes atomically.
2. IF storage is unavailable THEN the system SHALL surface a recoverable error.

### Requirement 5

**User Story:** As a user, I want auditability, so that I can trace changes.

#### Acceptance Criteria

1. WHEN an item changes THEN the system SHALL record timestamp and actor.
2. IF audit write fails THEN the system SHALL preserve primary operation and log failure.
`
	if err := validateRequirementsDocument(valid); err != nil {
		t.Fatalf("expected valid requirements, got %v", err)
	}
	if err := validateRequirementsDocument("# Requirements Document\n\n## Introduction\n\n## Requirements\n"); err == nil {
		t.Fatalf("expected requirements validation failure for missing content")
	}
}

func TestValidateDesignDocument(t *testing.T) {
	sectionBody := strings.Repeat("Detailed implementation notes with concrete interfaces, data contracts, tradeoffs, and failure handling. ", 4)
	valid := `## Overview
` + sectionBody + `
## Architecture
` + sectionBody + `
## Components and Interfaces
` + sectionBody + `
## Data Models
` + sectionBody + `
## Error Handling
` + sectionBody + `
## Testing Strategy
` + sectionBody
	if err := validateDesignDocument(valid); err != nil {
		t.Fatalf("expected valid design, got %v", err)
	}
	if err := validateDesignDocument("## Overview\n## Architecture"); err == nil {
		t.Fatalf("expected design validation failure for missing sections")
	}
}

func TestBuildRequirementsPrompt_DoesNotReferencePromptsFile(t *testing.T) {
	prompt := buildRequirementsPrompt(".autopilot/specs/demo/requirements.md", "clarified", "")
	if strings.Contains(prompt, "Follow the Requirements phase structure from prompts/autopilot_spec.txt") {
		t.Fatalf("prompt should not ask model to follow prompts/autopilot_spec.txt by path")
	}
	if !strings.Contains(prompt, "must NOT create or modify any file under prompts/") {
		t.Fatalf("expected strict prompts/ write prohibition")
	}
}

func TestValidateTasksAndSetTaskStatus(t *testing.T) {
	var lines []string
	lines = append(lines, "# Implementation Plan", "")
	for i := 1; i <= 10; i++ {
		title := fmt.Sprintf("Task %d implementation", i)
		if i <= 3 {
			title += " [parallel:core]"
		}
		lines = append(lines,
			fmt.Sprintf("- [ ] %d. %s", i, title),
			"  - Implement concrete code changes",
			fmt.Sprintf("  - _Requirements: %d.1_", i),
		)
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
	if !strings.Contains(string(updated), "- [x] 1. Task 1 implementation [parallel:core]") {
		t.Fatalf("expected task marked done, got:\n%s", string(updated))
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

	client := &scriptedSpecClient{responses: []string{mustJSON(t, map[string]any{
		"type": "final",
		"content": strings.Join([]string{
			"Feature summary:",
			"- Build an Electron todo app.",
			"",
			"Clarifying questions:",
			"- What platforms are required?",
			"- Is offline mode required?",
			"",
			"Assumptions if unanswered:",
			"- Default to local persistence.",
			"",
			"Draft acceptance criteria:",
			"- WHEN a todo is added THEN it SHALL appear in the list.",
		}, "\n"),
	})}}
	router := models.NewRouter()
	router.AddClient(client)

	rt := runtime.New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent", "read_file", "project_tree"},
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
		sawError          bool
		sawQuestionPrompt bool
	)
	for ev := range events {
		if ev.Type == runtime.EventTypeError {
			sawError = true
		}
		if ev.Type == runtime.EventTypeStatus && strings.Contains(ev.Message, "Clarification question") {
			sawQuestionPrompt = true
		}
	}
	if sawError {
		t.Fatalf("did not expect runtime error for normal clarification final")
	}
	if !sawQuestionPrompt {
		t.Fatalf("expected clarification question prompt to be emitted")
	}

	st, err := ctl.Status(workspace)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.FeatureName != "do-electron" {
		t.Fatalf("unexpected feature name: %q", st.FeatureName)
	}
	if st.Phase != PhaseClarification {
		t.Fatalf("expected clarification phase, got %s", st.Phase)
	}
	if !st.AwaitingClarificationQA || st.AwaitingApproval {
		t.Fatalf("expected awaiting clarification QA=true and approval=false, got qa=%t approval=%t", st.AwaitingClarificationQA, st.AwaitingApproval)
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
			"type": "tool_call",
			"id":   "call_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "clarify",
			},
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)

	rt := runtime.New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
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
	if st.Phase != PhaseClarification || !st.AwaitingClarificationQA || st.AwaitingApproval {
		t.Fatalf(
			"unexpected phase state: phase=%s awaiting_qa=%t awaiting_approval=%t",
			st.Phase,
			st.AwaitingClarificationQA,
			st.AwaitingApproval,
		)
	}
	if !strings.Contains(st.ClarifiedSummary, "Feature summary:") {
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
			"type": "tool_call",
			"id":   "call_1",
			"name": "final",
			"args": map[string]any{},
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)

	rt := runtime.New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent", "read_file", "project_tree"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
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
	if st.Phase != PhaseClarification || !st.AwaitingClarificationQA || st.AwaitingApproval {
		t.Fatalf(
			"unexpected phase state: phase=%s awaiting_qa=%t awaiting_approval=%t",
			st.Phase,
			st.AwaitingClarificationQA,
			st.AwaitingApproval,
		)
	}
	if !strings.Contains(st.ClarifiedSummary, "Feature summary:") {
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
			"type": "tool_call",
			"id":   "clarify_1",
			"name": "clarify",
			"args": map[string]any{
				"summary": "draft",
			},
		}),
	}}
	router := models.NewRouter()
	router.AddClient(client)

	rt := runtime.New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent", "read_file", "project_tree"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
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
	if st.Phase != PhaseClarification || !st.AwaitingClarificationQA || st.AwaitingApproval {
		t.Fatalf(
			"unexpected phase state: phase=%s awaiting_qa=%t awaiting_approval=%t",
			st.Phase,
			st.AwaitingClarificationQA,
			st.AwaitingApproval,
		)
	}
	if !strings.Contains(st.ClarifiedSummary, "Feature summary:") {
		t.Fatalf("expected fallback clarification summary, got: %q", st.ClarifiedSummary)
	}
}

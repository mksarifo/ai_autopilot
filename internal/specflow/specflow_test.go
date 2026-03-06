package specflow

import (
	"context"
	"encoding/json"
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
`
	if err := validateRequirementsDocument(valid); err != nil {
		t.Fatalf("expected valid requirements, got %v", err)
	}
	if err := validateRequirementsDocument("# Requirements Document\n\n## Introduction\n\n## Requirements\n"); err == nil {
		t.Fatalf("expected requirements validation failure for missing content")
	}
}

func TestValidateDesignDocument(t *testing.T) {
	valid := `## Overview
## Architecture
## Components and Interfaces
## Data Models
## Error Handling
## Testing Strategy`
	if err := validateDesignDocument(valid); err != nil {
		t.Fatalf("expected valid design, got %v", err)
	}
	if err := validateDesignDocument("## Overview\n## Architecture"); err == nil {
		t.Fatalf("expected design validation failure for missing sections")
	}
}

func TestValidateTasksAndSetTaskStatus(t *testing.T) {
	content := `# Implementation Plan

- [ ] 1. Build parser
  - Implement task parsing
  - _Requirements: 1.1_
- [ ] 1.1 Add unit tests
  - Add focused tests
  - _Requirements: 1.2_
`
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
	if !strings.Contains(string(updated), "- [x] 1. Build parser") {
		t.Fatalf("expected task marked done, got:\n%s", string(updated))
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
	if got != "todo-app-using-electron" {
		t.Fatalf("unexpected slug: %q", got)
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
	if st.FeatureName != "todo-app-using-electron" {
		t.Fatalf("unexpected feature name: %q", st.FeatureName)
	}
	if st.Phase != PhaseClarification || !st.AwaitingApproval {
		t.Fatalf("unexpected phase state: phase=%s awaiting_approval=%t", st.Phase, st.AwaitingApproval)
	}
	if !strings.Contains(st.ClarifiedSummary, "Feature summary:") {
		t.Fatalf("expected fallback clarification summary, got: %q", st.ClarifiedSummary)
	}
}

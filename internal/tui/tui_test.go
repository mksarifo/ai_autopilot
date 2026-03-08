package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"autopilot/internal/models"
	"autopilot/internal/runtime"
	"autopilot/internal/specflow"
	"autopilot/internal/tools"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func newTestModel() model {
	ti := textinput.New()
	ti.Focus()
	m := model{
		rt:                    &runtime.Runtime{},
		opts:                  Options{DefaultAgentID: "orchestrator", AgentIDs: []string{"orchestrator", "architect", "editor", "reviewer", "security_analyst", "tester"}, MaxLogLines: 1200},
		input:                 ti,
		status:                "Idle",
		workspaceRel:          ".",
		activeAgent:           "orchestrator",
		agentIDs:              []string{"orchestrator", "architect", "editor", "reviewer", "security_analyst", "tester"},
		toolLines:             []string{"No tool activity yet."},
		diffLines:             []string{"No diff preview."},
		patchDecisions:        make(chan runtime.PatchDecision, 2),
		toolApprovals:         make(chan runtime.ToolApproval, 2),
		agentDepth:            make(map[string]int),
		sessionNodeByDepth:    make(map[int]int),
		toolSpans:             make(map[string]*toolSpan),
		openToolStackByAgent:  map[string][]string{},
		openToolByAgentCallID: map[string][]string{},
		delegateParentByDepth: map[int]string{},
		activeSessionsByAgent: map[string]int{},
	}
	m.initDashboardState()
	return m
}

func mustUpdate(t *testing.T, m model, msg tea.Msg) model {
	t.Helper()
	updated, _ := m.Update(msg)
	got, ok := updated.(model)
	if !ok {
		t.Fatalf("unexpected model type: %T", updated)
	}
	return got
}

func TestParseSlashCommand(t *testing.T) {
	got := parseSlashCommand("/workspace foo/bar")
	if !got.IsCommand {
		t.Fatalf("expected command to be recognized")
	}
	if got.Name != "/workspace" {
		t.Fatalf("unexpected name: %q", got.Name)
	}
	if got.Args != "foo/bar" {
		t.Fatalf("unexpected args: %q", got.Args)
	}

	got = parseSlashCommand("/agent editor")
	if !got.IsCommand || got.Name != "/agent" || got.Args != "editor" {
		t.Fatalf("unexpected parse result: %#v", got)
	}

	got = parseSlashCommand("/changes allow")
	if !got.IsCommand || got.Name != "/changes" || got.Args != "allow" {
		t.Fatalf("unexpected changes parse result: %#v", got)
	}

	got = parseSlashCommand("/unknown thing")
	if got.IsCommand {
		t.Fatalf("unknown command should not be recognized")
	}
}

func TestMatchSlashCommands_PartialFiltering(t *testing.T) {
	matches := matchSlashCommands("/wor")
	if len(matches) == 0 {
		t.Fatalf("expected matches for /wor")
	}
	foundWorkspace := false
	for _, m := range matches {
		if strings.HasPrefix(m.Name, "/workspace") {
			foundWorkspace = true
		}
	}
	if !foundWorkspace {
		t.Fatalf("expected at least one /workspace command, got %#v", matches)
	}
}

func TestSlashDropdownOpensOnSlashInput(t *testing.T) {
	m := newTestModel()
	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if !m.slashOpen {
		t.Fatalf("expected slash menu to open")
	}
	if len(m.slashMatches) == 0 {
		t.Fatalf("expected slash menu matches")
	}
}

func TestSlashNavigationWraps(t *testing.T) {
	m := newTestModel()
	m.input.SetValue("/")
	m.refreshSlashMenu()
	if !m.slashOpen || len(m.slashMatches) < 2 {
		t.Fatalf("expected slash menu with matches")
	}

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyUp})
	if m.slashSelected != len(m.slashMatches)-1 {
		t.Fatalf("expected wrap to last selection, got %d", m.slashSelected)
	}

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyDown})
	if m.slashSelected != 0 {
		t.Fatalf("expected wrap to first selection, got %d", m.slashSelected)
	}
}

func TestSlashEnterInsertsSelectedTemplate(t *testing.T) {
	m := newTestModel()
	m.input.SetValue("/")
	m.refreshSlashMenu()

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.input.Value() != "/help" {
		t.Fatalf("expected selected template insertion, got %q", m.input.Value())
	}
}

func TestSlashTabAutocomplete(t *testing.T) {
	m := newTestModel()
	m.input.SetValue("/wor")
	m.refreshSlashMenu()

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyTab})
	if !strings.HasPrefix(m.input.Value(), "/workspace") {
		t.Fatalf("expected workspace autocompletion, got %q", m.input.Value())
	}
	if m.input.Position() != len(m.input.Value()) {
		t.Fatalf("expected cursor at end after autocomplete, got pos=%d len=%d", m.input.Position(), len(m.input.Value()))
	}
}

func TestSlashEnterTemplateMovesCursorToEnd(t *testing.T) {
	m := newTestModel()
	m.input.SetValue("/wor")
	m.refreshSlashMenu()

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.input.Value() != "/workspace" {
		t.Fatalf("expected workspace template insertion, got %q", m.input.Value())
	}
	if m.input.Position() != len(m.input.Value()) {
		t.Fatalf("expected cursor at end after template insertion, got pos=%d len=%d", m.input.Position(), len(m.input.Value()))
	}
}

func TestSlashEscClosesMenu(t *testing.T) {
	m := newTestModel()
	m.input.SetValue("/")
	m.refreshSlashMenu()

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.slashOpen {
		t.Fatalf("expected slash menu to close on esc")
	}
	if m.input.Value() != "/" {
		t.Fatalf("input text should be preserved, got %q", m.input.Value())
	}
}

func TestCommandHandlersWorkspaceAndAgent(t *testing.T) {
	m := newTestModel()

	_ = m.executeSlashCommand(parseSlashCommand("/workspace sandbox"))
	if m.workspaceRel != "sandbox" {
		t.Fatalf("expected workspace to be set, got %q", m.workspaceRel)
	}

	_ = m.executeSlashCommand(parseSlashCommand("/workspace reset"))
	if m.workspaceRel != "." {
		t.Fatalf("expected workspace reset, got %q", m.workspaceRel)
	}

	_ = m.executeSlashCommand(parseSlashCommand("/agent editor"))
	if m.activeAgent != "editor" {
		t.Fatalf("expected agent to switch, got %q", m.activeAgent)
	}

	prevMsgs := len(m.messages)
	_ = m.executeSlashCommand(parseSlashCommand("/agent does-not-exist"))
	if len(m.messages) == prevMsgs {
		t.Fatalf("expected invalid agent message to be appended")
	}
}

func TestHeaderAgentLabelUsesRunningAgent(t *testing.T) {
	m := newTestModel()
	m.running = true
	m.currentRunAgent = "architect"
	if got := m.headerAgentLabel(); got != "architect" {
		t.Fatalf("expected running agent label, got %q", got)
	}

	m.currentRunAgent = ""
	m.activeSessionsByAgent["editor"] = 1
	if got := m.headerAgentLabel(); got != "editor" {
		t.Fatalf("expected active session agent label, got %q", got)
	}

	m.running = false
	if got := m.headerAgentLabel(); got != "orchestrator" {
		t.Fatalf("expected selected agent label when idle, got %q", got)
	}
}

func TestRenderTopBar_HidesReviewBadgeWhileRunning(t *testing.T) {
	m := newTestModel()
	m.specCtl = specflow.NewController(&runtime.Runtime{}, t.TempDir(), nil)
	m.specState = specflow.State{
		Phase:            specflow.PhaseRequirements,
		AwaitingApproval: true,
	}
	m.running = true
	m.loaderHint = "spec approve"
	m.width = 140
	got := m.renderTopBar(140)
	if strings.Contains(strings.ToLower(got), "review y/n") {
		t.Fatalf("did not expect review badge while running, got %q", got)
	}
}

func TestTypedConfirmationOnEnter_ApprovesPatch(t *testing.T) {
	m := newTestModel()
	m.pendingConfirmID = "patch_1"
	m.pendingConfirmTool = "apply_patch"
	m.input.SetValue("yes")

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.pendingConfirmID != "" || m.pendingConfirmTool != "" {
		t.Fatalf("expected pending confirmation to be cleared")
	}
	select {
	case d := <-m.patchDecisions:
		if d.ID != "patch_1" || !d.Approve {
			t.Fatalf("unexpected patch decision: %+v", d)
		}
	default:
		t.Fatalf("expected patch decision to be sent")
	}
}

func TestCommandHandlersChangesPolicy(t *testing.T) {
	m := newTestModel()
	if m.allowAllChangesForWorkspace() {
		t.Fatalf("expected default change policy to require confirmation")
	}

	_ = m.executeSlashCommand(parseSlashCommand("/changes allow"))
	if !m.allowAllChangesForWorkspace() {
		t.Fatalf("expected allow-all changes policy for workspace")
	}

	_ = m.executeSlashCommand(parseSlashCommand("/changes confirm"))
	if m.allowAllChangesForWorkspace() {
		t.Fatalf("expected confirm policy after /changes confirm")
	}
}

func TestCommandHandlersClearAndStatus(t *testing.T) {
	m := newTestModel()
	m.messages = append(m.messages, chatMessage{Role: "user", Content: "hello"})
	m.history = append(m.history, models.Message{Role: models.RoleUser, Content: "hello"})

	_ = m.executeSlashCommand(parseSlashCommand("/clear"))
	if len(m.history) != 0 {
		t.Fatalf("expected history to be cleared")
	}
	if len(m.messages) != 1 || !strings.Contains(m.messages[0].Content, "Chat cleared") {
		t.Fatalf("unexpected clear message: %#v", m.messages)
	}

	_ = m.executeSlashCommand(parseSlashCommand("/status"))
	last := m.messages[len(m.messages)-1].Content
	if !strings.Contains(last, "state=") || !strings.Contains(last, "workspace=") {
		t.Fatalf("unexpected status output: %q", last)
	}
}

func TestStartupHealthRenderedInChatToolsAndStatus(t *testing.T) {
	m := newTestModel()
	m.startupHealth = []string{"openai: ok", "ollama: first token timeout after 4s"}
	m.healthDegraded = true
	m.applyStartupHealth()

	if len(m.messages) == 0 {
		t.Fatalf("expected startup health message")
	}
	last := m.messages[len(m.messages)-1].Content
	if !strings.Contains(last, "Startup health: degraded") {
		t.Fatalf("expected degraded summary, got %q", last)
	}
	if !strings.Contains(last, "- openai: ok") {
		t.Fatalf("expected provider detail in startup health message, got %q", last)
	}

	joinedTools := strings.Join(m.toolLines, "\n")
	if !strings.Contains(joinedTools, "health: openai: ok") {
		t.Fatalf("expected health line in tools panel, got %q", joinedTools)
	}

	_ = m.executeSlashCommand(parseSlashCommand("/status"))
	statusLine := m.messages[len(m.messages)-1].Content
	if !strings.Contains(statusLine, "health=degraded") {
		t.Fatalf("expected health in status output, got %q", statusLine)
	}
}

func TestNormalizeHealthLinesTrimsAndDedupes(t *testing.T) {
	got := normalizeHealthLines([]string{" openai: ok ", "", "openai: ok", "ollama: ok"})
	if len(got) != 2 {
		t.Fatalf("expected 2 normalized entries, got %d (%v)", len(got), got)
	}
	if got[0] != "openai: ok" || got[1] != "ollama: ok" {
		t.Fatalf("unexpected normalized lines: %v", got)
	}
}

func TestCompactSpecStatus(t *testing.T) {
	in := "[spec demo/requirements] Feedback applied to requirements.md. Requirements ready."
	got := compactSpecStatus(in)
	want := "Feedback applied to requirements.md. Requirements ready."
	if got != want {
		t.Fatalf("unexpected compact spec status: got=%q want=%q", got, want)
	}
}

func TestSlashCommandDoesNotTriggerRuntimeSession(t *testing.T) {
	m := newTestModel()
	m.input.SetValue("/status")
	m.refreshSlashMenu()

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.running {
		t.Fatalf("slash command should not start runtime session")
	}
	if got := m.input.Value(); got != "" {
		t.Fatalf("expected input to clear after command execution, got %q", got)
	}
}

func TestSpecSlashCommandStartsAsyncFlow(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "workspace"), 0o755); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}

	m := newTestModel()
	m.workspaceRel = "workspace"
	m.specCtl = specflow.NewController(&runtime.Runtime{}, root, nil)

	cmd := m.executeSlashCommand(parseSlashCommand("/spec build a spec workflow"))
	if cmd == nil {
		t.Fatalf("expected non-nil command for /spec <prompt>")
	}
	if !m.running {
		t.Fatalf("expected running=true for started /spec flow")
	}
	if m.events == nil {
		t.Fatalf("expected specflow event channel to be set")
	}
	for range m.events {
	}
	if m.cancel != nil {
		m.cancel()
	}
}

func TestSpecGateAppearsImmediatelyAfterRuntimeDone(t *testing.T) {
	root := t.TempDir()
	workspace := "workspace"
	feature := "demo-feature"
	workflowDir := filepath.Join(root, workspace, ".autopilot", "specs", feature)
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatalf("mkdir workflow dir: %v", err)
	}
	workflow := map[string]any{
		"version":                     1,
		"active":                      true,
		"workspace":                   workspace,
		"feature_name":                feature,
		"phase":                       "tasks",
		"mode":                        "new",
		"awaiting_approval":           true,
		"awaiting_feedback":           false,
		"awaiting_start_confirmation": false,
		"armed":                       false,
		"current_task_id":             "",
		"task_attempts":               map[string]int{},
		"last_error":                  "",
	}
	raw, err := json.Marshal(workflow)
	if err != nil {
		t.Fatalf("marshal workflow: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workflowDir, "workflow.json"), raw, 0o644); err != nil {
		t.Fatalf("write workflow.json: %v", err)
	}

	m := newTestModel()
	m.workspaceRel = workspace
	m.specCtl = specflow.NewController(&runtime.Runtime{}, root, nil)

	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{Type: runtime.EventTypeDone, AgentID: "architect", Content: "ok"},
	})

	if m.status != "Tasks review pending (press Y to approve / N to revise)" {
		t.Fatalf("expected spec approval status, got %q", m.status)
	}
	found := false
	for _, msg := range m.messages {
		if msg.Role == "system" && strings.Contains(msg.Content, "Tasks review is pending") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected immediate spec review notice in chat")
	}
}

func TestAutonomousSpecGateDoesNotAppearForLegacyApprovalFlags(t *testing.T) {
	root := t.TempDir()
	workspace := "workspace"
	feature := "demo-feature"
	workflowDir := filepath.Join(root, workspace, ".autopilot", "specs", feature)
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatalf("mkdir workflow dir: %v", err)
	}
	workflow := map[string]any{
		"version":                     1,
		"active":                      true,
		"workspace":                   workspace,
		"feature_name":                feature,
		"phase":                       "requirements",
		"mode":                        "new",
		"execution_mode":              "autonomous",
		"autonomy_state":              "running",
		"awaiting_approval":           true,
		"awaiting_feedback":           false,
		"awaiting_start_confirmation": false,
		"armed":                       false,
		"current_task_id":             "",
		"task_attempts":               map[string]int{},
		"last_error":                  "",
	}
	raw, err := json.Marshal(workflow)
	if err != nil {
		t.Fatalf("marshal workflow: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workflowDir, "workflow.json"), raw, 0o644); err != nil {
		t.Fatalf("write workflow.json: %v", err)
	}

	m := newTestModel()
	m.workspaceRel = workspace
	m.specCtl = specflow.NewController(&runtime.Runtime{}, root, nil)

	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{Type: runtime.EventTypeDone, AgentID: "architect", Content: "ok"},
	})

	if strings.Contains(m.status, "review pending") {
		t.Fatalf("did not expect review pending status in autonomous mode, got %q", m.status)
	}
	for _, msg := range m.messages {
		if msg.Role == "system" && strings.Contains(msg.Content, "review is pending") {
			t.Fatalf("did not expect review gate notice in autonomous mode, got %q", msg.Content)
		}
	}
	if _, notice, _, _ := m.specGateNotice(); notice != "" {
		t.Fatalf("expected no spec gate notice in autonomous mode, got %q", notice)
	}
}

func TestAwaitingApproval_EnterStartsSpecFeedbackDirectly(t *testing.T) {
	root := t.TempDir()
	workspace := "workspace"
	feature := "demo-feature"
	workflowDir := filepath.Join(root, workspace, ".autopilot", "specs", feature)
	if err := os.MkdirAll(workflowDir, 0o755); err != nil {
		t.Fatalf("mkdir workflow dir: %v", err)
	}
	workflow := map[string]any{
		"version":                     1,
		"active":                      true,
		"workspace":                   workspace,
		"feature_name":                feature,
		"phase":                       "requirements",
		"mode":                        "new",
		"awaiting_approval":           true,
		"awaiting_feedback":           false,
		"awaiting_start_confirmation": false,
		"armed":                       false,
		"current_task_id":             "",
		"task_attempts":               map[string]int{},
		"last_error":                  "",
		"initial_prompt":              "build app",
		"clarified_summary":           "draft",
	}
	raw, err := json.Marshal(workflow)
	if err != nil {
		t.Fatalf("marshal workflow: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workflowDir, "workflow.json"), raw, 0o644); err != nil {
		t.Fatalf("write workflow.json: %v", err)
	}

	m := newTestModel()
	m.workspaceRel = workspace
	m.specCtl = specflow.NewController(&runtime.Runtime{}, root, nil)
	m.input.SetValue("Please include offline sync behavior")

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.running {
		t.Fatalf("expected spec feedback operation to start while awaiting approval")
	}
	if m.events == nil {
		t.Fatalf("expected runtime event stream for spec feedback")
	}
	for i := 0; i < 32; i++ {
		msg := listenForRuntime(m.events)()
		m = mustUpdate(t, m, msg)
		if _, ok := msg.(sessionDoneMsg); ok {
			break
		}
	}
}

func TestNaturalPromptSubmitStillWorks(t *testing.T) {
	m := newTestModel()
	m.input.SetValue("hello")
	m.refreshSlashMenu()

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.messages) == 0 {
		t.Fatalf("expected prompt submission side effects")
	}
	foundUser := false
	for _, msg := range m.messages {
		if msg.Role == "user" && msg.Content == "hello" {
			foundUser = true
			break
		}
	}
	if !foundUser {
		t.Fatalf("expected submitted user message to be present")
	}
}

func TestPromptSubmitWhileRunningIsBlocked(t *testing.T) {
	m := newTestModel()
	m.running = true
	m.input.SetValue("next prompt")

	before := len(m.messages)
	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.messages) != before+1 {
		t.Fatalf("expected a system notice when submitting while running")
	}
	last := m.messages[len(m.messages)-1]
	if last.Role != "system" || !strings.Contains(last.Content, "still running") {
		t.Fatalf("unexpected blocked-submit message: %#v", last)
	}
	for _, msg := range m.messages {
		if msg.Role == "user" && msg.Content == "next prompt" {
			t.Fatalf("prompt should not be submitted while running")
		}
	}
}

func TestErrorEventPersistsPendingTurnInHistory(t *testing.T) {
	m := newTestModel()
	m.pendingUser = "build app"
	m.running = true

	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{Type: runtime.EventTypeError, Err: errors.New("boom")},
	})
	if len(m.history) < 2 {
		t.Fatalf("expected pending user and error assistant messages in history, got %d", len(m.history))
	}
	if m.history[0].Role != models.RoleUser || m.history[0].Content != "build app" {
		t.Fatalf("unexpected first history item: %#v", m.history[0])
	}
	if m.history[1].Role != models.RoleAssistant || !strings.Contains(strings.ToLower(m.history[1].Content), "error:") {
		t.Fatalf("unexpected second history item: %#v", m.history[1])
	}
}

func TestSensitiveToolConfirmationApprovalFlow(t *testing.T) {
	m := newTestModel()
	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type:      runtime.EventTypeToolConfirm,
			AgentID:   "tester",
			ToolName:  "run_cmd",
			ConfirmID: "call_1",
			Message:   "Confirm run_cmd: go test ./...",
		},
	})
	if m.pendingConfirmID != "call_1" {
		t.Fatalf("expected pending confirm id, got %q", m.pendingConfirmID)
	}
	if m.pendingConfirmTool != "run_cmd" {
		t.Fatalf("expected pending confirm tool, got %q", m.pendingConfirmTool)
	}

	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if m.pendingConfirmID != "" {
		t.Fatalf("expected confirmation to clear after approval")
	}
	select {
	case d := <-m.toolApprovals:
		if !d.Approve || d.ID != "call_1" || d.Tool != "run_cmd" {
			t.Fatalf("unexpected approval payload: %#v", d)
		}
	default:
		t.Fatalf("expected tool approval message")
	}
}

func TestView_NoHorizontalOverflow(t *testing.T) {
	m := newTestModel()
	m.width = 100
	m.height = 34
	m.messages = append(m.messages,
		chatMessage{Role: "user", Content: strings.Repeat("very-long-user-message ", 12)},
		chatMessage{Role: "assistant", AgentID: "editor", Content: strings.Repeat("very-long-assistant-message ", 14)},
	)
	m.toolLines = []string{
		"12:00:00 model: openai/gpt-4.1-mini (step 999)",
		strings.Repeat("tool status line ", 20),
	}
	m.diffLines = []string{
		"File: some/really/long/path/to/file.go  hunks=2  +120 -100",
		strings.Repeat("+added-content-", 12),
		strings.Repeat("-removed-content-", 12),
	}

	out := m.View()
	for _, line := range strings.Split(out, "\n") {
		if lipgloss.Width(line) > m.width {
			t.Fatalf("line exceeds width %d (got %d): %q", m.width, lipgloss.Width(line), line)
		}
	}
}

func TestView_FitsTerminalHeightAcrossLayouts(t *testing.T) {
	cases := []struct {
		name   string
		width  int
		height int
	}{
		{name: "wide_full", width: 170, height: 44},
		{name: "wide_tall", width: 240, height: 96},
		{name: "medium_full", width: 132, height: 44},
		{name: "narrow_full", width: 100, height: 44},
		{name: "compact_short", width: 170, height: 30},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel()
			m.width = tc.width
			m.height = tc.height
			m.focusPanel = moduleReview
			m.missionView = MissionSnapshotView{
				Workflow:          "specflow",
				FeatureName:       "todo-app",
				Phase:             "executing",
				ExecutionMode:     "autonomous",
				AutonomyState:     "verifying",
				Summary:           "Tester verifying batch 3",
				Detail:            "Reviewing persistence and sync checks",
				CurrentTaskIDs:    []string{"3.1", "3.2"},
				CurrentTaskTitles: []string{"Implement sqlite store", "Add sync retries"},
				ActiveAgent:       "tester",
				ActiveAgents:      []string{"orchestrator", "tester"},
				Progress: runtime.MissionProgress{
					Total:      8,
					Done:       3,
					InProgress: 1,
					Verifying:  2,
					Repairing:  1,
					Pending:    1,
				},
			}
			m.timelineEntries = []TimelineEntry{
				{Summary: "Requirements completed", Detail: "Approved automatically", AgentID: "orchestrator", Level: "info"},
				{Summary: "Implementing task 3.1", Detail: "Editor updated sqlite adapter", AgentID: "editor", Level: "run"},
				{Summary: "Tester verifying batch 3", Detail: "Running go test ./...", AgentID: "tester", Level: "run"},
			}
			m.taskGraphView = TaskGraphView{
				CurrentIDs: []string{"3.1", "3.2"},
				Progress:   m.missionView.Progress,
				Rows: []TaskRowView{
					{ID: "1.0", Number: "1.0", Title: "Bootstrap app shell", Status: "done", AssignedRole: "editor"},
					{ID: "2.0", Number: "2.0", Title: "Add command routing", Status: "done", AssignedRole: "editor"},
					{ID: "3.1", Number: "3.1", Title: "Implement sqlite store", Status: "verifying", AssignedRole: "editor", WriteScope: []string{"internal/store"}, Verification: 2},
					{ID: "3.2", Number: "3.2", Title: "Add sync retries", Status: "repairing", AssignedRole: "editor", WriteScope: []string{"internal/sync"}, Retries: 1, ReopenReason: "Reviewer requested retry backoff coverage"},
				},
			}
			m.findingsView = FindingsView{
				Items: []runtime.MissionFinding{
					{Role: "reviewer", Severity: "medium", Summary: "Retry backoff needs unit coverage"},
					{Role: "security_analyst", Severity: "low", Summary: "Input validation path needs one more assertion"},
				},
			}
			m.escalationView = EscalationView{
				Active:  true,
				Kind:    "connectivity",
				Message: "Wavespeed timed out while verifying batch 3",
				TaskID:  "3.2",
			}
			m.approvalTray = ApprovalTrayState{
				Active:   true,
				Kind:     "patch",
				ID:       "patch_123",
				ToolName: "apply_patch",
				Summary:  "Patch approval required",
				Detail:   "Editor proposes updates to the sqlite repository.",
				Lines: []string{
					"File: internal/store/sqlite.go",
					"@@",
					"-return nil",
					"+return db.Commit()",
				},
				Prompt: "Press Y to approve or N to reject this patch.",
			}
			m.messages = []chatMessage{
				{Role: "system", Content: "Mission resumed from previous interruption."},
				{Role: "user", Content: "Implement offline sync."},
				{Role: "assistant", AgentID: "orchestrator", Content: "Autonomous mission is running."},
			}
			m.syncApprovalTray()

			out := m.View()
			lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
			if len(lines) > tc.height {
				t.Fatalf("expected view to fit terminal height %d, got %d lines", tc.height, len(lines))
			}
			for _, line := range lines {
				if lipgloss.Width(line) != tc.width {
					t.Fatalf("expected exact viewport width %d, got %d: %q", tc.width, lipgloss.Width(line), line)
				}
			}
		})
	}
}

func TestView_FooterStatusStaysSingleLine(t *testing.T) {
	m := newTestModel()
	m.width = 120
	m.height = 34
	m.running = true
	m.loaderHint = "model openai/gpt-5.2 step 2 | Requirements ready. Generating design with additional context that should be truncated instead of wrapping"

	out := m.View()
	lines := strings.Split(out, "\n")
	statusCount := 0
	for _, line := range lines {
		if strings.Contains(line, "Status:") {
			statusCount++
		}
	}
	if statusCount != 1 {
		t.Fatalf("expected exactly one footer status line, got %d", statusCount)
	}
	if len(lines) != m.height {
		t.Fatalf("expected exact viewport height %d, got %d", m.height, len(lines))
	}
	for _, line := range lines {
		if lipgloss.Width(line) != m.width {
			t.Fatalf("expected exact viewport width %d, got %d: %q", m.width, lipgloss.Width(line), line)
		}
	}
}

func TestView_TightViewportKeepsSingleStatusLine(t *testing.T) {
	m := newTestModel()
	m.width = 84
	m.height = 8
	m.running = true
	m.loaderHint = "Generating requirements"
	m.runStartedAt = time.Now().Add(-7 * time.Second)
	m.input.SetValue("Ask the agent...")

	out := m.View()
	lines := strings.Split(out, "\n")
	statusCount := 0
	for _, line := range lines {
		if strings.Contains(line, "Status:") {
			statusCount++
		}
	}
	if statusCount != 1 {
		t.Fatalf("expected exactly one status line in tight viewport, got %d\n%s", statusCount, out)
	}
	if len(lines) != m.height {
		t.Fatalf("expected exact viewport height %d, got %d", m.height, len(lines))
	}
	for _, line := range lines {
		if lipgloss.Width(line) != m.width {
			t.Fatalf("expected exact viewport width %d, got %d: %q", m.width, lipgloss.Width(line), line)
		}
	}
}

func TestView_RepaintAfterLongFrameKeepsExactViewport(t *testing.T) {
	m := newTestModel()
	m.width = 140
	m.height = 36
	m.running = true
	m.loaderHint = strings.Repeat("very long live status ", 10)
	m.timelineEntries = []TimelineEntry{
		{Summary: strings.Repeat("timeline detail ", 12), Detail: strings.Repeat("detail ", 20), AgentID: "orchestrator", Level: "run"},
	}

	longFrame := m.View()
	longLines := strings.Split(strings.TrimRight(longFrame, "\n"), "\n")
	if len(longLines) != m.height {
		t.Fatalf("expected long frame height %d, got %d", m.height, len(longLines))
	}

	m.running = false
	m.loaderHint = ""
	m.timelineEntries = []TimelineEntry{
		{Summary: "Short update", AgentID: "orchestrator", Level: "info"},
	}
	shortFrame := m.View()
	shortLines := strings.Split(strings.TrimRight(shortFrame, "\n"), "\n")
	if len(shortLines) != m.height {
		t.Fatalf("expected short frame height %d, got %d", m.height, len(shortLines))
	}
	for _, line := range shortLines {
		if lipgloss.Width(line) != m.width {
			t.Fatalf("expected exact viewport width %d after repaint, got %d: %q", m.width, lipgloss.Width(line), line)
		}
	}
}

func TestView_SlashDropdownKeepsDashboardVisibleDuringSpecRun(t *testing.T) {
	m := newTestModel()
	m.width = 200
	m.height = 64
	m.running = true
	m.loaderHint = "Clarifying mission"
	m.runStartedAt = time.Now().Add(-15 * time.Second)
	m.specState = specflow.State{
		Active:        true,
		FeatureName:   "todo-list-svelte-vite-modern-ui",
		Phase:         specflow.PhaseClarification,
		ExecutionMode: specflow.ExecutionModeAutonomous,
		AutonomyState: specflow.AutonomyStateRunning,
	}
	m.missionView = MissionSnapshotView{
		Workflow:      "specflow",
		FeatureName:   "todo-list-svelte-vite-modern-ui",
		Phase:         "clarification",
		ExecutionMode: "autonomous",
		AutonomyState: "running",
		Summary:       "Clarifying mission",
		ActiveAgent:   "orchestrator",
		ActiveAgents:  []string{"orchestrator"},
	}
	m.timelineEntries = []TimelineEntry{
		{Summary: "Clarifying mission", AgentID: "orchestrator", Level: "run"},
	}
	m.messages = []chatMessage{
		{Role: "user", Content: "create a todo list app"},
		{Role: "assistant", AgentID: "orchestrator", Content: "Autonomous mission is running."},
	}
	m.input.SetValue("/spec ")
	m.refreshSlashMenu()

	out := m.View()
	for _, title := range []string{"Mission", "Timeline", "Task Graph", "Review Tray", "Chat", "Commands: /spec"} {
		if !strings.Contains(out, title) {
			t.Fatalf("expected %q to remain visible in dashboard output\n%s", title, out)
		}
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != m.height {
		t.Fatalf("expected exact viewport height %d, got %d", m.height, len(lines))
	}
	for _, line := range lines {
		if lipgloss.Width(line) != m.width {
			t.Fatalf("expected exact viewport width %d, got %d: %q", m.width, lipgloss.Width(line), line)
		}
	}
}

func TestPatchPreviewRequiresConfirmationByDefault(t *testing.T) {
	m := newTestModel()
	preview := tools.ApplyPatchResult{
		Files: []tools.ApplyPatchFilePreview{
			{
				Path: "main.go",
				Hunks: []tools.ApplyPatchHunkPreview{
					{
						OldStart: 1,
						OldLines: 1,
						NewStart: 1,
						NewLines: 1,
						Lines:    []string{"-old", "+new"},
					},
				},
			},
		},
		Validated: true,
	}
	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type:         runtime.EventTypePatchPreview,
			AgentID:      "editor",
			PatchID:      "patch_123",
			PatchPreview: preview,
		},
	})

	if m.pendingConfirmID != "patch_123" || m.pendingConfirmTool != "apply_patch" {
		t.Fatalf("expected pending patch confirmation, got id=%q tool=%q", m.pendingConfirmID, m.pendingConfirmTool)
	}
	if len(m.diffLines) == 0 || !strings.Contains(strings.Join(m.diffLines, "\n"), "File: main.go") {
		t.Fatalf("expected formatted diff lines, got %#v", m.diffLines)
	}
}

func TestPatchPreviewAutoApprovesWhenWorkspacePolicyAllows(t *testing.T) {
	m := newTestModel()
	m.executeSlashCommand(parseSlashCommand("/changes allow"))

	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type:    runtime.EventTypePatchPreview,
			AgentID: "editor",
			PatchID: "patch_auto",
			PatchPreview: tools.ApplyPatchResult{
				Files: []tools.ApplyPatchFilePreview{{Path: "main.go"}},
			},
		},
	})

	if m.pendingConfirmID != "" {
		t.Fatalf("expected no pending confirm when auto-approve enabled")
	}
	select {
	case d := <-m.patchDecisions:
		if d.ID != "patch_auto" || !d.Approve {
			t.Fatalf("unexpected patch decision: %#v", d)
		}
	default:
		t.Fatalf("expected auto approval decision")
	}
}

func TestView_LayoutOrder_MissionReviewChat(t *testing.T) {
	m := newTestModel()
	m.width = 110
	m.height = 34
	m.missionView = MissionSnapshotView{
		Workflow:      "specflow",
		FeatureName:   "todo-app",
		Phase:         "executing",
		ExecutionMode: "autonomous",
		Summary:       "Implementing task 2.1",
	}
	out := m.View()

	missionIdx := strings.Index(out, "Mission")
	timelineIdx := strings.Index(out, "Timeline")
	reviewIdx := strings.Index(out, "Review Tray")
	chatIdx := strings.Index(out, "Chat")
	if missionIdx < 0 || timelineIdx < 0 || reviewIdx < 0 || chatIdx < 0 {
		t.Fatalf("expected all panel titles in output")
	}
	if !(missionIdx < timelineIdx && timelineIdx < reviewIdx && reviewIdx < chatIdx) {
		t.Fatalf("expected order Mission -> Timeline -> Review -> Chat, got mission=%d timeline=%d review=%d chat=%d", missionIdx, timelineIdx, reviewIdx, chatIdx)
	}
}

func TestView_ReviewTrayShowsIdleStateWhenNothingPending(t *testing.T) {
	m := newTestModel()
	m.width = 110
	m.height = 34
	m.focusPanel = moduleMission
	m.pendingConfirmID = ""
	m.pendingConfirmTool = ""
	m.diffLines = []string{"No diff preview."}

	out := m.View()
	if !strings.Contains(out, "Review Tray") {
		t.Fatalf("expected review tray section")
	}
	if !strings.Contains(out, "No approvals pending.") {
		t.Fatalf("expected idle review tray body")
	}
}

func TestView_EscalationIsShownInsideMissionInsteadOfSeparatePanel(t *testing.T) {
	m := newTestModel()
	m.width = 140
	m.height = 34
	m.missionView = MissionSnapshotView{
		Workflow:      "specflow",
		FeatureName:   "todo-app",
		Phase:         "executing",
		ExecutionMode: "autonomous",
		AutonomyState: "escalation_pending",
		Summary:       "Execution blocked",
	}
	m.escalationView = EscalationView{
		Active:    true,
		Kind:      "tool_failure",
		Message:   "repeated tool failure loop detected for apply_patch",
		TaskID:    "3.2",
		CreatedAt: time.Now().UTC(),
	}

	out := m.View()
	if !strings.Contains(out, "🚨 Escalation pending") {
		t.Fatalf("expected escalation banner inside mission, got %q", out)
	}
	if strings.Contains(out, "Escalation since") {
		t.Fatalf("expected dedicated escalation panel to be removed, got %q", out)
	}
}

func TestRenderRolesPanel_UsesCompactIdleSummary(t *testing.T) {
	m := newTestModel()
	out := m.renderRolesPanel(56, 10)
	if strings.Contains(out, "Waiting for assignment") {
		t.Fatalf("expected compact idle summary, got %q", out)
	}
	if !strings.Contains(out, idleRoleSummary) {
		t.Fatalf("expected idle summary %q, got %q", idleRoleSummary, out)
	}
}

func TestRenderRolesPanel_HighlightsActiveRole(t *testing.T) {
	m := newTestModel()
	m.roleCards["editor"] = RoleCardState{
		ID:      "editor",
		Status:  "run",
		Summary: "Implementing task 2.1",
		Active:  true,
	}

	out := m.renderRolesPanel(64, 10)
	if !strings.Contains(out, "roles=6 active=1") {
		t.Fatalf("expected active count meta, got %q", out)
	}
	if !strings.Contains(out, "> editor") {
		t.Fatalf("expected active editor row, got %q", out)
	}
	if !strings.Contains(out, "Implementing task 2.1") {
		t.Fatalf("expected active role summary, got %q", out)
	}
}

func TestRenderRolesPanel_ShowsActiveModel(t *testing.T) {
	m := newTestModel()
	m.modelProvider = "openai"
	m.modelName = "gpt-5.2"
	m.currentRunAgent = "editor"
	m.roleCards["editor"] = RoleCardState{
		ID:      "editor",
		Status:  "run",
		Summary: "Implementing task 2.1",
		Active:  true,
	}

	out := m.renderRolesPanel(72, 12)
	if strings.Contains(out, "active model") {
		t.Fatalf("expected model to render on the agent row, got %q", out)
	}
	if !strings.Contains(out, "> editor") || !strings.Contains(out, "openai/gpt-5.2") {
		t.Fatalf("expected active model on editor row in swarm panel, got %q", out)
	}
}

func TestRenderRolesPanel_DoesNotTrimRoleNameWhenSpaceExists(t *testing.T) {
	m := newTestModel()
	m.modelProvider = "openai"
	m.modelName = "gpt-5.2"
	m.currentRunAgent = "orchestrator"
	m.roleCards["orchestrator"] = RoleCardState{
		ID:      "orchestrator",
		Status:  "run",
		Summary: "Generating requirements",
		Active:  true,
	}

	out := m.renderRolesPanel(96, 12)
	if strings.Contains(out, "orchestr...") {
		t.Fatalf("expected orchestrator label to fit without trimming, got %q", out)
	}
	if !strings.Contains(out, "> orchestrator") {
		t.Fatalf("expected full orchestrator row, got %q", out)
	}
}

func TestRenderMissionRibbon_HidesModelBadge(t *testing.T) {
	m := newTestModel()
	m.modelProvider = "openai"
	m.modelName = "gpt-5.2"
	m.width = 160

	out := m.renderMissionRibbon(160)
	if strings.Contains(out, "openai/gpt-5.2") {
		t.Fatalf("expected mission ribbon to hide active model, got %q", out)
	}
}

func TestRenderTaskGraphPanel_UsesCompactTaskRows(t *testing.T) {
	m := newTestModel()
	m.taskGraphView = TaskGraphView{
		CurrentIDs: []string{"3.1"},
		Progress: runtime.MissionProgress{
			Total:      3,
			Done:       1,
			InProgress: 1,
		},
		Rows: []TaskRowView{
			{ID: "1.0", Number: "1.0", Title: "Bootstrap app shell", Status: "done", AssignedRole: "editor"},
			{ID: "3.1", Number: "3.1", Title: "Implement sqlite store", Status: "verifying", AssignedRole: "editor", WriteScope: []string{"internal/store/sqlite", "internal/store/repo"}, Verification: 2, SecurityCheck: true},
			{ID: "3.2", Number: "3.2", Title: "Add sync retries", Status: "repairing", AssignedRole: "editor", WriteScope: []string{"internal/sync"}, Retries: 1, ReopenReason: "Reviewer requested retry backoff coverage"},
		},
	}

	out := m.renderTaskGraphPanel(72, 14)
	for _, noisy := range []string{"scope=internal/store/sqlite,internal/store/repo", "verify=2", "retries=1"} {
		if strings.Contains(out, noisy) {
			t.Fatalf("expected compact task meta, still found %q in %q", noisy, out)
		}
	}
	for _, compact := range []string{"> 3.1", "verify", "c2", "scope:sqlite +1", "r1"} {
		if !strings.Contains(out, compact) {
			t.Fatalf("expected compact marker %q in %q", compact, out)
		}
	}
}

func TestRenderTaskGraphPanel_SummarizesLargeQueueWhenUnfocused(t *testing.T) {
	m := newTestModel()
	m.focusPanel = moduleMission
	m.missionView.Summary = "Implementing the approved task plan"
	rows := []TaskRowView{
		{ID: "1", Number: "1", Title: "Blocked persistence migration", Status: "blocked", AssignedRole: "editor", ReopenReason: "migration contract mismatch"},
	}
	for i := 2; i <= 9; i++ {
		rows = append(rows, TaskRowView{
			ID:           fmt.Sprintf("%d", i),
			Number:       fmt.Sprintf("%d", i),
			Title:        fmt.Sprintf("Queued task %d with a long descriptive title", i),
			Status:       "pending",
			AssignedRole: "editor",
		})
	}
	m.taskGraphView = TaskGraphView{
		Progress: runtime.MissionProgress{Total: len(rows), Pending: len(rows) - 1, Blocked: 1},
		Rows:     rows,
	}

	out := m.renderTaskGraphPanel(72, 14)
	for _, want := range []string{"Focus:", "Blocked:", "Next up:", "+", "Queued task 2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected summarized task graph output to contain %q, got %q", want, out)
		}
	}
	if strings.Contains(out, "Queued task 9") {
		t.Fatalf("expected later queued tasks to be summarized away, got %q", out)
	}
}

func TestAppendWrappedDisplayLine_TimelineIndentIsStable(t *testing.T) {
	line := colorizeTimelineLine("run", "04:28:07   ↳ [architect] Running tool write_file call_1")
	indent := strings.Repeat(" ", len("04:28:07   ↳ [architect] "))
	wrapped := appendWrappedDisplayLine(nil, line, 26, indent)
	if len(wrapped) < 2 {
		t.Fatalf("expected wrapped output, got %#v", wrapped)
	}
	expectedIndent := strings.Repeat(" ", 26/3)
	for i, got := range wrapped {
		if lipgloss.Width(got) > 26 {
			t.Fatalf("expected wrapped line width <= 26, got %d: %q", lipgloss.Width(got), got)
		}
		if i > 0 && !strings.HasPrefix(got, expectedIndent) {
			t.Fatalf("expected continuation indent %q on line %d, got %q", expectedIndent, i, got)
		}
	}
}

func TestMissionEventUpdatesDashboardAndTimeline(t *testing.T) {
	m := newTestModel()

	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type: runtime.EventTypeMission,
			Mission: &runtime.MissionUpdate{
				Workflow:          "specflow",
				FeatureName:       "todo-app",
				Phase:             "executing",
				AutonomyState:     "running",
				Kind:              "task_execute",
				Summary:           "Implementing task 2.1",
				Detail:            "Build sqlite repository",
				CurrentTaskIDs:    []string{"2.1"},
				CurrentTaskTitles: []string{"Build sqlite repository"},
				ActiveAgent:       "editor",
				ActiveAgents:      []string{"orchestrator", "editor"},
				Progress: runtime.MissionProgress{
					Total:      6,
					Done:       1,
					InProgress: 1,
					Pending:    4,
				},
			},
		},
	})

	if m.missionView.FeatureName != "todo-app" {
		t.Fatalf("expected mission feature to update, got %q", m.missionView.FeatureName)
	}
	if len(m.timelineEntries) != 1 {
		t.Fatalf("expected one timeline entry, got %d", len(m.timelineEntries))
	}
	if got := m.timelineEntries[0].Summary; got != "Implementing task 2.1" {
		t.Fatalf("unexpected timeline summary: %q", got)
	}
	if m.roleCards["editor"].Summary != "Implementing task 2.1" {
		t.Fatalf("expected editor role card to reflect mission summary, got %#v", m.roleCards["editor"])
	}
}

func TestMissionHeartbeatDeduplicatesTimeline(t *testing.T) {
	m := newTestModel()
	msg := runtimeEventMsg{
		event: runtime.Event{
			Type: runtime.EventTypeMission,
			Mission: &runtime.MissionUpdate{
				Workflow:      "specflow",
				FeatureName:   "todo-app",
				Phase:         "executing",
				AutonomyState: "running",
				Kind:          "heartbeat",
				Summary:       "Implementing task 2.1",
				ActiveAgent:   "editor",
			},
		},
	}

	m = mustUpdate(t, m, msg)
	m = mustUpdate(t, m, msg)
	if len(m.timelineEntries) != 1 {
		t.Fatalf("expected deduplicated heartbeat timeline, got %d entries", len(m.timelineEntries))
	}
}

func TestSpecStatusDoesNotDuplicateTimelineEntry(t *testing.T) {
	m := newTestModel()

	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type:    runtime.EventTypeStatus,
			AgentID: "orchestrator",
			Message: "[spec todo/clarification] Clarification complete. Generating requirements.",
		},
	})

	if len(m.timelineEntries) != 0 {
		t.Fatalf("expected spec status to avoid standalone timeline duplication, got %d entries", len(m.timelineEntries))
	}
}

func TestFocusShortcutsSwitchMissionModules(t *testing.T) {
	m := newTestModel()
	if m.focusPanel != moduleMission {
		t.Fatalf("expected mission module focus by default, got %d", m.focusPanel)
	}
	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyTab})
	if m.focusPanel != moduleTimeline {
		t.Fatalf("expected timeline focus after tab, got %d", m.focusPanel)
	}
	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyTab})
	if m.focusPanel != moduleTaskGraph {
		t.Fatalf("expected task graph focus after second tab, got %d", m.focusPanel)
	}
	m = mustUpdate(t, m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.focusPanel != moduleTimeline {
		t.Fatalf("expected shift+tab to move back to timeline, got %d", m.focusPanel)
	}
}

func TestTokenCountUpdatesFromStreamingAndDone(t *testing.T) {
	m := newTestModel()
	m.running = true

	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type:  runtime.EventTypeToken,
			Token: "Hello world from stream",
		},
	})
	if m.outputTokens <= 0 {
		t.Fatalf("expected positive output token count, got %d", m.outputTokens)
	}
	current := m.outputTokens

	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type:    runtime.EventTypeDone,
			AgentID: "editor",
			Content: "done",
		},
	})
	if m.totalTokens < current {
		t.Fatalf("expected total tokens to include current output tokens, got total=%d current=%d", m.totalTokens, current)
	}
}

func TestToolsPanelRendersSessionTreeAndFlameGraph(t *testing.T) {
	m := newTestModel()
	m.resetSessionVisuals()

	callArgs := json.RawMessage(`{"path":"hello.go","content":"package main"}`)
	okResult := json.RawMessage(`{"ok":true}`)

	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{Type: runtime.EventTypeAgentSwitch, AgentID: "orchestrator", Message: "agent=orchestrator depth=0"},
	})
	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type:    runtime.EventTypeEnvelope,
			AgentID: "orchestrator",
			Envelope: &runtime.ParsedEnvelope{
				ToolCall: &runtime.ToolCallEnvelope{
					Type: runtime.EnvelopeTypeToolCall,
					ID:   "call_1",
					Name: "delegate_agent",
					Args: &callArgs,
				},
			},
		},
	})
	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{Type: runtime.EventTypeAgentSwitch, AgentID: "editor", Message: "agent=editor depth=1"},
	})
	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type:    runtime.EventTypeEnvelope,
			AgentID: "editor",
			Envelope: &runtime.ParsedEnvelope{
				ToolCall: &runtime.ToolCallEnvelope{
					Type: runtime.EnvelopeTypeToolCall,
					ID:   "call_1",
					Name: "write_file",
					Args: &callArgs,
				},
			},
		},
	})
	m = mustUpdate(t, m, runtimeEventMsg{
		event: runtime.Event{
			Type:    runtime.EventTypeEnvelope,
			AgentID: "editor",
			Envelope: &runtime.ParsedEnvelope{
				ToolResult: &runtime.ToolResultEnvelope{
					Type:   runtime.EnvelopeTypeToolResult,
					ID:     "call_1",
					Name:   "write_file",
					Result: &okResult,
				},
			},
		},
	})

	lines := m.renderToolPanelLines()
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "[Session Tree]") {
		t.Fatalf("expected session tree section in tools panel")
	}
	if !strings.Contains(joined, "orchestrator depth=0") || !strings.Contains(joined, "editor depth=1") || !strings.Contains(joined, "via delegate_agent(call_1)") {
		t.Fatalf("expected delegation tree entries, got:\n%s", joined)
	}
	if !strings.Contains(joined, "[Tool Flame]") {
		t.Fatalf("expected tool flame section in tools panel")
	}
	if !strings.Contains(joined, "orchestrator.delegate_agent(call_1)") || !strings.Contains(joined, "editor.write_file(call_1)") {
		t.Fatalf("expected flame lines for delegate + child tool, got:\n%s", joined)
	}
}

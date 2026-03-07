package tui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	return model{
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

func TestView_LayoutOrder_ToolsDiffChat(t *testing.T) {
	m := newTestModel()
	m.width = 110
	m.height = 34
	out := m.View()

	toolsIdx := strings.Index(out, "Tools")
	diffIdx := strings.Index(out, "Diff Preview")
	chatIdx := strings.Index(out, "Chat")
	if toolsIdx < 0 || diffIdx < 0 || chatIdx < 0 {
		t.Fatalf("expected all panel titles in output")
	}
	if !(toolsIdx < diffIdx && diffIdx < chatIdx) {
		t.Fatalf("expected order Tools -> Diff -> Chat, got indices tools=%d diff=%d chat=%d", toolsIdx, diffIdx, chatIdx)
	}
}

func TestView_DiffCollapsedWhenNotNeeded(t *testing.T) {
	m := newTestModel()
	m.width = 110
	m.height = 34
	m.focusPanel = panelChat
	m.pendingConfirmID = ""
	m.pendingConfirmTool = ""
	m.diffLines = []string{"No diff preview."}

	out := m.View()
	if !strings.Contains(out, "Diff Preview [collapsed]") {
		t.Fatalf("expected collapsed diff panel title")
	}
	if !strings.Contains(out, "No pending diff. Panel collapsed.") {
		t.Fatalf("expected collapsed diff panel body")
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

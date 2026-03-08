package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"autopilot/internal/runtime"
	"autopilot/internal/specflow"
)

const (
	moduleMission = iota
	moduleTimeline
	moduleTaskGraph
	moduleReview
	moduleChat
)

const (
	maxChatEntries     = 240
	maxTimelineEntries = 320
	idleRoleSummary    = "Standby"
)

var defaultRoleOrder = []string{
	"orchestrator",
	"architect",
	"editor",
	"reviewer",
	"security_analyst",
	"tester",
}

type MissionSnapshotView struct {
	Workflow          string
	FeatureName       string
	Phase             string
	ExecutionMode     string
	AutonomyState     string
	Kind              string
	Summary           string
	Detail            string
	CurrentTaskIDs    []string
	CurrentTaskTitles []string
	ActiveAgent       string
	ActiveAgents      []string
	Progress          runtime.MissionProgress
	Findings          []runtime.MissionFinding
	PendingApproval   *runtime.PendingApproval
	PendingEscalation *runtime.MissionEscalation
	UpdatedAt         time.Time
}

type TimelineEntry struct {
	At        time.Time
	Kind      string
	AgentID   string
	Summary   string
	Detail    string
	Level     string
	SubEvent  bool
	Heartbeat bool
}

type RoleCardState struct {
	ID        string
	Status    string
	Summary   string
	Active    bool
	UpdatedAt time.Time
}

type TaskRowView struct {
	ID            string
	Number        string
	Title         string
	Status        string
	AssignedRole  string
	Retries       int
	WriteScope    []string
	Verification  int
	ReopenReason  string
	SecurityCheck bool
}

type TaskGraphView struct {
	Rows       []TaskRowView
	CurrentIDs []string
	Progress   runtime.MissionProgress
	UpdatedAt  time.Time
}

type ApprovalTrayState struct {
	Active    bool
	Kind      string
	ID        string
	ToolName  string
	Summary   string
	Detail    string
	Lines     []string
	Prompt    string
	UpdatedAt time.Time
}

type FindingsView struct {
	Items []runtime.MissionFinding
}

type EscalationView struct {
	Active    bool
	Kind      string
	Message   string
	TaskID    string
	CreatedAt time.Time
}

func (m *model) initDashboardState() {
	if len(m.roleOrder) == 0 {
		m.roleOrder = roleOrder(m.agentIDs)
	}
	if m.roleCards == nil {
		m.roleCards = make(map[string]RoleCardState, len(m.roleOrder))
	}
	for _, role := range m.roleOrder {
		if _, ok := m.roleCards[role]; ok {
			continue
		}
		m.roleCards[role] = RoleCardState{
			ID:      role,
			Status:  "idle",
			Summary: idleRoleSummary,
		}
	}
}

func roleOrder(agentIDs []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(defaultRoleOrder)+len(agentIDs))
	for _, role := range defaultRoleOrder {
		seen[role] = struct{}{}
		out = append(out, role)
	}
	for _, role := range agentIDs {
		role = strings.TrimSpace(role)
		if role == "" {
			continue
		}
		if _, ok := seen[role]; ok {
			continue
		}
		seen[role] = struct{}{}
		out = append(out, role)
	}
	return out
}

func (m *model) appendChatMessage(msg chatMessage) {
	m.messages = append(m.messages, msg)
	if len(m.messages) > maxChatEntries {
		overflow := len(m.messages) - maxChatEntries
		m.messages = append([]chatMessage(nil), m.messages[overflow:]...)
		if m.streamMsgIdx >= 0 {
			m.streamMsgIdx -= overflow
			if m.streamMsgIdx < 0 || m.streamMsgIdx >= len(m.messages) {
				m.streamMsgIdx = -1
			}
		}
	}
}

func (m *model) replaceChatMessages(msgs []chatMessage) {
	if len(msgs) > maxChatEntries {
		msgs = msgs[len(msgs)-maxChatEntries:]
	}
	m.messages = append([]chatMessage(nil), msgs...)
	if len(m.messages) == 0 {
		m.streamMsgIdx = -1
	}
}

func (m *model) appendTimeline(entry TimelineEntry) {
	if entry.At.IsZero() {
		entry.At = time.Now()
	}
	entry.Summary = strings.TrimSpace(entry.Summary)
	entry.Detail = strings.TrimSpace(entry.Detail)
	if entry.Summary == "" && entry.Detail == "" {
		return
	}
	if entry.Heartbeat && len(m.timelineEntries) > 0 {
		last := m.timelineEntries[len(m.timelineEntries)-1]
		if last.Heartbeat && last.Summary == entry.Summary && last.Detail == entry.Detail && last.AgentID == entry.AgentID {
			last.At = entry.At
			last.Kind = entry.Kind
			last.Level = entry.Level
			m.timelineEntries[len(m.timelineEntries)-1] = last
			return
		}
	}
	m.timelineEntries = append(m.timelineEntries, entry)
	if len(m.timelineEntries) > maxTimelineEntries {
		m.timelineEntries = append([]TimelineEntry(nil), m.timelineEntries[len(m.timelineEntries)-maxTimelineEntries:]...)
	}
}

func (m *model) missionActive() bool {
	return strings.TrimSpace(m.missionView.FeatureName) != "" ||
		m.specState.Active ||
		m.specState.Phase == specflow.PhaseExecuting ||
		m.specState.ExecutionMode == specflow.ExecutionModeAutonomous
}

func (m *model) hydrateMissionDashboard() {
	if m.specCtl == nil {
		return
	}
	snapshot, err := m.specCtl.DashboardSnapshot(m.workspaceRel)
	if err != nil {
		return
	}
	m.applyDashboardSnapshot(snapshot)
}

func (m *model) applyDashboardSnapshot(snapshot specflow.DashboardSnapshot) {
	m.initDashboardState()
	m.specState = snapshot.State
	m.missionView.Workflow = "specflow"
	m.missionView.FeatureName = strings.TrimSpace(snapshot.State.FeatureName)
	m.missionView.Phase = strings.TrimSpace(string(snapshot.State.Phase))
	m.missionView.ExecutionMode = strings.TrimSpace(string(snapshot.State.ExecutionMode))
	m.missionView.AutonomyState = strings.TrimSpace(string(snapshot.State.AutonomyState))
	if m.missionView.Summary == "" {
		m.missionView.Summary = missionSummaryFromState(snapshot.State)
	}
	if m.missionView.Detail == "" {
		m.missionView.Detail = strings.TrimSpace(snapshot.State.LastError)
	}
	m.missionView.CurrentTaskIDs = append([]string(nil), snapshot.CurrentTaskIDs...)
	m.missionView.CurrentTaskTitles = append([]string(nil), snapshot.CurrentTaskTitles...)
	m.missionView.Progress = runtime.MissionProgress{
		Total:      snapshot.Progress.Total,
		Done:       snapshot.Progress.Done,
		Pending:    snapshot.Progress.Pending,
		InProgress: snapshot.Progress.InProgress,
		Verifying:  snapshot.Progress.Verifying,
		Repairing:  snapshot.Progress.Repairing,
		Blocked:    snapshot.Progress.Blocked,
	}
	m.missionView.Findings = findingsFromSpec(snapshot.State.LatestFindings)
	m.missionView.UpdatedAt = snapshot.State.UpdatedAt
	if snapshot.State.PendingEscalation != nil {
		m.missionView.PendingEscalation = &runtime.MissionEscalation{
			Kind:      snapshot.State.PendingEscalation.Kind,
			Message:   snapshot.State.PendingEscalation.Message,
			TaskID:    snapshot.State.PendingEscalation.TaskID,
			CreatedAt: snapshot.State.PendingEscalation.CreatedAt,
		}
	} else {
		m.missionView.PendingEscalation = nil
	}
	m.findingsView = FindingsView{Items: append([]runtime.MissionFinding(nil), m.missionView.Findings...)}
	if m.missionView.PendingEscalation != nil {
		m.escalationView = EscalationView{
			Active:    true,
			Kind:      m.missionView.PendingEscalation.Kind,
			Message:   m.missionView.PendingEscalation.Message,
			TaskID:    m.missionView.PendingEscalation.TaskID,
			CreatedAt: m.missionView.PendingEscalation.CreatedAt,
		}
	} else {
		m.escalationView = EscalationView{}
	}
	rows := make([]TaskRowView, 0, len(snapshot.Tasks))
	for _, task := range snapshot.Tasks {
		rows = append(rows, TaskRowView{
			ID:            task.ID,
			Number:        task.Number,
			Title:         strings.TrimSpace(task.Title),
			Status:        string(task.Status),
			AssignedRole:  strings.TrimSpace(task.AssignedRole),
			Retries:       task.Retries,
			WriteScope:    append([]string(nil), task.WriteScope...),
			Verification:  len(task.Verification),
			ReopenReason:  strings.TrimSpace(task.ReopenReason),
			SecurityCheck: task.SecurityRelevant,
		})
	}
	m.taskGraphView = TaskGraphView{
		Rows:       rows,
		CurrentIDs: append([]string(nil), snapshot.CurrentTaskIDs...),
		Progress:   m.missionView.Progress,
		UpdatedAt:  snapshot.State.UpdatedAt,
	}
	m.refreshRoleCards("", "", "")
	m.syncApprovalTray()
}

func findingsFromSpec(findings []specflow.ReviewFinding) []runtime.MissionFinding {
	if len(findings) == 0 {
		return nil
	}
	out := make([]runtime.MissionFinding, 0, len(findings))
	for _, finding := range findings {
		out = append(out, runtime.MissionFinding{
			Role:     strings.TrimSpace(finding.Role),
			Severity: strings.TrimSpace(finding.Severity),
			Summary:  strings.TrimSpace(finding.Summary),
		})
	}
	return out
}

func missionSummaryFromState(st specflow.State) string {
	switch {
	case st.ExecutionMode == specflow.ExecutionModeAutonomous && st.AutonomyState == specflow.AutonomyStateEscalationPending:
		return "Escalation pending"
	case st.ExecutionMode == specflow.ExecutionModeAutonomous && st.AutonomyState == specflow.AutonomyStateRepairing:
		return "Repairing blocked work"
	case st.ExecutionMode == specflow.ExecutionModeAutonomous && st.AutonomyState == specflow.AutonomyStateVerifying:
		return "Verifying current batch"
	case st.Phase == specflow.PhaseExecuting:
		return "Executing task graph"
	case st.Phase == specflow.PhaseTasks:
		return "Preparing task graph"
	case st.Phase == specflow.PhaseDesign:
		return "Preparing design"
	case st.Phase == specflow.PhaseRequirements:
		return "Preparing requirements"
	case st.Phase == specflow.PhaseClarification:
		return "Clarifying objective"
	case st.Phase == specflow.PhaseCompleted:
		return "Mission completed"
	case st.Armed:
		return "Spec mode armed"
	default:
		return "Idle"
	}
}

func (m *model) applyMissionUpdate(update runtime.MissionUpdate) {
	m.initDashboardState()
	if strings.TrimSpace(update.Workflow) != "" {
		m.missionView.Workflow = strings.TrimSpace(update.Workflow)
	}
	if strings.TrimSpace(update.FeatureName) != "" {
		m.missionView.FeatureName = strings.TrimSpace(update.FeatureName)
	}
	if strings.TrimSpace(update.Phase) != "" {
		m.missionView.Phase = strings.TrimSpace(update.Phase)
	}
	if strings.TrimSpace(update.AutonomyState) != "" {
		m.missionView.AutonomyState = strings.TrimSpace(update.AutonomyState)
	}
	m.missionView.Kind = strings.TrimSpace(update.Kind)
	if strings.TrimSpace(update.Summary) != "" {
		m.missionView.Summary = strings.TrimSpace(update.Summary)
	}
	if strings.TrimSpace(update.Detail) != "" || update.Kind != "heartbeat" {
		m.missionView.Detail = strings.TrimSpace(update.Detail)
	}
	m.missionView.CurrentTaskIDs = append([]string(nil), update.CurrentTaskIDs...)
	m.missionView.CurrentTaskTitles = append([]string(nil), update.CurrentTaskTitles...)
	m.missionView.ActiveAgent = strings.TrimSpace(update.ActiveAgent)
	m.missionView.ActiveAgents = append([]string(nil), update.ActiveAgents...)
	m.missionView.Progress = update.Progress
	m.missionView.Findings = append([]runtime.MissionFinding(nil), update.Findings...)
	m.missionView.PendingApproval = update.PendingApproval
	m.missionView.PendingEscalation = update.PendingEscalation
	m.missionView.UpdatedAt = update.UpdatedAt
	if m.missionView.UpdatedAt.IsZero() {
		m.missionView.UpdatedAt = time.Now()
	}
	m.findingsView = FindingsView{Items: append([]runtime.MissionFinding(nil), update.Findings...)}
	if update.PendingEscalation != nil {
		m.escalationView = EscalationView{
			Active:    true,
			Kind:      update.PendingEscalation.Kind,
			Message:   update.PendingEscalation.Message,
			TaskID:    update.PendingEscalation.TaskID,
			CreatedAt: update.PendingEscalation.CreatedAt,
		}
	} else {
		m.escalationView = EscalationView{}
	}
	level := levelForMissionKind(update.Kind, update.PendingEscalation != nil)
	summary := compactDashboardText(fallbackText(update.Summary, missionSummaryFromState(m.specState)), 140)
	detail := compactDashboardText(strings.TrimSpace(update.Detail), 180)
	m.appendTimeline(TimelineEntry{
		At:        chooseTime(update.UpdatedAt, time.Now()),
		Kind:      strings.TrimSpace(update.Kind),
		AgentID:   fallbackAgent(update.ActiveAgent, agentsForMission(update.ActiveAgents)),
		Summary:   summary,
		Detail:    detail,
		Level:     level,
		Heartbeat: strings.EqualFold(strings.TrimSpace(update.Kind), "heartbeat"),
	})
	m.hydrateMissionDashboard()
	m.refreshRoleCards(m.missionView.ActiveAgent, m.missionView.Summary, level)
	m.syncApprovalTray()
}

func chooseTime(primary, fallback time.Time) time.Time {
	if !primary.IsZero() {
		return primary
	}
	return fallback
}

func agentsForMission(active []string) string {
	if len(active) == 0 {
		return ""
	}
	return strings.TrimSpace(active[0])
}

func fallbackText(v, fallback string) string {
	v = strings.TrimSpace(v)
	if v != "" {
		return v
	}
	return strings.TrimSpace(fallback)
}

func levelForMissionKind(kind string, hasEscalation bool) string {
	if hasEscalation {
		return "danger"
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "task_error", "tester_verify_error", "review_error", "security_review_error", "error":
		return "danger"
	case "review_result", "security_review_result":
		return "warn"
	case "tester_verify_start", "review_start", "security_review_start", "task_execute", "heartbeat":
		return "run"
	case "task_done", "complete", "done":
		return "info"
	default:
		return "neutral"
	}
}

func (m *model) refreshRoleCards(activeAgent, summary, level string) {
	m.initDashboardState()
	active := map[string]struct{}{}
	for _, role := range m.missionView.ActiveAgents {
		role = strings.TrimSpace(role)
		if role == "" {
			continue
		}
		active[role] = struct{}{}
	}
	if strings.TrimSpace(activeAgent) != "" {
		active[strings.TrimSpace(activeAgent)] = struct{}{}
	}
	if m.currentRunAgent != "" {
		active[strings.TrimSpace(m.currentRunAgent)] = struct{}{}
	}
	now := time.Now()
	for _, role := range m.roleOrder {
		card := m.roleCards[role]
		card.ID = role
		_, card.Active = active[role]
		if card.Active {
			card.Status = levelForRole(role, level)
			if strings.TrimSpace(summary) != "" {
				card.Summary = summary
			} else if strings.TrimSpace(m.missionView.Summary) != "" {
				card.Summary = m.missionView.Summary
			}
			card.UpdatedAt = now
		} else if card.Status == "" {
			card.Status = "idle"
			card.Summary = idleRoleSummary
		}
		m.roleCards[role] = card
	}
}

func levelForRole(role, level string) string {
	role = strings.TrimSpace(role)
	switch role {
	case "reviewer":
		if level == "danger" || level == "warn" {
			return "review"
		}
	case "security_analyst":
		if level == "danger" || level == "warn" {
			return "security"
		}
	case "tester":
		if level == "run" {
			return "verify"
		}
	}
	if level == "" {
		return "active"
	}
	return level
}

func (m *model) addRuntimeTimeline(kind, agentID, summary, detail, level string) {
	agentID = strings.TrimSpace(agentID)
	summary = compactDashboardText(summary, 140)
	detail = compactDashboardText(detail, 180)
	if summary == "" && detail == "" {
		return
	}
	m.appendTimeline(TimelineEntry{
		At:       time.Now(),
		Kind:     kind,
		AgentID:  agentID,
		Summary:  summary,
		Detail:   detail,
		Level:    fallbackText(level, "neutral"),
		SubEvent: m.missionActive(),
	})
	if agentID != "" {
		card := m.roleCards[agentID]
		card.ID = agentID
		card.Summary = fallbackText(summary, detail)
		card.Status = levelForRole(agentID, level)
		card.UpdatedAt = time.Now()
		card.Active = true
		m.roleCards[agentID] = card
	}
}

func (m *model) syncApprovalTray() {
	switch {
	case m.pendingConfirmID != "" && strings.EqualFold(strings.TrimSpace(m.pendingConfirmTool), "apply_patch"):
		m.approvalTray = ApprovalTrayState{
			Active:    true,
			Kind:      "patch",
			ID:        m.pendingConfirmID,
			ToolName:  "apply_patch",
			Summary:   "Patch approval required",
			Detail:    fmt.Sprintf("Patch %s is waiting for confirmation.", m.pendingConfirmID),
			Lines:     append([]string(nil), m.diffLines...),
			Prompt:    "Press Y to approve or N to reject this patch.",
			UpdatedAt: time.Now(),
		}
	case m.pendingConfirmID != "":
		toolName := strings.TrimSpace(m.pendingConfirmTool)
		if toolName == "" {
			toolName = "tool"
		}
		m.approvalTray = ApprovalTrayState{
			Active:    true,
			Kind:      "tool",
			ID:        m.pendingConfirmID,
			ToolName:  toolName,
			Summary:   fmt.Sprintf("Sensitive tool approval required: %s", toolName),
			Detail:    fmt.Sprintf("%s %s is waiting for confirmation.", toolName, m.pendingConfirmID),
			Lines:     []string{fmt.Sprintf("Tool: %s", toolName), fmt.Sprintf("Confirmation ID: %s", m.pendingConfirmID)},
			Prompt:    "Press Y to approve or N to reject this command.",
			UpdatedAt: time.Now(),
		}
	case m.missionView.PendingApproval != nil:
		pending := m.missionView.PendingApproval
		m.approvalTray = ApprovalTrayState{
			Active:    true,
			Kind:      strings.TrimSpace(pending.Kind),
			ID:        strings.TrimSpace(pending.ID),
			ToolName:  strings.TrimSpace(pending.ToolName),
			Summary:   fallbackText(pending.Summary, "Approval pending"),
			Detail:    fallbackText(pending.ToolName, pending.Kind),
			Lines:     []string{fallbackText(pending.Summary, "Approval pending")},
			Prompt:    "Review context before approving.",
			UpdatedAt: time.Now(),
		}
	default:
		m.approvalTray = ApprovalTrayState{}
	}
	if !m.specInteractiveGatesEnabled() {
		return
	}
	key, msg, _, placeholder := m.specGateNotice()
	if key == "" || m.approvalTray.Active {
		return
	}
	m.approvalTray = ApprovalTrayState{
		Active:    true,
		Kind:      "spec_gate",
		ID:        key,
		Summary:   msg,
		Detail:    reviewPendingStatusForPhase(m.specState.Phase),
		Lines:     []string{msg},
		Prompt:    placeholder,
		UpdatedAt: time.Now(),
	}
}

func taskCurrentSet(ids []string) map[string]struct{} {
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		set[id] = struct{}{}
	}
	return set
}

func sortedRoleCards(roleCards map[string]RoleCardState, order []string) []RoleCardState {
	if len(roleCards) == 0 {
		return nil
	}
	used := map[string]struct{}{}
	out := make([]RoleCardState, 0, len(roleCards))
	for _, role := range order {
		card, ok := roleCards[role]
		if !ok {
			continue
		}
		used[role] = struct{}{}
		out = append(out, card)
	}
	extras := make([]string, 0, len(roleCards))
	for role := range roleCards {
		if _, ok := used[role]; ok {
			continue
		}
		extras = append(extras, role)
	}
	sort.Strings(extras)
	for _, role := range extras {
		out = append(out, roleCards[role])
	}
	return out
}

func compactDashboardText(raw string, limit int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lines := strings.Split(raw, "\n")
	head := strings.TrimSpace(lines[0])
	if len(lines) > 1 {
		head += " ..."
	}
	if limit > 0 && utf8StringWidth(head) > limit {
		head = truncate(head, limit)
	}
	return head
}

func utf8StringWidth(s string) int {
	return len([]rune(s))
}

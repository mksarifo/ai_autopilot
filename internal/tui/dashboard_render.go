package tui

import (
	"fmt"
	"strings"
	"time"

	"autopilot/internal/runtime"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var (
	ribbonStyle = lipgloss.NewStyle().
			Bold(true).
			Padding(0, 1).
			Foreground(lipgloss.AdaptiveColor{Light: "#0B1324", Dark: "#E2E8F0"}).
			Background(lipgloss.AdaptiveColor{Light: "#D6E4FF", Dark: "#172554"})
	moduleKeyStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.AdaptiveColor{Light: "#2563EB", Dark: "#7DD3FC"})
	timelineInfoStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#CBD5E1"})
	timelineTimeStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#64748B", Dark: "#94A3B8"})
	timelineRunStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.AdaptiveColor{Light: "#166534", Dark: "#4ADE80"})
	timelineWarnStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.AdaptiveColor{Light: "#9A3412", Dark: "#FB923C"})
	timelineDangerStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"})
	roleActiveStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.AdaptiveColor{Light: "#0369A1", Dark: "#7DD3FC"})
	roleIdleStyle = lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "#475569", Dark: "#94A3B8"})
	findingsHighStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.AdaptiveColor{Light: "#7F1D1D", Dark: "#4C0519"}).
				Background(lipgloss.AdaptiveColor{Light: "#FECACA", Dark: "#FB7185"}).
				Padding(0, 1)
	findingsMediumStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.AdaptiveColor{Light: "#7C2D12", Dark: "#5F2A0A"}).
				Background(lipgloss.AdaptiveColor{Light: "#FED7AA", Dark: "#F59E0B"}).
				Padding(0, 1)
	findingsLowStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.AdaptiveColor{Light: "#1E3A8A", Dark: "#082F49"}).
				Background(lipgloss.AdaptiveColor{Light: "#DBEAFE", Dark: "#60A5FA"}).
				Padding(0, 1)
	missionHeroStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#F8FAFC"})
	missionDetailStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#334155", Dark: "#CBD5E1"})
	progressDoneStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#059669", Dark: "#4ADE80"})
	progressActiveStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#0EA5E9", Dark: "#7DD3FC"})
	progressWarnStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#D97706", Dark: "#FBBF24"})
	progressBlockedStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#DC2626", Dark: "#FB7185"})
	progressPendingStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#94A3B8", Dark: "#475569"})
	cardActiveStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.AdaptiveColor{Light: "#2563EB", Dark: "#60A5FA"}).
			Padding(0, 1)
	cardIdleStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#334155"}).
			Padding(0, 1)
)

const dashboardSectionChrome = 3

func (m model) View() string {
	w := m.width
	if w <= 0 {
		w = 1
	}
	h := m.height
	if h <= 0 {
		h = 1
	}
	if h < 18 || w < 96 {
		return m.renderTightViewport(w, h)
	}

	header := m.renderMissionRibbon(w)
	dropdown := m.renderSlashDropdown(w)
	dropdownLines := m.estimateSlashDropdownLines()
	fixedLines := 7 + dropdownLines
	mainHeight, reviewHeight, chatHeight := allocateDashboardHeights(h-fixedLines, m.approvalTray.Active)

	body := m.renderDashboardBody(w, mainHeight)
	review := m.renderReviewTray(w, reviewHeight)
	chat := m.renderChatTray(w, chatHeight)
	sep := subtleStyle.Width(w).Render(strings.Repeat("─", w))
	statusPrefix := statusLabelStyle.Render("Status:")
	statusText := truncateDisplay(m.statusLine(), max(1, w-lipgloss.Width(statusPrefix)-1))
	statusLine := fmt.Sprintf("%s %s", statusPrefix, statusText)
	controlsText := truncateDisplay(strings.Join([]string{
		"Ctrl+1 Mission",
		"Ctrl+2 Timeline",
		"Ctrl+3 Tasks",
		"Ctrl+4 Review",
		"Ctrl+5 Chat",
		"Tab cycle",
		"PgUp/PgDn scroll",
		"Y/N approve",
		"/ commands",
		"Ctrl+C quit",
	}, "  "), w)
	controlsLine := subtleStyle.Render(controlsText)
	inputPrefix := highlightStyle.Render("You> ")
	inputTextWidth := max(1, w-lipgloss.Width("You> ")-1)
	input := m.input
	input.Width = inputTextWidth

	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\n")
	b.WriteString(sep)
	b.WriteString("\n")
	b.WriteString(body)
	b.WriteString("\n")
	b.WriteString(review)
	b.WriteString("\n")
	b.WriteString(chat)
	b.WriteString("\n")
	b.WriteString(sep)
	b.WriteString("\n")
	b.WriteString(statusLine)
	b.WriteString("\n")
	b.WriteString(controlsLine)
	b.WriteString("\n")
	b.WriteString(inputPrefix)
	b.WriteString(input.View())
	if dropdown != "" {
		b.WriteString("\n")
		b.WriteString(dropdown)
	}
	b.WriteString("\n")
	return fitViewportHeight(b.String(), h, w)
}

func (m model) renderTightViewport(width, height int) string {
	statusPrefix := statusLabelStyle.Render("Status:")
	statusText := truncateDisplay(m.statusLine(), max(1, width-lipgloss.Width(statusPrefix)-1))
	statusLine := fmt.Sprintf("%s %s", statusPrefix, statusText)
	inputPrefix := highlightStyle.Render("You> ")
	inputTextWidth := max(1, width-lipgloss.Width("You> ")-1)
	input := m.input
	input.Width = inputTextWidth
	inputLine := inputPrefix + input.View()

	switch {
	case height <= 1:
		return fitViewportHeight(inputLine, height, width)
	case height == 2:
		return fitViewportHeight(statusLine+"\n"+inputLine, height, width)
	case height == 3:
		return fitViewportHeight(strings.Join([]string{
			m.renderMissionRibbon(width),
			statusLine,
			inputLine,
		}, "\n"), height, width)
	}

	lines := []string{m.renderMissionRibbon(width)}
	sep := subtleStyle.Width(width).Render(strings.Repeat("─", width))
	reserved := 3 // separator + status + input
	available := max(0, height-len(lines)-reserved)

	if dropdown := m.renderSlashDropdown(width); dropdown != "" {
		dropdownLines := strings.Split(strings.TrimRight(dropdown, "\n"), "\n")
		if len(dropdownLines) > available {
			dropdownLines = dropdownLines[:available]
		}
		lines = append(lines, dropdownLines...)
	} else {
		contextLines := m.tightContextLines(width)
		if len(contextLines) > available {
			contextLines = contextLines[:available]
		}
		lines = append(lines, contextLines...)
	}

	lines = append(lines, sep, statusLine, inputLine)
	return fitViewportHeight(strings.Join(lines, "\n"), height, width)
}

func (m model) tightContextLines(width int) []string {
	lines := make([]string, 0, 3)
	if summary := strings.TrimSpace(m.loaderSummary()); summary != "" && m.running {
		lines = append(lines, truncateDisplay(summary, width))
	} else if summary := strings.TrimSpace(m.missionView.Summary); summary != "" {
		lines = append(lines, truncateDisplay(summary, width))
	}
	metaParts := make([]string, 0, 3)
	if feature := strings.TrimSpace(m.missionView.FeatureName); feature != "" {
		metaParts = append(metaParts, "feature "+feature)
	}
	if phase := strings.TrimSpace(m.missionView.Phase); phase != "" {
		metaParts = append(metaParts, "phase "+phase)
	}
	if agent := strings.TrimSpace(m.missionView.ActiveAgent); agent != "" {
		metaParts = append(metaParts, "agent "+agent)
	}
	if len(metaParts) > 0 {
		lines = append(lines, truncateDisplay(strings.Join(metaParts, " | "), width))
	}
	if len(lines) == 0 && len(m.timelineEntries) > 0 {
		lines = append(lines, truncateDisplay(m.timelineEntries[len(m.timelineEntries)-1].Summary, width))
	}
	return lines
}

func (m model) renderMissionRibbon(width int) string {
	state := renderStateBadge(m.stateLabel(), m.running, spinnerFrames[m.spinnerFrame%len(spinnerFrames)], m.loaderSummary())
	feature := valueOrDash(m.missionView.FeatureName)
	mode := valueOrDash(m.missionView.ExecutionMode)
	if mode == "-" && m.missionActive() {
		mode = "interactive"
	}
	phase := valueOrDash(m.missionView.Phase)
	autonomy := valueOrDash(m.missionView.AutonomyState)
	currentTask := valueOrDash(strings.Join(m.missionView.CurrentTaskIDs, ", "))
	if currentTask == "-" && len(m.missionView.CurrentTaskTitles) > 0 {
		currentTask = strings.Join(m.missionView.CurrentTaskTitles, ", ")
	}
	activeAgents := valueOrDash(strings.Join(uniqueStrings(append([]string{m.missionView.ActiveAgent}, m.missionView.ActiveAgents...)), ", "))
	pendingApprovals := "0"
	if m.approvalTray.Active {
		pendingApprovals = "1"
	}
	pendingEscalations := "0"
	if m.escalationView.Active {
		pendingEscalations = "1"
	}
	parts := []string{
		ribbonStyle.Render("◈ AUTOPILOT"),
		state,
		badgeInfoStyle.Render("📁 " + m.workspaceRel),
		badgeNeutralStyle.Render("✳ " + feature),
		badgeNeutralStyle.Render("◌ " + mode),
		badgeNeutralStyle.Render("◷ " + phase),
	}
	if autonomy != "-" {
		parts = append(parts, badgeNeutralStyle.Render("▶ "+autonomy))
	}
	parts = append(parts,
		badgeInfoStyle.Render("🤖 "+activeAgents),
		badgeNeutralStyle.Render("▣ "+currentTask),
	)
	parts = append(parts,
		badgeInfoStyle.Render("✓ "+pendingApprovals),
		badgeWarnStyle.Render("⚠ "+pendingEscalations),
	)
	if m.healthDegraded {
		parts = append(parts, badgeDangerStyle.Render("✕ degraded"))
	} else if len(m.startupHealth) > 0 {
		parts = append(parts, badgeRunStyle.Render("● healthy"))
	}
	return joinStyledParts(width, " ", parts)
}

func allocateDashboardHeights(total int, reviewActive bool) (mainHeight, reviewHeight, chatHeight int) {
	if total <= 0 {
		return 1, 1, 1
	}
	if total < 12 {
		heights := splitHeightsExact(total, []int{1, 1, 1}, []int{5, 2, 3})
		return heights[0], heights[1], heights[2]
	}
	reviewHeight = 5
	if reviewActive {
		reviewHeight = 8
	}
	chatHeight = 7
	minMain, minReview, minChat := 10, 4, 5
	mainHeight = total - reviewHeight - chatHeight
	if mainHeight < minMain {
		deficit := minMain - mainHeight
		reduce := min(deficit, max(0, reviewHeight-minReview))
		reviewHeight -= reduce
		deficit -= reduce
		reduce = min(deficit, max(0, chatHeight-minChat))
		chatHeight -= reduce
		deficit -= reduce
		mainHeight = total - reviewHeight - chatHeight
		if deficit > 0 {
			mainHeight = max(6, total/2)
			remaining := max(6, total-mainHeight)
			reviewHeight = max(4, remaining/2)
			chatHeight = remaining - reviewHeight
			if chatHeight < 4 {
				chatHeight = 4
				reviewHeight = remaining - chatHeight
			}
			mainHeight = total - reviewHeight - chatHeight
		}
	}
	return mainHeight, reviewHeight, chatHeight
}

func (m model) renderDashboardBody(width, height int) string {
	if height < 18 {
		return m.renderCompactDashboard(width, height)
	}
	switch {
	case width >= 168:
		return m.renderWideDashboard(width, height)
	case width >= 126:
		return m.renderMediumDashboard(width, height)
	default:
		return m.renderNarrowDashboard(width, height)
	}
}

func (m model) renderCompactDashboard(width, height int) string {
	heights := splitHeightsExact(height, []int{5, 5}, []int{3, 4})
	sections := []string{
		m.renderMissionPanel(width, heights[0]),
		m.renderCompactDetailPanel(width, heights[1]),
	}
	return lipgloss.JoinVertical(lipgloss.Left, sections...)
}

func (m model) renderWideDashboard(width, height int) string {
	gap := 1
	leftWidth := max(30, width*40/100)
	rightWidth := max(48, width-leftWidth-gap)
	if leftWidth+rightWidth+gap > width {
		rightWidth = width - leftWidth - gap
	}
	leftWeights := []int{2, 8}
	if strings.TrimSpace(m.missionView.Detail) != "" || len(m.missionView.CurrentTaskTitles) > 0 {
		leftWeights = []int{3, 7}
	}
	leftHeights := splitHeightsExact(height, []int{6, 8}, leftWeights)
	findingsWeight := 2
	if len(m.findingsView.Items) == 0 {
		findingsWeight = 1
	}
	rightHeights := splitHeightsExact(height, []int{7, 9, 4}, []int{2, 7, findingsWeight})
	left := lipgloss.JoinVertical(
		lipgloss.Left,
		m.renderMissionPanel(leftWidth, leftHeights[0]),
		m.renderTimelinePanel(leftWidth, leftHeights[1]),
	)
	right := lipgloss.JoinVertical(
		lipgloss.Left,
		m.renderRolesPanel(rightWidth, rightHeights[0]),
		m.renderTaskGraphPanel(rightWidth, rightHeights[1]),
		m.renderFindingsPanel(rightWidth, rightHeights[2]),
	)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, strings.Repeat(" ", gap), right)
}

func (m model) renderMediumDashboard(width, height int) string {
	gap := 1
	leftWidth := max(30, width*42/100)
	rightWidth := max(26, width-leftWidth-1)
	if leftWidth+rightWidth+gap > width {
		rightWidth = width - leftWidth - gap
	}
	leftHeights := splitHeightsExact(height, []int{6, 8}, []int{2, 7})
	findingsWeight := 2
	if len(m.findingsView.Items) == 0 {
		findingsWeight = 1
	}
	rightHeights := splitHeightsExact(height, []int{6, 8, 4}, []int{2, 7, findingsWeight})
	left := lipgloss.JoinVertical(
		lipgloss.Left,
		m.renderMissionPanel(leftWidth, leftHeights[0]),
		m.renderTimelinePanel(leftWidth, leftHeights[1]),
	)
	right := lipgloss.JoinVertical(
		lipgloss.Left,
		m.renderRolesPanel(rightWidth, rightHeights[0]),
		m.renderTaskGraphPanel(rightWidth, rightHeights[1]),
		m.renderFindingsPanel(rightWidth, rightHeights[2]),
	)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, strings.Repeat(" ", gap), right)
}

func (m model) renderNarrowDashboard(width, height int) string {
	return m.renderCompactDashboard(width, height)
}

func (m model) renderCompactDetailPanel(width, height int) string {
	switch m.focusPanel {
	case moduleTaskGraph:
		return m.renderTaskGraphPanel(width, height)
	case moduleReview:
		return m.renderFindingsPanel(width, height)
	case moduleChat:
		return m.renderTimelinePanel(width, height)
	default:
		return m.renderTimelinePanel(width, height)
	}
}

func (m model) renderMissionPanel(width, height int) string {
	progress := m.missionView.Progress
	lines := []string{
		dashboardKeyValue("Workflow", valueOrDash(m.missionView.Workflow)),
		dashboardKeyValue("Feature", valueOrDash(m.missionView.FeatureName)),
		dashboardKeyValue("Phase", valueOrDash(m.missionView.Phase)),
	}
	if m.missionView.ExecutionMode != "" {
		lines = append(lines, dashboardKeyValue("Execution", valueOrDash(m.missionView.ExecutionMode)))
	}
	if m.missionView.AutonomyState != "" {
		lines = append(lines, dashboardKeyValue("Autonomy", valueOrDash(m.missionView.AutonomyState)))
	}
	lines = append(lines,
		"",
		missionHeroLine(m.missionView.Summary, m.escalationView.Active),
	)
	if strings.TrimSpace(m.missionView.Detail) != "" {
		lines = append(lines, missionDetailStyle.Render(m.missionView.Detail))
	}
	if len(m.missionView.CurrentTaskTitles) > 0 {
		lines = append(lines, "", dashboardKeyValue("Current", strings.Join(m.missionView.CurrentTaskTitles, ", ")))
	} else if len(m.missionView.CurrentTaskIDs) > 0 {
		lines = append(lines, "", dashboardKeyValue("Current", strings.Join(m.missionView.CurrentTaskIDs, ", ")))
	}
	if m.escalationView.Active {
		lines = append(lines,
			"",
			badgeDangerStyle.Render("🚨 Escalation pending"),
		)
		if m.escalationView.TaskID != "" {
			lines = append(lines, timelineWarnStyle.Render("Task ↗ "+m.escalationView.TaskID))
		}
		if strings.TrimSpace(m.escalationView.Message) != "" {
			lines = append(lines, timelineDangerStyle.Render(m.escalationView.Message))
		}
	}
	lines = append(lines, "",
		renderMissionProgressBar(progress, max(12, width-14)),
		renderMissionProgressStats(progress),
	)
	if m.escalationView.Active {
		lines = append(lines, badgeDangerStyle.Render("🚨 Escalation pending"))
	}
	meta := "mission snapshot"
	if m.escalationView.Active && !m.escalationView.CreatedAt.IsZero() {
		meta = "escalated " + m.escalationView.CreatedAt.Format("15:04:05")
	} else if !m.missionView.UpdatedAt.IsZero() {
		meta = "updated " + m.missionView.UpdatedAt.Format("15:04:05")
	}
	return renderDashboardSection("Mission", meta, lines, height, width, m.missionScroll, m.focusPanel == moduleMission, false)
}

func (m model) renderTimelinePanel(width, height int) string {
	lines := make([]string, 0, len(m.timelineEntries)*2)
	contentWidth := width - 8
	if contentWidth < 1 {
		contentWidth = 1
	}
	for _, entry := range m.timelineEntries {
		timestamp := timelineTimeStyle.Render(entry.At.Format("15:04:05"))
		prefix := timelineGlyph(entry)
		if entry.SubEvent {
			prefix = "  " + prefix
		}
		leader := fmt.Sprintf("%s %s ", timestamp, prefix)
		agentID := strings.TrimSpace(entry.AgentID)
		if agentID != "" {
			leader += renderTimelineAgent(agentID, entry.SubEvent) + " "
		}
		continuationIndent := strings.Repeat(" ", ansi.StringWidth(leader))
		summaryLine := formatTimelineSummaryLine(entry, leader)
		lines = appendWrappedDisplayLine(lines, summaryLine, contentWidth, continuationIndent)
		if strings.TrimSpace(entry.Detail) != "" {
			lines = appendWrappedDisplayLine(lines, formatTimelineDetailLine(entry, continuationIndent), contentWidth, continuationIndent)
		}
	}
	if len(lines) == 0 {
		lines = []string{subtleStyle.Render("No mission events yet.")}
	}
	meta := fmt.Sprintf("events=%d", len(m.timelineEntries))
	return renderDashboardSection("Timeline", meta, lines, height, width, m.timelineScroll, m.focusPanel == moduleTimeline, false)
}

func colorizeTimelineLine(level, line string) string {
	switch level {
	case "run", "verify":
		return timelineRunStyle.Render(line)
	case "warn", "review", "security":
		return timelineWarnStyle.Render(line)
	case "danger":
		return timelineDangerStyle.Render(line)
	default:
		return timelineInfoStyle.Render(line)
	}
}

func timelineGlyph(entry TimelineEntry) string {
	switch entry.Level {
	case "run", "verify":
		if entry.SubEvent {
			return "↳"
		}
		return "▶"
	case "warn", "review", "security":
		if entry.SubEvent {
			return "↳"
		}
		return "▲"
	case "danger":
		if entry.SubEvent {
			return "↳"
		}
		return "✕"
	default:
		if entry.SubEvent {
			return "↳"
		}
		return "•"
	}
}

func renderTimelineAgent(agentID string, subEvent bool) string {
	label := "[" + compactRoleName(agentID) + "]"
	if subEvent {
		return roleIdleStyle.Render(label)
	}
	return roleActiveStyle.Render(label)
}

func formatTimelineSummaryLine(entry TimelineEntry, leader string) string {
	line := leader + entry.Summary
	colored := colorizeTimelineLine(entry.Level, line)
	if entry.SubEvent {
		return subtleStyle.Render(colored)
	}
	return colored
}

func formatTimelineDetailLine(entry TimelineEntry, indent string) string {
	detail := indent + "↳ " + entry.Detail
	if entry.SubEvent {
		return subtleStyle.Render(detail)
	}
	if entry.Level == "danger" {
		return timelineDangerStyle.Render(detail)
	}
	return missionDetailStyle.Render(detail)
}

func (m model) renderTaskGraphPanel(width, height int) string {
	if len(m.taskGraphView.Rows) == 0 {
		lines := []string{
			"Waiting for tasks.md so the execution graph can be built.",
			fmt.Sprintf("Now: %s", valueOrDash(m.missionView.Phase)),
		}
		if m.missionActive() {
			lines = append(lines,
				"Next: requirements -> design -> tasks -> execution",
				fallbackText(m.missionView.Summary, "The orchestrator is preparing the plan."),
			)
		}
		return renderDashboardSection("Task Graph", "phase roadmap", lines, height, width, m.taskGraphScroll, m.focusPanel == moduleTaskGraph, false)
	}
	current := taskCurrentSet(m.taskGraphView.CurrentIDs)
	lines := m.buildTaskGraphLines(width, height, current, m.focusPanel == moduleTaskGraph)
	if len(lines) == 0 {
		lines = []string{"No task graph loaded yet."}
	}
	progress := m.taskGraphView.Progress
	meta := fmt.Sprintf("done=%d/%d active=%d verify=%d blocked=%d", progress.Done, progress.Total, progress.InProgress+progress.Repairing, progress.Verifying, progress.Blocked)
	return renderDashboardSection("Task Graph", meta, lines, height, width, m.taskGraphScroll, m.focusPanel == moduleTaskGraph, false)
}

func (m model) buildTaskGraphLines(width, height int, current map[string]struct{}, expanded bool) []string {
	activeRows := make([]TaskRowView, 0, len(m.taskGraphView.Rows))
	blockedRows := make([]TaskRowView, 0, len(m.taskGraphView.Rows))
	queueRows := make([]TaskRowView, 0, len(m.taskGraphView.Rows))
	doneCount := 0
	for _, row := range m.taskGraphView.Rows {
		switch {
		case isCurrentTaskRow(row, current):
			activeRows = append(activeRows, row)
		case strings.EqualFold(strings.TrimSpace(row.Status), "blocked"):
			blockedRows = append(blockedRows, row)
		case strings.EqualFold(strings.TrimSpace(row.Status), "done"):
			doneCount++
		default:
			queueRows = append(queueRows, row)
		}
	}

	lines := make([]string, 0, 16)
	if summary := compactDashboardText(fallbackText(m.missionView.Summary, "Task plan ready."), max(28, width-12)); summary != "" {
		lines = append(lines, moduleKeyStyle.Render("Focus:")+" "+summary)
	}

	contentHeight := max(4, height-dashboardSectionChrome)
	if expanded {
		lines = appendTaskGraphSection(lines, "Working now", activeRows, len(activeRows), width, current, true)
		lines = appendTaskGraphSection(lines, "Blocked", blockedRows, len(blockedRows), width, current, true)
		lines = appendTaskGraphSection(lines, "Next up", queueRows, len(queueRows), width, current, false)
	} else {
		lineBudget := clamp(contentHeight, 6, 9)
		remaining := max(0, lineBudget-len(lines))
		activeLimit := sectionRowCapacity(remaining, len(activeRows))
		lines = appendTaskGraphSection(lines, "Working now", activeRows, activeLimit, width, current, false)
		remaining = max(0, lineBudget-len(lines))
		blockedLimit := sectionRowCapacity(remaining, len(blockedRows))
		lines = appendTaskGraphSection(lines, "Blocked", blockedRows, blockedLimit, width, current, false)
		remaining = max(0, lineBudget-len(lines))
		reserve := 0
		if len(queueRows) > 0 {
			reserve++
		}
		if doneCount > 0 {
			reserve++
		}
		queueLimit := sectionRowCapacity(max(0, remaining-reserve), len(queueRows))
		if queueLimit == 0 && len(queueRows) > 0 && remaining-reserve >= 2 {
			queueLimit = 1
		}
		lines = appendTaskGraphSection(lines, "Next up", queueRows, queueLimit, width, current, false)
		if hidden := len(queueRows) - queueLimit; hidden > 0 && len(lines) < lineBudget {
			lines = append(lines, subtleStyle.Render(fmt.Sprintf("+%d more queued", hidden)))
		}
	}

	if doneCount > 0 {
		lines = append(lines, moduleKeyStyle.Render("Completed")+" "+subtleStyle.Render(fmt.Sprintf("%d done", doneCount)))
	}
	if len(activeRows) == 0 && len(blockedRows) == 0 && len(queueRows) == 0 && doneCount == 0 {
		lines = append(lines, "No task graph loaded yet.")
	}
	return lines
}

func appendTaskGraphSection(lines []string, heading string, rows []TaskRowView, limit, width int, current map[string]struct{}, showReopen bool) []string {
	if len(rows) == 0 || limit <= 0 {
		return lines
	}
	lines = append(lines, sectionHeading(heading))
	for idx, row := range rows {
		if idx >= limit {
			break
		}
		lines = append(lines, formatTaskGraphRow(row, current, width))
		if showReopen && strings.TrimSpace(row.ReopenReason) != "" {
			lines = append(lines, "  reopen: "+truncateDisplay(row.ReopenReason, max(18, width-14)))
		}
	}
	return lines
}

func formatTaskGraphRow(row TaskRowView, current map[string]struct{}, width int) string {
	marker := taskMarker(row, current)
	status := compactTaskStatus(row.Status)
	title := row.Title
	if title == "" {
		title = row.ID
	}
	tags := []string{}
	if role := compactRoleName(row.AssignedRole); role != "" && role != "unassigned" {
		tags = append(tags, role)
	}
	if scope := compactScopeSummary(row.WriteScope); scope != "" && !strings.EqualFold(strings.TrimSpace(row.Status), "done") {
		tags = append(tags, scope)
	}
	if row.Verification > 0 {
		tags = append(tags, fmt.Sprintf("c%d", row.Verification))
	}
	if row.Retries > 0 {
		tags = append(tags, fmt.Sprintf("r%d", row.Retries))
	}
	if row.SecurityCheck {
		tags = append(tags, "sec")
	}
	suffix := ""
	if len(tags) > 0 {
		suffix = " [" + strings.Join(tags, " ") + "]"
	}
	prefix := fmt.Sprintf("%s %-5s %-7s ", marker, valueOrDash(row.Number), status)
	title = truncateDisplay(title, max(12, width-lipgloss.Width(prefix)-lipgloss.Width(suffix)-8))
	line := prefix + title + suffix
	switch strings.ToLower(strings.TrimSpace(row.Status)) {
	case "done":
		return subtleStyle.Render(line)
	case "blocked":
		return timelineDangerStyle.Render(line)
	case "verifying":
		return timelineWarnStyle.Render(line)
	case "repairing", "in_progress":
		return timelineRunStyle.Render(line)
	default:
		return line
	}
}

func isCurrentTaskRow(row TaskRowView, current map[string]struct{}) bool {
	if _, ok := current[row.ID]; ok {
		return true
	}
	if _, ok := current[row.Number]; ok {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(row.Status)) {
	case "in_progress", "verifying", "repairing":
		return true
	default:
		return false
	}
}

func sectionRowCapacity(remaining int, rowCount int) int {
	if remaining < 2 || rowCount == 0 {
		return 0
	}
	return min(rowCount, remaining-1)
}

func (m model) renderRolesPanel(width, height int) string {
	cards := sortedRoleCards(m.roleCards, m.roleOrder)
	lines := make([]string, 0, len(cards)+2)
	activeCount := 0
	contentWidth := clamp(width-8, 20, 240)
	nameWidth := 9
	statusWidth := 4
	for _, card := range cards {
		nameWidth = max(nameWidth, ansi.StringWidth(compactRoleName(card.ID)))
		statusWidth = max(statusWidth, ansi.StringWidth(compactRoleStatus(card.Status, card.Active)))
	}
	nameWidth = clamp(nameWidth, 9, min(18, max(11, contentWidth/4)))
	statusWidth = clamp(statusWidth, 4, 8)
	modelAgentID := strings.TrimSpace(m.activeModelAgentID())
	modelLabel := strings.TrimSpace(m.activeModelLabel())
	for _, card := range cards {
		status := compactRoleStatus(card.Status, card.Active)
		prefix := "-"
		if card.Active {
			prefix = ">"
			activeCount++
		}
		summary := idleRoleSummary
		if card.Active {
			baseWidth := 7 + nameWidth + statusWidth
			if card.ID == modelAgentID && modelLabel != "" {
				baseWidth += ansi.StringWidth(modelLabel) + 3
			}
			summary = compactDashboardText(fallbackText(card.Summary, idleRoleSummary), max(12, contentWidth-baseWidth))
		}
		line := fmt.Sprintf(
			"%s %s %s %s",
			prefix,
			padDisplayRight(truncateDisplay(compactRoleName(card.ID), nameWidth), nameWidth),
			roleIcon(card.ID),
			padDisplayRight(status, statusWidth),
		)
		if card.ID == modelAgentID && modelLabel != "" {
			line += " ⌘ " + modelLabel
		}
		if summary != "" {
			line += "  " + summary
		}
		if card.Active {
			lines = append(lines, roleActiveStyle.Render(line))
		} else {
			lines = append(lines, roleIdleStyle.Render(line))
		}
	}
	if len(lines) == 0 {
		lines = []string{subtleStyle.Render("No swarm role data yet.")}
	}
	meta := fmt.Sprintf("roles=%d active=%d", len(cards), activeCount)
	return renderDashboardSection("Swarm", meta, lines, height, width, 0, false, false)
}

func (m model) activeModelLabel() string {
	if strings.TrimSpace(m.modelProvider) == "" || strings.TrimSpace(m.modelName) == "" {
		return ""
	}
	return m.modelProvider + "/" + m.modelName
}

func (m model) activeModelAgentID() string {
	if agent := strings.TrimSpace(m.currentRunAgent); agent != "" {
		return agent
	}
	return strings.TrimSpace(m.headerAgentLabel())
}

func (m model) renderFindingsPanel(width, height int) string {
	lines := make([]string, 0, len(m.findingsView.Items)*2)
	for _, finding := range m.findingsView.Items {
		head := findingsSeverityBadge(finding.Severity) + " " + roleIcon(finding.Role) + " " + valueOrDash(strings.TrimSpace(finding.Role))
		lines = append(lines, head)
		lines = append(lines, "  "+timelineInfoStyle.Render(finding.Summary))
	}
	if len(lines) == 0 {
		lines = []string{
			subtleStyle.Render("No open findings."),
			subtleStyle.Render("Reviewer and security findings appear during verification and final review."),
		}
	}
	meta := fmt.Sprintf("findings=%d", len(m.findingsView.Items))
	return renderDashboardSection("Findings", meta, lines, height, width, 0, false, false)
}

func (m model) renderReviewTray(width, height int) string {
	lines := []string{
		"No approvals pending.",
		"Patch and sensitive command confirmations appear here.",
	}
	meta := "review tray"
	diffMode := false
	if m.approvalTray.Active {
		lines = make([]string, 0, len(m.approvalTray.Lines)+4)
		lines = append(lines, fallbackText(m.approvalTray.Summary, "Approval pending"))
		if strings.TrimSpace(m.approvalTray.Detail) != "" {
			lines = append(lines, m.approvalTray.Detail)
		}
		if len(m.approvalTray.Lines) > 0 {
			lines = append(lines, "")
			lines = append(lines, m.approvalTray.Lines...)
		}
		if strings.TrimSpace(m.approvalTray.Prompt) != "" {
			lines = append(lines, "", m.approvalTray.Prompt)
		}
		meta = valueOrDash(m.approvalTray.Kind)
		diffMode = m.approvalTray.Kind == "patch"
	}
	return renderDashboardSection("Review Tray", meta, lines, height, width, m.reviewScroll, m.focusPanel == moduleReview, diffMode)
}

func (m model) renderChatTray(width, height int) string {
	lines := make([]string, 0, len(m.messages))
	for _, msg := range m.messages {
		prefix := "Info"
		switch msg.Role {
		case "user":
			prefix = "You>"
		case "assistant":
			if msg.AgentID != "" {
				prefix = "AI(" + msg.AgentID + ")>"
			} else {
				prefix = "AI>"
			}
		}
		lines = append(lines, prefix+": "+msg.Content)
	}
	if len(lines) == 0 {
		lines = []string{"No chat yet."}
	}
	meta := "secondary transcript"
	if m.running {
		meta = "live transcript"
	}
	return renderDashboardSection("Chat", meta, lines, height, width, m.chatScroll, m.focusPanel == moduleChat, false)
}

func renderDashboardSection(title, meta string, lines []string, height, width, scroll int, focused bool, colorizeDiff bool) string {
	if height < dashboardSectionChrome+1 {
		height = dashboardSectionChrome + 1
	}
	contentHeight := max(1, height-dashboardSectionChrome)
	contentWidth := clamp(width-8, 20, 240)
	scaled := make([]string, 0, len(lines)*2)
	for _, line := range lines {
		scaled = appendWrappedParagraph(scaled, line, contentWidth)
	}
	if len(scaled) == 0 {
		scaled = []string{""}
	}
	viewLines, appliedScroll, maxScroll := sliceWithScroll(scaled, contentHeight, scroll)
	if strings.TrimSpace(meta) == "" {
		meta = fmt.Sprintf("lines=%d", len(scaled))
	} else if maxScroll > 0 {
		meta = fmt.Sprintf("%s  scroll=%d/%d", meta, appliedScroll, maxScroll)
	}
	var b strings.Builder
	b.WriteString(sectionTitle(title, focused))
	b.WriteString(" ")
	b.WriteString(panelMetaStyle.Render(meta))
	b.WriteString("\n")
	for i := 0; i < contentHeight; i++ {
		if i < len(viewLines) {
			raw := truncate(viewLines[i], contentWidth)
			if colorizeDiff {
				b.WriteString(colorizeDiffLine(raw))
			} else {
				b.WriteString(raw)
			}
		} else {
			b.WriteString(" ")
		}
		b.WriteString("\n")
	}
	style := panelStyle
	if focused {
		style = focusedPanelStyle
	}
	return style.Width(width).Render(strings.TrimRight(b.String(), "\n"))
}

func sectionTitle(title string, focused bool) string {
	label := dashboardSectionLabel(title)
	if focused {
		label = "▶ " + label
	}
	return titleStyle.Render(label)
}

func dashboardSectionLabel(title string) string {
	switch title {
	case "Mission":
		return "🛰 Mission"
	case "Timeline":
		return "🕘 Timeline"
	case "Task Graph":
		return "🗺 Task Graph"
	case "Swarm":
		return "🤖 Swarm"
	case "Findings":
		return "🔎 Findings"
	case "Review Tray":
		return "📝 Review Tray"
	case "Chat":
		return "💬 Chat"
	default:
		return title
	}
}

func dashboardKeyValue(label, value string) string {
	return moduleKeyStyle.Render(label) + " " + value
}

func sectionHeading(label string) string {
	switch label {
	case "Working now":
		return timelineRunStyle.Render("▶ Working now:")
	case "Blocked":
		return timelineDangerStyle.Render("⚠ Blocked:")
	case "Next up":
		return moduleKeyStyle.Render("◌ Next up:")
	default:
		return moduleKeyStyle.Render(label)
	}
}

func roleIcon(role string) string {
	switch strings.TrimSpace(role) {
	case "orchestrator":
		return "🧭"
	case "architect":
		return "📐"
	case "editor":
		return "✎"
	case "reviewer":
		return "🔍"
	case "security_analyst":
		return "🛡"
	case "tester":
		return "🧪"
	default:
		return "•"
	}
}

func findingsSeverityBadge(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "high":
		return findingsHighStyle.Render("HIGH")
	case "medium":
		return findingsMediumStyle.Render("MED")
	case "low":
		return findingsLowStyle.Render("LOW")
	default:
		return badgeNeutralStyle.Render("INFO")
	}
}

func missionHeroLine(summary string, escalated bool) string {
	summary = fallbackText(summary, "Mission idle.")
	if escalated {
		return badgeDangerStyle.Render("🚨 Escalation pending")
	}
	icon := "✦"
	if strings.Contains(strings.ToLower(summary), "verify") {
		icon = "🧪"
	} else if strings.Contains(strings.ToLower(summary), "repair") {
		icon = "↺"
	} else if strings.Contains(strings.ToLower(summary), "task") || strings.Contains(strings.ToLower(summary), "implement") {
		icon = "⚙"
	}
	return missionHeroStyle.Render(icon + " " + summary)
}

func renderMissionProgressBar(progress runtime.MissionProgress, width int) string {
	total := progress.Total
	if total <= 0 {
		total = max(1, progress.Done+progress.InProgress+progress.Verifying+progress.Repairing+progress.Blocked+progress.Pending)
	}
	width = clamp(width, 12, 28)
	done := width * progress.Done / total
	active := width * (progress.InProgress + progress.Verifying + progress.Repairing) / total
	blocked := width * progress.Blocked / total
	if done > width {
		done = width
	}
	if done+active > width {
		active = max(0, width-done)
	}
	if done+active+blocked > width {
		blocked = max(0, width-done-active)
	}
	pending := max(0, width-done-active-blocked)
	return moduleKeyStyle.Render("Progress") + " " +
		progressDoneStyle.Render(strings.Repeat("■", done)) +
		progressActiveStyle.Render(strings.Repeat("■", active)) +
		progressBlockedStyle.Render(strings.Repeat("■", blocked)) +
		progressPendingStyle.Render(strings.Repeat("·", pending))
}

func renderMissionProgressStats(progress runtime.MissionProgress) string {
	total := progress.Total
	if total <= 0 {
		total = progress.Done + progress.InProgress + progress.Verifying + progress.Repairing + progress.Blocked + progress.Pending
	}
	return strings.Join([]string{
		progressDoneStyle.Render(fmt.Sprintf("✓ %d/%d done", progress.Done, max(1, total))),
		progressActiveStyle.Render(fmt.Sprintf("▶ %d active", progress.InProgress+progress.Verifying+progress.Repairing)),
		progressBlockedStyle.Render(fmt.Sprintf("⚠ %d blocked", progress.Blocked)),
		progressPendingStyle.Render(fmt.Sprintf("◌ %d pending", progress.Pending)),
	}, "   ")
}

func compactTaskStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "completed":
		return "done"
	case "in_progress", "running", "active":
		return "doing"
	case "verifying", "verify":
		return "verify"
	case "repairing", "repair":
		return "repair"
	case "blocked":
		return "block"
	case "pending", "not_started", "":
		return "todo"
	default:
		return truncateDisplay(status, 7)
	}
}

func taskMarker(row TaskRowView, current map[string]struct{}) string {
	if _, ok := current[row.ID]; ok {
		return ">"
	}
	if _, ok := current[row.Number]; ok {
		return ">"
	}
	switch strings.ToLower(strings.TrimSpace(row.Status)) {
	case "done", "completed":
		return "x"
	case "blocked":
		return "!"
	default:
		return "-"
	}
}

func compactScopeSummary(scope []string) string {
	if len(scope) == 0 {
		return ""
	}
	first := strings.Trim(strings.TrimSpace(scope[0]), "/")
	if idx := strings.LastIndex(first, "/"); idx >= 0 {
		first = first[idx+1:]
	}
	if first == "" {
		first = "workspace"
	}
	if len(scope) == 1 {
		return "scope:" + first
	}
	return fmt.Sprintf("scope:%s +%d", first, len(scope)-1)
}

func compactRoleName(role string) string {
	switch strings.TrimSpace(role) {
	case "":
		return "unassigned"
	case "security_analyst":
		return "security"
	default:
		return strings.ReplaceAll(strings.TrimSpace(role), "_", " ")
	}
}

func compactRoleStatus(status string, active bool) string {
	if !active {
		return "idle"
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "verify":
		return "verify"
	case "review":
		return "review"
	case "security":
		return "secure"
	case "danger":
		return "alert"
	case "warn":
		return "watch"
	case "run":
		return "run"
	case "active", "info", "":
		return "active"
	default:
		return truncateDisplay(status, 8)
	}
}

func splitHeightsExact(total int, mins []int, weights []int) []int {
	out := append([]int(nil), mins...)
	if len(out) == 0 {
		return nil
	}
	if len(weights) != len(out) {
		weights = make([]int, len(out))
		for i := range weights {
			weights[i] = 1
		}
	}
	minTotal := 0
	for _, v := range out {
		minTotal += v
	}
	if total <= minTotal {
		for i := range out {
			out[i] = 1
		}
		remaining := total - len(out)
		for i := 0; remaining > 0; i = (i + 1) % len(out) {
			out[i]++
			remaining--
		}
		return out
	}
	extra := total - minTotal
	weightTotal := 0
	for _, weight := range weights {
		if weight <= 0 {
			weight = 1
		}
		weightTotal += weight
	}
	used := 0
	for i := range out {
		weight := weights[i]
		if weight <= 0 {
			weight = 1
		}
		share := extra * weight / weightTotal
		out[i] += share
		used += share
	}
	remaining := extra - used
	for i := 0; remaining > 0; i = (i + 1) % len(out) {
		out[i]++
		remaining--
	}
	return out
}

func uniqueStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]struct{}{}
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func missionAgeLabel(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	age := time.Since(at).Round(time.Second)
	if age < 0 {
		age = 0
	}
	return age.String()
}

func truncateDisplay(s string, width int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	if width <= 3 {
		runes := []rune(s)
		if len(runes) > width {
			runes = runes[:width]
		}
		return string(runes)
	}
	limit := width - 3
	var b strings.Builder
	for _, r := range s {
		next := b.String() + string(r)
		if lipgloss.Width(next) > limit {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimRight(b.String(), " ") + "..."
}

func padDisplayRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	displayWidth := ansi.StringWidth(s)
	if displayWidth >= width {
		return s
	}
	return s + strings.Repeat(" ", width-displayWidth)
}

func fitViewportHeight(rendered string, height, width int) string {
	if height <= 0 {
		return rendered
	}
	rendered = strings.TrimRight(rendered, "\n")
	lines := strings.Split(rendered, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		lines[i] = fitViewportLine(lines[i], width)
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", max(0, width)))
	}
	return strings.Join(lines, "\n")
}

func fitViewportLine(line string, width int) string {
	if width <= 0 {
		return ""
	}
	lineWidth := ansi.StringWidth(line)
	if lineWidth > width {
		line = ansi.Truncate(line, width, "")
		lineWidth = ansi.StringWidth(line)
	}
	if lineWidth >= width {
		return line
	}
	return line + strings.Repeat(" ", width-lineWidth)
}

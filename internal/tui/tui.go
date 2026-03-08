package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"autopilot/internal/logging"
	"autopilot/internal/models"
	"autopilot/internal/runtime"
	"autopilot/internal/specflow"
	"autopilot/internal/tools"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Options configures the TUI behavior.
type Options struct {
	MaxLogLines      int
	ShowRawEnvelopes bool
	DefaultAgentID   string
	AgentIDs         []string
	StartupHealth    []string
	HealthDegraded   bool
	Logger           *logging.Logger
	SpecController   *specflow.Controller
}

// CommandDef describes one slash command visible in the inline dropdown.
type CommandDef struct {
	Name        string
	Args        string
	Description string
	Example     string
}

// ParsedCommand is the parsed representation of a slash command input.
type ParsedCommand struct {
	Name      string
	Args      string
	IsCommand bool
}

type chatMessage struct {
	Role    string
	AgentID string
	Content string
}

type sessionTreeNode struct {
	ID         int
	AgentID    string
	Depth      int
	ParentID   int
	StartedAt  time.Time
	CalledBy   string
	CalledByID string
}

type toolSpan struct {
	Key       string
	ID        string
	Name      string
	AgentID   string
	Depth     int
	ParentKey string
	StartedAt time.Time
	EndedAt   time.Time
	Status    string
	ErrorMsg  string
}

type tickMsg time.Time

type runtimeEventMsg struct{ event runtime.Event }
type sessionDoneMsg struct{}

type model struct {
	rt                 *runtime.Runtime
	opts               Options
	input              textinput.Model
	messages           []chatMessage
	history            []models.Message
	toolLines          []string
	diffLines          []string
	timelineEntries    []TimelineEntry
	status             string
	events             <-chan runtime.Event
	cancel             context.CancelFunc
	patchDecisions     chan runtime.PatchDecision
	toolApprovals      chan runtime.ToolApproval
	pendingConfirmID   string
	pendingConfirmTool string
	width              int
	height             int

	running         bool
	spinnerFrame    int
	runStartedAt    time.Time
	loaderHint      string
	activeAgent     string
	currentRunAgent string
	rawStream       string
	streamMsgIdx    int
	lastFinal       string
	pendingUser     string
	focusPanel      int
	chatScroll      int
	toolsScroll     int
	diffScroll      int
	lastToolRaw     string
	lastToolCount   int
	submitted       int
	modelProvider   string
	modelName       string
	modelStep       int
	outputTokens    int
	totalTokens     int

	workspaceRel         string
	startupHealth        []string
	healthDegraded       bool
	workspaceAutoApprove map[string]bool

	agentDepth            map[string]int
	nextSessionNodeID     int
	sessionTreeNodes      []sessionTreeNode
	sessionNodeByDepth    map[int]int
	nextToolSpanSeq       int
	toolSpans             map[string]*toolSpan
	toolSpanOrder         []string
	openToolStackByAgent  map[string][]string
	openToolByAgentCallID map[string][]string
	delegateParentByDepth map[int]string
	activeSessionsByAgent map[string]int

	slashOpen          bool
	slashQuery         string
	slashSelected      int
	slashMatches       []CommandDef
	slashError         string
	agentIDs           []string
	specCtl            *specflow.Controller
	specState          specflow.State
	lastSpecGateNotice string
	missionView        MissionSnapshotView
	taskGraphView      TaskGraphView
	approvalTray       ApprovalTrayState
	findingsView       FindingsView
	escalationView     EscalationView
	roleCards          map[string]RoleCardState
	roleOrder          []string
	missionScroll      int
	timelineScroll     int
	taskGraphScroll    int
	reviewScroll       int
}

var spinnerFrames = []string{".  ", ".. ", "...", " ..", "  ."}

const spinnerTick = 120 * time.Millisecond
const maxHistoryMessages = 64

var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#F8FAFC"})
	subtleStyle = lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "#475569", Dark: "#8FA1BA"})
	badgeNeutralStyle = lipgloss.NewStyle().
				Bold(true).
				Padding(0, 1).
				Foreground(lipgloss.AdaptiveColor{Light: "#122033", Dark: "#E2E8F0"}).
				Background(lipgloss.AdaptiveColor{Light: "#E2E8F0", Dark: "#243244"})
	badgeRunStyle = lipgloss.NewStyle().
			Bold(true).
			Padding(0, 1).
			Foreground(lipgloss.AdaptiveColor{Light: "#052E16", Dark: "#062A1C"}).
			Background(lipgloss.AdaptiveColor{Light: "#86EFAC", Dark: "#6EE7B7"})
	badgeWarnStyle = lipgloss.NewStyle().
			Bold(true).
			Padding(0, 1).
			Foreground(lipgloss.AdaptiveColor{Light: "#7C2D12", Dark: "#5F2A0A"}).
			Background(lipgloss.AdaptiveColor{Light: "#FDBA74", Dark: "#FBBF24"})
	badgeDangerStyle = lipgloss.NewStyle().
				Bold(true).
				Padding(0, 1).
				Foreground(lipgloss.AdaptiveColor{Light: "#7F1D1D", Dark: "#4C0519"}).
				Background(lipgloss.AdaptiveColor{Light: "#FCA5A5", Dark: "#FB7185"})
	badgeInfoStyle = lipgloss.NewStyle().
			Bold(true).
			Padding(0, 1).
			Foreground(lipgloss.AdaptiveColor{Light: "#1E3A8A", Dark: "#082F49"}).
			Background(lipgloss.AdaptiveColor{Light: "#BFDBFE", Dark: "#7DD3FC"})
	statusLabelStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.AdaptiveColor{Light: "#1D4ED8", Dark: "#7DD3FC"})
	panelStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#334155"}).
			Background(lipgloss.AdaptiveColor{Light: "#F8FAFC", Dark: "#0F172A"}).
			Padding(0, 1)
	focusedPanelStyle = panelStyle.
				BorderForeground(lipgloss.AdaptiveColor{Light: "#0EA5E9", Dark: "#38BDF8"}).
				Background(lipgloss.AdaptiveColor{Light: "#EFF6FF", Dark: "#111C2D"})
	headerStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.AdaptiveColor{Light: "#0B1324", Dark: "#E2E8F0"})
	panelMetaStyle = lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "#64748B", Dark: "#94A3B8"})
	highlightStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.AdaptiveColor{Light: "#0EA5E9", Dark: "#7DD3FC"})
	diffAddedStyle = lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "#166534", Dark: "#4ADE80"})
	diffRemovedStyle = lipgloss.NewStyle().
				Foreground(lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"})
	diffHunkStyle = lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "#1D4ED8", Dark: "#93C5FD"})
	diffFileStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#E2E8F0"})
	dropdownStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.AdaptiveColor{Light: "#94A3B8", Dark: "#475569"}).
			Background(lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#0F172A"}).
			Padding(0, 1)
	dropdownSelectedStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#E2E8F0"}).
				Background(lipgloss.AdaptiveColor{Light: "#DBEAFE", Dark: "#1D4ED8"})
)

// Run starts Bubble Tea TUI.
func Run(rt *runtime.Runtime, opts Options) error {
	if opts.MaxLogLines <= 0 {
		opts.MaxLogLines = 1200
	}
	if opts.DefaultAgentID == "" {
		opts.DefaultAgentID = "orchestrator"
	}
	opts.AgentIDs = normalizeAgentIDs(opts.AgentIDs, opts.DefaultAgentID)

	ti := textinput.New()
	ti.Placeholder = "Ask the agent..."
	ti.Focus()
	ti.CharLimit = 0

	m := model{
		rt:    rt,
		opts:  opts,
		input: ti,
		messages: []chatMessage{
			{Role: "system", Content: "Ready. Press Enter to send."},
		},
		history:               make([]models.Message, 0, maxHistoryMessages),
		toolLines:             []string{"No tool activity yet."},
		diffLines:             []string{"No diff preview."},
		status:                "Idle",
		patchDecisions:        make(chan runtime.PatchDecision, 8),
		toolApprovals:         make(chan runtime.ToolApproval, 8),
		activeAgent:           opts.DefaultAgentID,
		streamMsgIdx:          -1,
		workspaceRel:          ".",
		startupHealth:         normalizeHealthLines(opts.StartupHealth),
		healthDegraded:        opts.HealthDegraded,
		workspaceAutoApprove:  make(map[string]bool),
		agentDepth:            make(map[string]int),
		sessionNodeByDepth:    make(map[int]int),
		toolSpans:             make(map[string]*toolSpan),
		openToolStackByAgent:  make(map[string][]string),
		openToolByAgentCallID: make(map[string][]string),
		delegateParentByDepth: make(map[int]string),
		activeSessionsByAgent: make(map[string]int),
		slashMatches:          commandCatalog(),
		agentIDs:              opts.AgentIDs,
		specCtl:               opts.SpecController,
	}
	m.initDashboardState()
	m.refreshSpecState()
	m.hydrateMissionDashboard()
	m.applyStartupHealth()
	m.syncSpecGateNotice()

	if opts.Logger != nil {
		opts.Logger.Infow(
			"tui_start",
			logging.F("component", "tui"),
			logging.F("app", "autopilot"),
			logging.F("default_agent", opts.DefaultAgentID),
		)
	}

	p := tea.NewProgram(m, tea.WithInput(os.Stdin), tea.WithOutput(os.Stdout), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		if opts.Logger != nil {
			opts.Logger.Errorw("tui_error", logging.F("component", "tui"), logging.F("err", err))
		}
		return fmt.Errorf("run tui: %w", err)
	}
	if opts.Logger != nil {
		opts.Logger.Infow("tui_stop", logging.F("component", "tui"))
	}
	return nil
}

func (m model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, tickCmd())
}

func tickCmd() tea.Cmd {
	return tea.Tick(spinnerTick, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		if m.running {
			m.spinnerFrame = (m.spinnerFrame + 1) % len(spinnerFrames)
		}
		return m, tickCmd()

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		inputWidth := msg.Width - lipgloss.Width("You> ") - 2
		if inputWidth < 8 {
			inputWidth = 8
		}
		m.input.Width = inputWidth
		return m, nil

	case tea.KeyMsg:
		keyStr := strings.ToLower(strings.TrimSpace(msg.String()))
		if m.pendingConfirmID != "" {
			toolName := m.pendingConfirmTool
			if toolName == "" {
				toolName = "change"
			}
			if keyStr == "y" {
				if toolName == "apply_patch" {
					m.patchDecisions <- runtime.PatchDecision{ID: m.pendingConfirmID, Approve: true}
				} else {
					m.toolApprovals <- runtime.ToolApproval{ID: m.pendingConfirmID, Tool: toolName, Approve: true}
				}
				m.appendTool(fmt.Sprintf("[%s:%s] approved", toolName, m.pendingConfirmID))
				m.pendingConfirmID = ""
				m.pendingConfirmTool = ""
				m.syncApprovalTray()
				m.input.SetValue("")
				m.input.Placeholder = "Ask the agent..."
				m.status = "Confirmation approved"
				return m, nil
			}
			if keyStr == "n" {
				if toolName == "apply_patch" {
					m.patchDecisions <- runtime.PatchDecision{ID: m.pendingConfirmID, Approve: false}
				} else {
					m.toolApprovals <- runtime.ToolApproval{ID: m.pendingConfirmID, Tool: toolName, Approve: false}
				}
				m.appendTool(fmt.Sprintf("[%s:%s] rejected", toolName, m.pendingConfirmID))
				m.pendingConfirmID = ""
				m.pendingConfirmTool = ""
				m.syncApprovalTray()
				m.input.SetValue("")
				m.input.Placeholder = "Ask the agent..."
				m.status = "Confirmation rejected"
				return m, nil
			}
		}
		if m.pendingConfirmID == "" && (keyStr == "y" || keyStr == "n") && m.specCtl != nil {
			m.refreshSpecState()
			if m.specInteractiveGatesEnabled() && (m.specState.AwaitingApproval || m.specState.AwaitingStartConfirmation) {
				if m.running {
					return m, nil
				}
				if keyStr == "y" {
					return m, m.approveSpecGate()
				}
				if err := m.specCtl.Reject(m.workspaceRel); err != nil {
					msg := "Error: " + err.Error()
					m.appendChatMessage(chatMessage{Role: "system", Content: msg})
					m.status = "Spec reject failed"
					return m, nil
				}
				m.refreshSpecState()
				if m.specState.AwaitingStartConfirmation {
					m.appendChatMessage(chatMessage{Role: "system", Content: "Spec execution remains paused. Use /spec resume or press Y to start."})
					m.status = "Spec paused"
				} else {
					m.appendChatMessage(chatMessage{Role: "system", Content: "Spec review rejected. Provide feedback in your next prompt."})
					m.status = "Spec awaiting feedback"
				}
				return m, nil
			}
		}

		if m.slashOpen {
			switch keyStr {
			case "up":
				m.moveSlashSelection(-1)
				return m, nil
			case "down":
				m.moveSlashSelection(1)
				return m, nil
			case "tab":
				m.autocompleteSlashSelection()
				return m, nil
			case "esc":
				m.closeSlashMenu()
				return m, nil
			}
		}

		switch keyStr {
		case "ctrl+1":
			m.focusPanel = moduleMission
			m.status = "Focus: " + panelLabel(m.focusPanel)
			return m, nil
		case "ctrl+2":
			m.focusPanel = moduleTimeline
			m.status = "Focus: " + panelLabel(m.focusPanel)
			return m, nil
		case "ctrl+3":
			m.focusPanel = moduleTaskGraph
			m.status = "Focus: " + panelLabel(m.focusPanel)
			return m, nil
		case "ctrl+4":
			m.focusPanel = moduleReview
			m.status = "Focus: " + panelLabel(m.focusPanel)
			return m, nil
		case "ctrl+5":
			m.focusPanel = moduleChat
			m.status = "Focus: " + panelLabel(m.focusPanel)
			return m, nil
		case "tab":
			m.focusPanel = (m.focusPanel + 1) % 5
			m.status = "Focus: " + panelLabel(m.focusPanel)
			return m, nil
		case "shift+tab":
			m.focusPanel = (m.focusPanel + 4) % 5
			m.status = "Focus: " + panelLabel(m.focusPanel)
			return m, nil
		case "pgup":
			m.adjustFocusedScroll(5)
			return m, nil
		case "pgdown":
			m.adjustFocusedScroll(-5)
			return m, nil
		case "home":
			m.adjustFocusedScroll(10_000)
			return m, nil
		case "end":
			m.resetFocusedScroll()
			return m, nil
		case "ctrl+l":
			if m.focusPanel == moduleTimeline {
				m.timelineEntries = nil
				m.timelineScroll = 0
				m.lastToolRaw = ""
				m.lastToolCount = 0
				m.status = "Timeline cleared"
				return m, nil
			}
		}

		if isSubmitKey(msg) {
			query := strings.TrimSpace(m.input.Value())
			if query == "" {
				return m, nil
			}
			if m.pendingConfirmID != "" {
				confirm := strings.ToLower(strings.TrimSpace(query))
				toolName := m.pendingConfirmTool
				if toolName == "" {
					toolName = "change"
				}
				if confirm == "y" || confirm == "yes" {
					if toolName == "apply_patch" {
						m.patchDecisions <- runtime.PatchDecision{ID: m.pendingConfirmID, Approve: true}
					} else {
						m.toolApprovals <- runtime.ToolApproval{ID: m.pendingConfirmID, Tool: toolName, Approve: true}
					}
					m.appendTool(fmt.Sprintf("[%s:%s] approved (typed)", toolName, m.pendingConfirmID))
					m.pendingConfirmID = ""
					m.pendingConfirmTool = ""
					m.syncApprovalTray()
					m.input.SetValue("")
					m.input.Placeholder = "Ask the agent..."
					m.status = "Confirmation approved"
					return m, nil
				}
				if confirm == "n" || confirm == "no" {
					if toolName == "apply_patch" {
						m.patchDecisions <- runtime.PatchDecision{ID: m.pendingConfirmID, Approve: false}
					} else {
						m.toolApprovals <- runtime.ToolApproval{ID: m.pendingConfirmID, Tool: toolName, Approve: false}
					}
					m.appendTool(fmt.Sprintf("[%s:%s] rejected (typed)", toolName, m.pendingConfirmID))
					m.pendingConfirmID = ""
					m.pendingConfirmTool = ""
					m.syncApprovalTray()
					m.input.SetValue("")
					m.input.Placeholder = "Ask the agent..."
					m.status = "Confirmation rejected"
					return m, nil
				}
			}
			if m.pendingConfirmID == "" && m.specCtl != nil {
				confirm := strings.ToLower(strings.TrimSpace(query))
				if confirm == "y" || confirm == "yes" || confirm == "n" || confirm == "no" {
					m.refreshSpecState()
					if m.specInteractiveGatesEnabled() && (m.specState.AwaitingApproval || m.specState.AwaitingStartConfirmation) {
						if m.running {
							return m, nil
						}
						if confirm == "y" || confirm == "yes" {
							m.input.SetValue("")
							return m, m.approveSpecGate()
						}
						if err := m.specCtl.Reject(m.workspaceRel); err != nil {
							msg := "Error: " + err.Error()
							m.appendChatMessage(chatMessage{Role: "system", Content: msg})
							m.status = "Spec reject failed"
							return m, nil
						}
						m.input.SetValue("")
						m.refreshSpecState()
						if m.specState.AwaitingStartConfirmation {
							m.appendChatMessage(chatMessage{Role: "system", Content: "Spec execution remains paused. Use /spec resume or press Y to start."})
							m.status = "Spec paused"
						} else {
							m.appendChatMessage(chatMessage{Role: "system", Content: "Spec review rejected. Provide feedback in your next prompt."})
							m.status = "Spec awaiting feedback"
						}
						return m, nil
					}
				}
			}
			if strings.HasPrefix(query, "/") {
				parsed := parseSlashCommand(query)
				if parsed.IsCommand {
					cmd := m.executeSlashCommand(parsed)
					m.input.SetValue("")
					m.closeSlashMenu()
					return m, cmd
				}
				if m.slashOpen && len(m.slashMatches) > 0 {
					m.insertSlashTemplate()
					return m, nil
				}
				m.slashError = fmt.Sprintf("Unknown command %q. Use /help.", firstToken(query))
				m.status = "Command error"
				m.appendChatMessage(chatMessage{Role: "system", Content: m.slashError})
				return m, nil
			}
			m.refreshSpecState()
			if m.specCtl != nil {
				switch {
				case m.specInteractiveGatesEnabled() && m.specState.AwaitingApproval:
					if m.running {
						m.status = "Running"
						m.appendChatMessage(chatMessage{
							Role:    "system",
							Content: "A response is still running. Wait for completion before sending spec review feedback.",
						})
						return m, nil
					}
					// Allow direct typed feedback while approval is pending.
					// This avoids forcing a separate "N" key press first.
					return m, m.startSpecFeedback(query)
				case m.specInteractiveGatesEnabled() && m.specState.AwaitingStartConfirmation:
					m.syncSpecGateNotice()
					return m, nil
				case m.specInteractiveGatesEnabled() && m.specState.AwaitingFeedback:
					if m.running {
						m.status = "Running"
						m.appendChatMessage(chatMessage{
							Role:    "system",
							Content: "A response is still running. Wait for completion before sending feedback.",
						})
						return m, nil
					}
					return m, m.startSpecFeedback(query)
				case m.specState.Armed || m.specState.Phase == specflow.PhaseArmed:
					if m.running {
						m.status = "Running"
						m.appendChatMessage(chatMessage{
							Role:    "system",
							Content: "A response is still running. Wait for completion before starting spec mode.",
						})
						return m, nil
					}
					return m, m.startSpecFromPrompt(query)
				case m.specState.Phase == specflow.PhaseExecuting:
					m.appendChatMessage(chatMessage{Role: "system", Content: "Spec execution is running. Wait for completion or use /spec stop."})
					m.status = "Spec executing"
					return m, nil
				}
			}
			if m.running {
				m.status = "Running"
				m.appendChatMessage(chatMessage{
					Role:    "system",
					Content: "A response is still running. Wait for completion before sending the next prompt.",
				})
				return m, nil
			}
			return m, m.startSession(query)
		}

		switch msg.Type {
		case tea.KeyCtrlC:
			if m.cancel != nil {
				m.cancel()
			}
			return m, tea.Quit
		}

	case runtimeEventMsg:
		ev := msg.event
		if agentID := strings.TrimSpace(ev.AgentID); agentID != "" {
			m.currentRunAgent = fallbackAgent(agentID, m.opts.DefaultAgentID)
		}

		switch ev.Type {
		case runtime.EventTypeToken:
			m.running = true
			if m.runStartedAt.IsZero() {
				m.runStartedAt = time.Now()
			}
			if strings.TrimSpace(m.loaderHint) == "" {
				m.loaderHint = "generating response"
			}
			m.rawStream += ev.Token
			m.outputTokens = estimateTokenCount(m.rawStream)
			idx := m.ensureStreamMessage()
			m.messages[idx].AgentID = fallbackAgent(ev.AgentID, m.opts.DefaultAgentID)
			m.messages[idx].Content = streamPreview(m.rawStream)

		case runtime.EventTypeModel:
			m.modelProvider = strings.TrimSpace(ev.ModelProvider)
			m.modelName = strings.TrimSpace(ev.ModelName)
			m.modelStep = ev.Step
			if m.modelProvider != "" && m.modelName != "" {
				m.loaderHint = fmt.Sprintf("model %s/%s step %d", m.modelProvider, m.modelName, m.modelStep)
			}
			if m.modelProvider != "" && m.modelName != "" {
				m.appendTool(fmt.Sprintf("model: %s/%s (step %d)", m.modelProvider, m.modelName, m.modelStep))
				m.addRuntimeTimeline("model", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Model target selected", fmt.Sprintf("%s/%s step %d", m.modelProvider, m.modelName, m.modelStep), "info")
			}

		case runtime.EventTypeSession:
			agentID := fallbackAgent(ev.AgentID, m.opts.DefaultAgentID)
			switch strings.ToLower(strings.TrimSpace(ev.SessionAction)) {
			case "start":
				m.activeSessionsByAgent[agentID]++
				m.currentRunAgent = agentID
				if m.running && strings.TrimSpace(m.loaderHint) == "" {
					m.loaderHint = "starting " + agentID
				}
			case "done", "error":
				if n := m.activeSessionsByAgent[agentID]; n > 1 {
					m.activeSessionsByAgent[agentID] = n - 1
				} else {
					delete(m.activeSessionsByAgent, agentID)
				}
			}
			if next := preferredActiveAgent(m.activeSessionsByAgent); next != "" {
				m.currentRunAgent = next
			}
			if active := formatActiveAgents(m.activeSessionsByAgent); active != "" {
				m.appendTool("parallel active: " + active)
			}
			action := strings.TrimSpace(ev.SessionAction)
			if action != "" {
				m.addRuntimeTimeline("session", agentID, fmt.Sprintf("Session %s", action), "", "run")
			}

		case runtime.EventTypeEnvelope:
			if ev.Envelope != nil {
				if ev.Envelope.ToolCall != nil {
					m.recordToolCall(fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), ev.Envelope.ToolCall)
					m.appendTool(fmt.Sprintf("[%s] tool_call %s (%s)", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), ev.Envelope.ToolCall.Name, ev.Envelope.ToolCall.ID))
					m.addRuntimeTimeline("tool_call", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Tool started: "+ev.Envelope.ToolCall.Name, ev.Envelope.ToolCall.ID, "run")
				}
				if ev.Envelope.ToolResult != nil {
					m.recordToolResult(fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), ev.Envelope.ToolResult)
					m.appendTool(fmt.Sprintf("[%s] tool_result %s (%s)", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), ev.Envelope.ToolResult.Name, ev.Envelope.ToolResult.ID))
					m.addRuntimeTimeline("tool_result", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Tool finished: "+ev.Envelope.ToolResult.Name, ev.Envelope.ToolResult.ID, "info")
				}
				if ev.Envelope.Final != nil {
					idx := m.ensureStreamMessage()
					m.messages[idx].AgentID = fallbackAgent(ev.AgentID, m.opts.DefaultAgentID)
					m.messages[idx].Content = ev.Envelope.Final.Content
					m.lastFinal = ev.Envelope.Final.Content
					m.rawStream = ""
				}
				if m.opts.ShowRawEnvelopes {
					m.appendTool(string(ev.Envelope.Raw))
				}
			}

		case runtime.EventTypeTool:
			toolName := strings.TrimSpace(ev.ToolName)
			if toolName != "" {
				m.loaderHint = "running tool " + toolName
			}
			m.appendTool(fmt.Sprintf("[%s] running %s", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), ev.ToolName))
			m.addRuntimeTimeline("tool", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Running tool "+toolName, "", "run")

		case runtime.EventTypeMission:
			if ev.Mission != nil {
				m.applyMissionUpdate(*ev.Mission)
				if strings.TrimSpace(ev.Mission.Summary) != "" {
					m.loaderHint = strings.TrimSpace(ev.Mission.Summary)
				}
				if strings.TrimSpace(ev.Mission.ActiveAgent) != "" {
					m.currentRunAgent = strings.TrimSpace(ev.Mission.ActiveAgent)
				}
				m.status = fallbackText(strings.TrimSpace(ev.Mission.Summary), m.status)
			}

		case runtime.EventTypePatchPreview:
			m.loaderHint = "awaiting patch confirmation"
			m.focusPanel = moduleReview
			m.reviewScroll = 0
			m.diffLines = formatPatchPreviewLines(ev.PatchPreview)
			if len(m.diffLines) == 0 {
				m.diffLines = []string{"No diff preview."}
			}
			if m.allowAllChangesForWorkspace() {
				m.patchDecisions <- runtime.PatchDecision{ID: ev.PatchID, Approve: true}
				m.diffLines = append([]string{
					fmt.Sprintf("Patch %s auto-approved (workspace change policy).", ev.PatchID),
					"",
				}, m.diffLines...)
				m.pendingConfirmID = ""
				m.pendingConfirmTool = ""
				m.syncApprovalTray()
				m.status = fmt.Sprintf("Patch %s auto-approved (workspace policy)", ev.PatchID)
				m.appendTool(fmt.Sprintf("[patch:%s] auto-approved by workspace change policy", ev.PatchID))
				m.addRuntimeTimeline("patch_preview", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Patch auto-approved", ev.PatchID, "info")
				break
			}
			m.pendingConfirmID = ev.PatchID
			m.pendingConfirmTool = "apply_patch"
			m.diffLines = append([]string{
				fmt.Sprintf("Patch %s requires confirmation. Press Y to approve, N to reject.", ev.PatchID),
				"",
			}, m.diffLines...)
			m.status = fmt.Sprintf("Patch %s pending (y/n)", ev.PatchID)
			m.input.Placeholder = "Patch confirmation pending: press y or n"
			if ev.PatchPreview != nil {
				m.appendTool(fmt.Sprintf("[%s] patch confirmation required: %s", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), ev.PatchID))
				m.addRuntimeTimeline("patch_preview", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Patch approval required", ev.PatchID, "warn")
			}
			m.syncApprovalTray()

		case runtime.EventTypeToolConfirm:
			m.loaderHint = "awaiting tool confirmation"
			m.pendingConfirmID = ev.ConfirmID
			m.pendingConfirmTool = strings.TrimSpace(ev.ToolName)
			if m.pendingConfirmTool == "" {
				m.pendingConfirmTool = "tool"
			}
			m.status = fmt.Sprintf("%s %s pending (y/n)", m.pendingConfirmTool, m.pendingConfirmID)
			m.input.Placeholder = "Sensitive tool confirmation pending: press y or n"
			m.appendTool(fmt.Sprintf("[%s] confirmation requested: %s", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), ev.Message))
			m.addRuntimeTimeline("tool_confirm", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Sensitive tool approval required", strings.TrimSpace(ev.Message), "warn")
			m.syncApprovalTray()

		case runtime.EventTypeAgentSwitch:
			m.recordAgentSwitch(ev.Message)
			m.appendTool("switch: " + ev.Message)
			m.addRuntimeTimeline("agent_switch", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Delegated to "+fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), ev.Message, "info")

		case runtime.EventTypeStatus:
			statusHint := strings.TrimSpace(ev.Message)
			if statusHint != "" && !strings.HasPrefix(statusHint, "[spec ") {
				m.loaderHint = statusHint
			}
			m.maybeMarkToolErrorFromStatus(fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), ev.Message)
			m.appendTool("status: " + ev.Message)
			isSpecStatus := strings.HasPrefix(strings.TrimSpace(ev.Message), "[spec ")
			if !isSpecStatus {
				level := "neutral"
				if strings.Contains(strings.ToLower(statusHint), "failed") || strings.Contains(strings.ToLower(statusHint), "error") {
					level = "danger"
				}
				m.addRuntimeTimeline("status", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), statusHint, "", level)
			}
			if isSpecStatus {
				if strings.Contains(strings.ToLower(statusHint), "feedback applied to") {
					short := compactSpecStatus(statusHint)
					if short != "" {
						m.status = short
						m.loaderHint = short
					}
				}
				if m.specState.ExecutionMode != specflow.ExecutionModeAutonomous {
					m.appendChatMessage(chatMessage{Role: "system", Content: ev.Message})
					m.syncSpecGateNotice()
				}
			}

		case runtime.EventTypeError:
			m.running = false
			m.runStartedAt = time.Time{}
			m.loaderHint = ""
			m.currentRunAgent = ""
			m.totalTokens += m.outputTokens
			m.outputTokens = 0
			if m.pendingUser != "" {
				m.pushHistory(models.Message{Role: models.RoleUser, Content: m.pendingUser})
			}
			errMsg := presentableError(ev.Err)
			m.appendChatMessage(chatMessage{Role: "system", Content: "Error: " + errMsg})
			m.pushHistory(models.Message{Role: models.RoleAssistant, Content: "Error: " + errMsg})
			m.appendTool("error: " + errMsg)
			m.addRuntimeTimeline("error", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Run failed", errMsg, "danger")
			m.status = "Idle"
			m.streamMsgIdx = -1
			m.pendingConfirmID = ""
			m.pendingConfirmTool = ""
			m.syncApprovalTray()
			m.input.Placeholder = "Ask the agent..."
			m.cancel = nil
			m.pendingUser = ""
			m.syncSpecGateNotice()
			m.logError(
				"runtime_error",
				logging.F("agent", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID)),
				logging.F("workspace", m.workspaceRel),
				logging.F("err", ev.Err),
			)
			return m, listenForRuntime(m.events)

		case runtime.EventTypeDone:
			m.totalTokens += m.outputTokens
			m.outputTokens = 0
			m.streamMsgIdx = -1
			m.rawStream = ""
			m.pendingConfirmID = ""
			m.pendingConfirmTool = ""
			if m.pendingUser != "" {
				m.pushHistory(models.Message{Role: models.RoleUser, Content: m.pendingUser})
			}
			finalContent := strings.TrimSpace(ev.Content)
			if finalContent == "" {
				finalContent = strings.TrimSpace(m.lastFinal)
			}
			if finalContent != "" {
				m.pushHistory(models.Message{Role: models.RoleAssistant, Content: finalContent})
			}
			m.runStartedAt = time.Time{}
			m.loaderHint = ""
			m.currentRunAgent = ""
			m.pendingUser = ""
			m.refreshRoleCards("", "", "")
			m.syncSpecGateNotice()
			if ev.Content != "" && ev.Content != m.lastFinal {
				m.appendChatMessage(chatMessage{Role: "assistant", AgentID: fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), Content: ev.Content})
			}
			m.addRuntimeTimeline("done", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID), "Run completed", strings.TrimSpace(finalContent), "info")
			if finalContent != "" {
				m.logDebug(
					"chat_assistant",
					logging.F("agent", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID)),
					logging.F("workspace", m.workspaceRel),
					logging.F("content", finalContent),
				)
			}
			m.logInfo(
				"runtime_done",
				logging.F("agent", fallbackAgent(ev.AgentID, m.opts.DefaultAgentID)),
				logging.F("workspace", m.workspaceRel),
			)
			return m, listenForRuntime(m.events)
		}
		return m, listenForRuntime(m.events)

	case sessionDoneMsg:
		m.running = false
		m.runStartedAt = time.Time{}
		m.loaderHint = ""
		m.currentRunAgent = ""
		m.status = "Idle"
		m.streamMsgIdx = -1
		m.rawStream = ""
		m.pendingConfirmID = ""
		m.pendingConfirmTool = ""
		m.syncApprovalTray()
		m.input.Placeholder = "Ask the agent..."
		m.pendingUser = ""
		m.cancel = nil
		m.activeSessionsByAgent = make(map[string]int)
		m.refreshRoleCards("", "", "")
		m.syncSpecGateNotice()
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refreshSlashMenu()
	if !strings.HasPrefix(strings.TrimSpace(m.input.Value()), "/") {
		m.slashError = ""
	}
	return m, cmd
}

func (m model) stateLabel() string {
	if m.running {
		return "running"
	}
	if m.approvalTray.Active {
		switch m.approvalTray.Kind {
		case "patch":
			return "awaiting_patch_review"
		case "tool":
			return "awaiting_tool_confirm"
		default:
			return "awaiting_review"
		}
	}
	if m.missionActive() {
		if m.missionView.ExecutionMode == string(specflow.ExecutionModeAutonomous) || m.specState.ExecutionMode == specflow.ExecutionModeAutonomous {
			switch m.specState.AutonomyState {
			case specflow.AutonomyStateRunning:
				return "spec_running"
			case specflow.AutonomyStateVerifying:
				return "spec_verifying"
			case specflow.AutonomyStateRepairing:
				return "spec_repairing"
			case specflow.AutonomyStateEscalationPending:
				return "spec_escalation_pending"
			}
		}
		switch {
		case m.specState.AwaitingApproval:
			return "awaiting_spec_review"
		case m.specState.AwaitingStartConfirmation:
			return "awaiting_spec_start"
		case m.specState.AwaitingFeedback:
			return "awaiting_spec_feedback"
		}
	}
	return "idle"
}

func (m model) specInteractiveGatesEnabled() bool {
	return m.specCtl != nil && m.specState.ExecutionMode != specflow.ExecutionModeAutonomous
}

func (m model) statusLine() string {
	if m.running {
		return "Working: " + m.loaderSummary()
	}
	if m.approvalTray.Active {
		return fallbackText(m.approvalTray.Summary, "Approval pending")
	}
	if m.missionActive() {
		switch {
		case m.specState.ExecutionMode == specflow.ExecutionModeAutonomous && m.specState.AutonomyState == specflow.AutonomyStateEscalationPending:
			return "Spec escalation pending"
		case m.specState.ExecutionMode == specflow.ExecutionModeAutonomous && m.specState.AutonomyState == specflow.AutonomyStateRepairing:
			return "Spec repairing failed task"
		case m.specState.ExecutionMode == specflow.ExecutionModeAutonomous && m.specState.AutonomyState == specflow.AutonomyStateVerifying:
			return "Spec verifying batch"
		case m.specInteractiveGatesEnabled() && m.specState.AwaitingApproval:
			return reviewPendingStatusForPhase(m.specState.Phase)
		case m.specInteractiveGatesEnabled() && m.specState.AwaitingStartConfirmation:
			return "Spec ready to execute (press Y to start / N to pause)"
		case m.specInteractiveGatesEnabled() && m.specState.AwaitingFeedback:
			return "Spec awaiting feedback (submit revision notes)"
		}
		if strings.TrimSpace(m.missionView.Summary) != "" {
			return m.missionView.Summary
		}
	}
	if m.slashError != "" {
		return m.slashError
	}
	if m.status != "" {
		return m.status
	}
	return "Idle"
}

func (m model) healthLabel() string {
	if len(m.startupHealth) == 0 {
		return "unknown"
	}
	if m.healthDegraded {
		return "degraded"
	}
	return "ok"
}

func (m model) renderTopBar(width int) string {
	loader := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
	parts := []string{
		headerStyle.Render("AUTOPILOT"),
		renderStateBadge(m.stateLabel(), m.running, loader, m.loaderSummary()),
		badgeInfoStyle.Render("agent " + m.headerAgentLabel()),
		badgeNeutralStyle.Render("workspace " + m.workspaceRel),
	}
	if m.modelStep > 0 {
		parts = append(parts, badgeNeutralStyle.Render(fmt.Sprintf("step %d", m.modelStep)))
	}
	tokenLabel := fmt.Sprintf("tokens %d", m.outputTokens)
	if m.totalTokens > 0 {
		tokenLabel = fmt.Sprintf("tokens %d total %d", m.outputTokens, m.totalTokens)
	}
	parts = append(parts, badgeNeutralStyle.Render(tokenLabel))
	if m.allowAllChangesForWorkspace() {
		parts = append(parts, badgeWarnStyle.Render("changes allow_all"))
	} else {
		parts = append(parts, badgeInfoStyle.Render("changes confirm"))
	}
	if m.specCtl != nil {
		switch {
		case m.specState.Phase == specflow.PhaseExecuting:
			parts = append(parts, badgeRunStyle.Render("spec executing"))
		case !m.running && m.specState.ExecutionMode == specflow.ExecutionModeAutonomous && m.specState.AutonomyState == specflow.AutonomyStateEscalationPending:
			parts = append(parts, badgeDangerStyle.Render("spec escalation"))
		case !m.running && m.specState.ExecutionMode == specflow.ExecutionModeAutonomous && m.specState.AutonomyState == specflow.AutonomyStateVerifying:
			parts = append(parts, badgeInfoStyle.Render("spec verifying"))
		case !m.running && m.specState.ExecutionMode == specflow.ExecutionModeAutonomous && m.specState.AutonomyState == specflow.AutonomyStateRepairing:
			parts = append(parts, badgeWarnStyle.Render("spec repairing"))
		case !m.running && m.specInteractiveGatesEnabled() && m.specState.AwaitingApproval:
			parts = append(parts, badgeWarnStyle.Render(reviewBadgeForPhase(m.specState.Phase)))
		case !m.running && m.specInteractiveGatesEnabled() && m.specState.AwaitingStartConfirmation:
			parts = append(parts, badgeWarnStyle.Render("spec start y/n"))
		case !m.running && m.specInteractiveGatesEnabled() && m.specState.AwaitingFeedback:
			parts = append(parts, badgeInfoStyle.Render("spec feedback"))
		}
	}
	if active := formatActiveAgents(m.activeSessionsByAgent); active != "" {
		parts = append(parts, badgeRunStyle.Render("active "+active))
	}
	if m.healthDegraded {
		parts = append(parts, badgeDangerStyle.Render("health degraded"))
	} else if len(m.startupHealth) > 0 {
		parts = append(parts, badgeRunStyle.Render("health ok"))
	}
	return joinStyledParts(width, " ", parts)
}

func (m model) headerAgentLabel() string {
	if m.running {
		if runAgent := strings.TrimSpace(m.currentRunAgent); runAgent != "" {
			return runAgent
		}
		if active := preferredActiveAgent(m.activeSessionsByAgent); active != "" {
			return active
		}
	}
	return fallbackAgent(strings.TrimSpace(m.activeAgent), m.opts.DefaultAgentID)
}

func renderStateBadge(state string, running bool, loader string, detail string) string {
	if running {
		if strings.TrimSpace(loader) == "" {
			loader = spinnerFrames[0]
		}
		detail = strings.TrimSpace(detail)
		if detail == "" {
			detail = "running"
		}
		return badgeRunStyle.Render(fmt.Sprintf("● %s %s", loader, detail))
	}
	if strings.Contains(state, "confirm") {
		return badgeWarnStyle.Render("▲ " + state)
	}
	return badgeNeutralStyle.Render("◇ " + state)
}

func (m model) loaderSummary() string {
	parts := make([]string, 0, 2)
	if hint := strings.TrimSpace(m.loaderHint); hint != "" {
		parts = append(parts, hint)
	}
	if elapsed := formatLoaderElapsed(m.runStartedAt); elapsed != "" {
		parts = append(parts, elapsed)
	}
	if len(parts) == 0 {
		return "running"
	}
	return strings.Join(parts, " | ")
}

func formatLoaderElapsed(start time.Time) string {
	if start.IsZero() {
		return ""
	}
	secs := int(time.Since(start).Seconds())
	if secs < 0 {
		secs = 0
	}
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	return fmt.Sprintf("%d:%02d", secs/60, secs%60)
}

func joinStyledParts(maxWidth int, sep string, parts []string) string {
	if maxWidth <= 0 || len(parts) == 0 {
		return strings.Join(parts, sep)
	}
	out := ""
	for _, p := range parts {
		if strings.TrimSpace(p) == "" {
			continue
		}
		candidate := p
		if out != "" {
			candidate = out + sep + p
		}
		if lipgloss.Width(candidate) > maxWidth {
			break
		}
		out = candidate
	}
	if out == "" {
		return parts[0]
	}
	return out
}

func formatActiveAgents(active map[string]int) string {
	if len(active) == 0 {
		return ""
	}
	type pair struct {
		id    string
		count int
	}
	items := make([]pair, 0, len(active))
	for id, count := range active {
		if strings.TrimSpace(id) == "" || count <= 0 {
			continue
		}
		items = append(items, pair{id: id, count: count})
	}
	if len(items) == 0 {
		return ""
	}
	sort.Slice(items, func(i, j int) bool { return items[i].id < items[j].id })
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%s×%d", it.id, it.count))
	}
	return strings.Join(parts, ",")
}

func preferredActiveAgent(active map[string]int) string {
	bestID := ""
	bestCount := -1
	for id, count := range active {
		id = strings.TrimSpace(id)
		if id == "" || count <= 0 {
			continue
		}
		if count > bestCount || (count == bestCount && (bestID == "" || id < bestID)) {
			bestID = id
			bestCount = count
		}
	}
	return bestID
}

func valueOrDash(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "-"
	}
	return v
}

func (m *model) applyStartupHealth() {
	if len(m.startupHealth) == 0 {
		return
	}
	summary := "Startup health: all configured model providers are reachable."
	if m.healthDegraded {
		summary = "Startup health: degraded. Some model providers are unavailable."
	}
	lines := []string{summary}
	for _, line := range m.startupHealth {
		lines = append(lines, "- "+line)
		m.appendTool("health: " + line)
	}
	m.appendChatMessage(chatMessage{Role: "system", Content: strings.Join(lines, "\n")})
	if m.healthDegraded {
		m.status = "Startup health degraded"
	}
}

func renderSection(title string, lines []string, height, width, scroll int, focused bool) string {
	contentWidth := clamp(width-8, 20, 240)
	scaled := make([]string, 0, len(lines)*2)
	for _, line := range lines {
		scaled = appendWrappedParagraph(scaled, line, contentWidth)
	}
	if len(scaled) == 0 {
		scaled = []string{""}
	}
	viewLines, appliedScroll, maxScroll := sliceWithScroll(scaled, height, scroll)

	titleLine := titleStyle.Render(title)
	if focused {
		titleLine = titleStyle.Render(">> " + title)
	}
	meta := fmt.Sprintf("lines=%d", len(scaled))
	if maxScroll > 0 {
		meta += fmt.Sprintf(" scroll=%d/%d", appliedScroll, maxScroll)
	}

	var b strings.Builder
	b.WriteString(titleLine)
	b.WriteString(" ")
	b.WriteString(panelMetaStyle.Render(meta))
	b.WriteString("\n")
	for i := 0; i < height; i++ {
		if i < len(viewLines) {
			b.WriteString(truncate(viewLines[i], contentWidth))
		} else {
			b.WriteString(" ")
		}
		b.WriteString("\n")
	}
	panel := panelStyle
	if focused {
		panel = focusedPanelStyle
	}
	return panel.Width(width).Render(strings.TrimRight(b.String(), "\n"))
}

func renderDiffSection(title string, lines []string, height, width, scroll int, focused bool) string {
	contentWidth := clamp(width-8, 20, 240)
	scaled := make([]string, 0, len(lines)*2)
	for _, line := range lines {
		scaled = appendWrappedParagraph(scaled, line, contentWidth)
	}
	if len(scaled) == 0 {
		scaled = []string{""}
	}
	viewLines, appliedScroll, maxScroll := sliceWithScroll(scaled, height, scroll)

	titleLine := titleStyle.Render(title)
	if focused {
		titleLine = titleStyle.Render(">> " + title)
	}
	meta := fmt.Sprintf("lines=%d", len(scaled))
	if maxScroll > 0 {
		meta += fmt.Sprintf(" scroll=%d/%d", appliedScroll, maxScroll)
	}

	var b strings.Builder
	b.WriteString(titleLine)
	b.WriteString(" ")
	b.WriteString(panelMetaStyle.Render(meta))
	b.WriteString("\n")
	for i := 0; i < height; i++ {
		if i < len(viewLines) {
			raw := truncate(viewLines[i], contentWidth)
			b.WriteString(colorizeDiffLine(raw))
		} else {
			b.WriteString(" ")
		}
		b.WriteString("\n")
	}
	panel := panelStyle
	if focused {
		panel = focusedPanelStyle
	}
	return panel.Width(width).Render(strings.TrimRight(b.String(), "\n"))
}

func colorizeDiffLine(line string) string {
	trimmed := strings.TrimLeft(line, " ")
	switch {
	case strings.HasPrefix(trimmed, "File:"):
		return diffFileStyle.Render(line)
	case strings.HasPrefix(trimmed, "@@"):
		return diffHunkStyle.Render(line)
	case strings.HasPrefix(trimmed, "+") && !strings.HasPrefix(trimmed, "+++"):
		return diffAddedStyle.Render(line)
	case strings.HasPrefix(trimmed, "-") && !strings.HasPrefix(trimmed, "---"):
		return diffRemovedStyle.Render(line)
	default:
		return line
	}
}

func sliceWithScroll(lines []string, height, scroll int) ([]string, int, int) {
	if height <= 0 {
		return []string{}, 0, 0
	}
	if len(lines) <= height {
		return lines, 0, 0
	}
	maxScroll := len(lines) - height
	scroll = clamp(scroll, 0, maxScroll)
	start := len(lines) - height - scroll
	end := start + height
	if start < 0 {
		start = 0
	}
	if end > len(lines) {
		end = len(lines)
	}
	return lines[start:end], scroll, maxScroll
}

func allocatePanelContentHeights(total, focusPanel int, pendingConfirm, diffExpanded bool) (chat, tools, diff int) {
	if total <= 3 {
		return 1, 1, 1
	}

	if !diffExpanded {
		diff = 1
		remaining := total - diff
		if remaining <= 2 {
			return max(1, remaining), 1, 1
		}
		toolsPct := 28
		if focusPanel == moduleTimeline {
			toolsPct = 40
		}
		if focusPanel == moduleChat {
			toolsPct = 22
		}
		tools = remaining * toolsPct / 100
		if tools < 2 {
			tools = 2
		}
		chat = remaining - tools
		if chat < 3 {
			chat = 3
			tools = remaining - chat
			if tools < 2 {
				tools = 2
			}
		}
		return chat, tools, diff
	}

	chatPct := 58
	toolsPct := 20
	diffPct := 22

	switch focusPanel {
	case moduleChat:
		chatPct, toolsPct, diffPct = 66, 16, 18
	case moduleTimeline:
		chatPct, toolsPct, diffPct = 46, 36, 18
	case moduleReview:
		chatPct, toolsPct, diffPct = 44, 18, 38
	}
	if pendingConfirm {
		chatPct, toolsPct, diffPct = 42, 16, 42
	}

	chat = total * chatPct / 100
	tools = total * toolsPct / 100
	diff = total * diffPct / 100
	diff = total - chat - tools

	// Keep all panels visible with at least two content lines when possible.
	minEach := 2
	if total < 6 {
		minEach = 1
	}
	if chat < minEach {
		chat = minEach
	}
	if tools < minEach {
		tools = minEach
	}
	diff = total - chat - tools

	if diff < minEach {
		need := minEach - diff
		for need > 0 && chat > minEach {
			chat--
			need--
		}
		for need > 0 && tools > minEach {
			tools--
			need--
		}
		diff = total - chat - tools
		if diff < 1 {
			diff = 1
		}
	}

	return chat, tools, diff
}

func listenForRuntime(events <-chan runtime.Event) tea.Cmd {
	return func() tea.Msg {
		if events == nil {
			return sessionDoneMsg{}
		}
		ev, ok := <-events
		if !ok {
			return sessionDoneMsg{}
		}
		return runtimeEventMsg{event: ev}
	}
}

func (m *model) ensureStreamMessage() int {
	if m.streamMsgIdx >= 0 && m.streamMsgIdx < len(m.messages) {
		return m.streamMsgIdx
	}
	m.appendChatMessage(chatMessage{Role: "assistant", AgentID: m.activeAgent, Content: "..."})
	m.streamMsgIdx = len(m.messages) - 1
	return m.streamMsgIdx
}

func (m *model) appendTool(line string) {
	raw := strings.TrimSpace(line)
	if raw == "" {
		return
	}
	if len(m.toolLines) == 1 && m.toolLines[0] == "No tool activity yet." {
		m.toolLines = m.toolLines[:0]
	}
	ts := time.Now().Format("15:04:05")
	if raw == m.lastToolRaw && len(m.toolLines) > 0 {
		m.lastToolCount++
		m.toolLines[len(m.toolLines)-1] = fmt.Sprintf("%s %s (x%d)", ts, raw, m.lastToolCount)
		return
	}
	m.lastToolRaw = raw
	m.lastToolCount = 1
	m.toolLines = append(m.toolLines, fmt.Sprintf("%s %s", ts, raw))
	if len(m.toolLines) > m.opts.MaxLogLines {
		m.toolLines = m.toolLines[len(m.toolLines)-m.opts.MaxLogLines:]
	}
}

func (m *model) resetSessionVisuals() {
	m.outputTokens = 0
	m.agentDepth = make(map[string]int)
	m.nextSessionNodeID = 0
	m.sessionTreeNodes = nil
	m.sessionNodeByDepth = make(map[int]int)
	m.nextToolSpanSeq = 0
	m.toolSpans = make(map[string]*toolSpan)
	m.toolSpanOrder = nil
	m.openToolStackByAgent = make(map[string][]string)
	m.openToolByAgentCallID = make(map[string][]string)
	m.delegateParentByDepth = make(map[int]string)
}

func (m *model) recordAgentSwitch(raw string) {
	agentID, depth, ok := parseAgentSwitch(raw)
	if !ok {
		return
	}
	if m.agentDepth == nil {
		m.agentDepth = make(map[string]int)
	}
	if m.sessionNodeByDepth == nil {
		m.sessionNodeByDepth = make(map[int]int)
	}
	if m.delegateParentByDepth == nil {
		m.delegateParentByDepth = make(map[int]string)
	}
	m.agentDepth[agentID] = depth

	parentID := 0
	if depth > 0 {
		parentID = m.sessionNodeByDepth[depth-1]
	}
	calledBy := ""
	calledByID := ""
	if depth > 0 {
		if spanKey := strings.TrimSpace(m.delegateParentByDepth[depth]); spanKey != "" {
			if span, ok := m.toolSpans[spanKey]; ok {
				calledBy = span.Name
				calledByID = span.ID
			}
		}
	}

	m.nextSessionNodeID++
	node := sessionTreeNode{
		ID:         m.nextSessionNodeID,
		AgentID:    agentID,
		Depth:      depth,
		ParentID:   parentID,
		StartedAt:  time.Now(),
		CalledBy:   calledBy,
		CalledByID: calledByID,
	}
	m.sessionTreeNodes = append(m.sessionTreeNodes, node)
	m.sessionNodeByDepth[depth] = node.ID
	for d := range m.sessionNodeByDepth {
		if d > depth {
			delete(m.sessionNodeByDepth, d)
		}
	}
}

func parseAgentSwitch(raw string) (string, int, bool) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return "", 0, false
	}
	agentID := ""
	depth := 0
	for _, f := range fields {
		if strings.HasPrefix(f, "agent=") {
			agentID = strings.TrimSpace(strings.TrimPrefix(f, "agent="))
			continue
		}
		if strings.HasPrefix(f, "depth=") {
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(f, "depth=")))
			if err == nil {
				depth = n
			}
		}
	}
	if agentID == "" {
		return "", 0, false
	}
	if depth < 0 {
		depth = 0
	}
	return agentID, depth, true
}

func toolCallIndexKey(agentID, callID string) string {
	return strings.ToLower(strings.TrimSpace(agentID) + "|" + strings.TrimSpace(callID))
}

func (m *model) recordToolCall(agentID string, call *runtime.ToolCallEnvelope) {
	if call == nil {
		return
	}
	if m.toolSpans == nil {
		m.toolSpans = make(map[string]*toolSpan)
	}
	if m.openToolStackByAgent == nil {
		m.openToolStackByAgent = make(map[string][]string)
	}
	if m.openToolByAgentCallID == nil {
		m.openToolByAgentCallID = make(map[string][]string)
	}
	if m.delegateParentByDepth == nil {
		m.delegateParentByDepth = make(map[int]string)
	}
	depth := m.agentDepth[agentID]
	parentKey := ""
	if stack := m.openToolStackByAgent[agentID]; len(stack) > 0 {
		parentKey = stack[len(stack)-1]
	} else if depth > 0 {
		parentKey = strings.TrimSpace(m.delegateParentByDepth[depth])
	}

	m.nextToolSpanSeq++
	spanKey := fmt.Sprintf("tool_%d", m.nextToolSpanSeq)
	span := &toolSpan{
		Key:       spanKey,
		ID:        strings.TrimSpace(call.ID),
		Name:      strings.TrimSpace(call.Name),
		AgentID:   agentID,
		Depth:     depth,
		ParentKey: parentKey,
		StartedAt: time.Now(),
		Status:    "running",
	}
	m.toolSpans[spanKey] = span
	m.toolSpanOrder = append(m.toolSpanOrder, spanKey)
	m.openToolStackByAgent[agentID] = append(m.openToolStackByAgent[agentID], spanKey)
	idxKey := toolCallIndexKey(agentID, span.ID)
	m.openToolByAgentCallID[idxKey] = append(m.openToolByAgentCallID[idxKey], spanKey)
	if span.Name == "delegate_agent" {
		m.delegateParentByDepth[depth+1] = spanKey
	}
}

func (m *model) recordToolResult(agentID string, result *runtime.ToolResultEnvelope) {
	if result == nil {
		return
	}
	idxKey := toolCallIndexKey(agentID, result.ID)
	keys := m.openToolByAgentCallID[idxKey]
	if len(keys) == 0 {
		return
	}
	spanKey := keys[len(keys)-1]
	if len(keys) == 1 {
		delete(m.openToolByAgentCallID, idxKey)
	} else {
		m.openToolByAgentCallID[idxKey] = keys[:len(keys)-1]
	}
	span, ok := m.toolSpans[spanKey]
	if !ok {
		return
	}
	span.EndedAt = time.Now()
	span.Status = "ok"
	if ok, errMsg := parseToolResultStatus(result.Result); !ok {
		span.Status = "error"
		span.ErrorMsg = errMsg
	}
	if span.Name == "delegate_agent" {
		if owner := m.delegateParentByDepth[span.Depth+1]; owner == span.Key {
			delete(m.delegateParentByDepth, span.Depth+1)
		}
	}
	stack := m.openToolStackByAgent[agentID]
	if len(stack) > 0 {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i] != spanKey {
				continue
			}
			m.openToolStackByAgent[agentID] = append(stack[:i], stack[i+1:]...)
			break
		}
	}
}

func parseToolResultStatus(raw *json.RawMessage) (bool, string) {
	if raw == nil || len(*raw) == 0 {
		return true, ""
	}
	var payload map[string]any
	if err := json.Unmarshal(*raw, &payload); err != nil {
		return true, ""
	}
	if v, ok := payload["ok"]; ok {
		if b, ok := v.(bool); ok && !b {
			return false, firstString(payload, "error", "reason")
		}
	}
	return true, ""
}

func firstString(obj map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := obj[k]
		if !ok {
			continue
		}
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func (m *model) maybeMarkToolErrorFromStatus(agentID, message string) {
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return
	}
	lower := strings.ToLower(trimmed)
	if !strings.HasPrefix(lower, "tool ") {
		return
	}
	i := strings.Index(lower, " failed:")
	if i <= len("tool ") {
		return
	}
	toolName := strings.TrimSpace(trimmed[len("tool "):i])
	errMsg := strings.TrimSpace(trimmed[i+len(" failed:"):])
	if toolName == "" {
		return
	}
	stack := m.openToolStackByAgent[agentID]
	for i := len(stack) - 1; i >= 0; i-- {
		span := m.toolSpans[stack[i]]
		if span == nil {
			continue
		}
		if span.Name != toolName {
			continue
		}
		span.Status = "error"
		span.ErrorMsg = errMsg
		if span.EndedAt.IsZero() {
			span.EndedAt = time.Now()
		}
		break
	}
}

func (m model) renderToolPanelLines() []string {
	lines := make([]string, 0, len(m.toolLines)+32)
	tree := m.renderSessionTreeLines(14)
	flame := m.renderToolFlameLines(18)
	if len(tree) > 0 {
		lines = append(lines, "[Session Tree]")
		lines = append(lines, tree...)
		lines = append(lines, "")
	}
	if len(flame) > 0 {
		lines = append(lines, "[Tool Flame]")
		lines = append(lines, flame...)
		lines = append(lines, "")
	}
	lines = append(lines, "[Timeline]")
	if len(m.toolLines) == 0 {
		lines = append(lines, "No tool activity yet.")
	} else {
		lines = append(lines, m.toolLines...)
	}
	return lines
}

func (m model) renderSessionTreeLines(limit int) []string {
	if len(m.sessionTreeNodes) == 0 || limit <= 0 {
		return nil
	}
	nodes := make(map[int]sessionTreeNode, len(m.sessionTreeNodes))
	children := make(map[int][]int, len(m.sessionTreeNodes))
	for _, node := range m.sessionTreeNodes {
		nodes[node.ID] = node
		children[node.ParentID] = append(children[node.ParentID], node.ID)
	}
	for parentID := range children {
		sort.Slice(children[parentID], func(i, j int) bool {
			return children[parentID][i] < children[parentID][j]
		})
	}
	var lines []string
	var walk func(id int, prefix string, last bool)
	walk = func(id int, prefix string, last bool) {
		if len(lines) >= limit {
			return
		}
		node, ok := nodes[id]
		if !ok {
			return
		}
		branch := "├─ "
		nextPrefix := prefix + "│  "
		if last {
			branch = "└─ "
			nextPrefix = prefix + "   "
		}
		label := fmt.Sprintf("%s depth=%d @%s", node.AgentID, node.Depth, node.StartedAt.Format("15:04:05"))
		if node.CalledBy != "" {
			label += fmt.Sprintf(" via %s", node.CalledBy)
			if node.CalledByID != "" {
				label += "(" + node.CalledByID + ")"
			}
		}
		if prefix == "" {
			lines = append(lines, label)
		} else {
			lines = append(lines, prefix+branch+label)
		}
		kids := children[id]
		for i, childID := range kids {
			walk(childID, nextPrefix, i == len(kids)-1)
			if len(lines) >= limit {
				return
			}
		}
	}
	roots := children[0]
	for i, rootID := range roots {
		walk(rootID, "", i == len(roots)-1)
		if len(lines) >= limit {
			break
		}
	}
	if len(lines) >= limit && len(m.sessionTreeNodes) > limit {
		lines = append(lines, "(session tree truncated)")
	}
	return lines
}

func (m model) renderToolFlameLines(limit int) []string {
	if len(m.toolSpanOrder) == 0 || limit <= 0 {
		return nil
	}
	order := make(map[string]int, len(m.toolSpanOrder))
	for i, key := range m.toolSpanOrder {
		order[key] = i
	}
	children := make(map[string][]string)
	for _, key := range m.toolSpanOrder {
		span := m.toolSpans[key]
		if span == nil {
			continue
		}
		parent := span.ParentKey
		if parent != "" {
			if _, ok := m.toolSpans[parent]; !ok {
				parent = ""
			}
		}
		children[parent] = append(children[parent], key)
	}
	for parent := range children {
		sort.Slice(children[parent], func(i, j int) bool {
			return order[children[parent][i]] < order[children[parent][j]]
		})
	}
	now := time.Now()
	var lines []string
	var walk func(key, prefix string, last bool)
	walk = func(key, prefix string, last bool) {
		if len(lines) >= limit {
			return
		}
		span := m.toolSpans[key]
		if span == nil {
			return
		}
		end := span.EndedAt
		if end.IsZero() {
			end = now
		}
		dur := end.Sub(span.StartedAt)
		if dur < 0 {
			dur = 0
		}
		barLen := int(dur / (180 * time.Millisecond))
		if barLen < 1 {
			barLen = 1
		}
		if barLen > 12 {
			barLen = 12
		}
		bar := strings.Repeat("█", barLen)
		status := span.Status
		if status == "" {
			status = "ok"
		}
		line := fmt.Sprintf("%s %s.%s(%s) %s %s", span.StartedAt.Format("15:04:05"), span.AgentID, span.Name, span.ID, bar, status)
		if span.ErrorMsg != "" {
			line += " " + span.ErrorMsg
		}
		branch := "├─ "
		nextPrefix := prefix + "│  "
		if last {
			branch = "└─ "
			nextPrefix = prefix + "   "
		}
		if prefix == "" {
			lines = append(lines, line)
		} else {
			lines = append(lines, prefix+branch+line)
		}
		kids := children[key]
		for i, child := range kids {
			walk(child, nextPrefix, i == len(kids)-1)
			if len(lines) >= limit {
				return
			}
		}
	}
	roots := children[""]
	for i, key := range roots {
		walk(key, "", i == len(roots)-1)
		if len(lines) >= limit {
			break
		}
	}
	if len(lines) >= limit && len(m.toolSpanOrder) > limit {
		lines = append(lines, "(tool flame truncated)")
	}
	return lines
}

func (m *model) refreshSlashMenu() {
	raw := strings.TrimSpace(m.input.Value())
	if !strings.HasPrefix(raw, "/") {
		m.closeSlashMenu()
		return
	}
	m.slashOpen = true
	m.slashQuery = raw
	m.slashMatches = matchSlashCommands(raw)
	if len(m.slashMatches) == 0 {
		m.slashSelected = 0
		return
	}
	if m.slashSelected < 0 || m.slashSelected >= len(m.slashMatches) {
		m.slashSelected = 0
	}
}

func (m *model) closeSlashMenu() {
	m.slashOpen = false
	m.slashQuery = ""
	m.slashSelected = 0
	m.slashMatches = nil
}

func (m *model) moveSlashSelection(delta int) {
	if !m.slashOpen || len(m.slashMatches) == 0 {
		return
	}
	n := len(m.slashMatches)
	next := (m.slashSelected + delta) % n
	if next < 0 {
		next += n
	}
	m.slashSelected = next
}

func (m *model) selectedSlashCommand() (CommandDef, bool) {
	if len(m.slashMatches) == 0 {
		return CommandDef{}, false
	}
	idx := clamp(m.slashSelected, 0, len(m.slashMatches)-1)
	return m.slashMatches[idx], true
}

func (m *model) autocompleteSlashSelection() {
	cmd, ok := m.selectedSlashCommand()
	if !ok {
		return
	}
	if cmd.Args == "" {
		m.input.SetValue(cmd.Name)
	} else {
		m.input.SetValue(cmd.Name + " ")
	}
	m.status = "Command completed"
	m.slashError = ""
	m.refreshSlashMenu()
	m.input.CursorEnd()
}

func (m *model) insertSlashTemplate() {
	cmd, ok := m.selectedSlashCommand()
	if !ok {
		return
	}
	m.input.SetValue(commandSignature(cmd))
	m.status = "Command inserted"
	m.slashError = ""
	m.refreshSlashMenu()
	m.input.CursorEnd()
}

func (m *model) estimateSlashDropdownLines() int {
	if !m.slashOpen {
		return 0
	}
	rows := len(m.slashMatches)
	if rows == 0 {
		rows = 1
	}
	rows = clamp(rows, 1, 6)
	// header + rows + border top/bottom
	return rows + 3
}

func (m model) renderSlashDropdown(width int) string {
	if !m.slashOpen {
		return ""
	}
	rows := m.slashMatches
	if len(rows) > 6 {
		rows = rows[:6]
	}
	contentWidth := width - 10
	if contentWidth < 1 {
		contentWidth = 1
	}
	if contentWidth > 220 {
		contentWidth = 220
	}

	var b strings.Builder
	filter := strings.TrimSpace(m.input.Value())
	b.WriteString(panelMetaStyle.Render("Commands: " + filter))
	b.WriteString("\n")

	if len(rows) == 0 {
		b.WriteString("No matching commands. Type /help for full list.")
		return dropdownStyle.Width(width).Render(b.String())
	}
	selected := clamp(m.slashSelected, 0, len(rows)-1)
	for i, cmd := range rows {
		line := truncate(commandSignature(cmd)+"  -  "+cmd.Description, contentWidth)
		if i == selected {
			b.WriteString(dropdownSelectedStyle.Width(contentWidth).Render(line))
		} else {
			b.WriteString(line)
		}
		if i != len(rows)-1 {
			b.WriteString("\n")
		}
	}

	return dropdownStyle.Width(width).Render(b.String())
}

func (m *model) adjustFocusedScroll(delta int) {
	switch m.focusPanel {
	case moduleMission:
		m.missionScroll = max(0, m.missionScroll+delta)
	case moduleTimeline:
		m.timelineScroll = max(0, m.timelineScroll+delta)
	case moduleTaskGraph:
		m.taskGraphScroll = max(0, m.taskGraphScroll+delta)
	case moduleReview:
		m.reviewScroll = max(0, m.reviewScroll+delta)
	case moduleChat:
		m.chatScroll = max(0, m.chatScroll+delta)
	}
}

func (m *model) resetFocusedScroll() {
	switch m.focusPanel {
	case moduleMission:
		m.missionScroll = 0
	case moduleTimeline:
		m.timelineScroll = 0
	case moduleTaskGraph:
		m.taskGraphScroll = 0
	case moduleReview:
		m.reviewScroll = 0
	case moduleChat:
		m.chatScroll = 0
	}
}

func (m *model) pushHistory(msg models.Message) {
	content := strings.TrimSpace(msg.Content)
	if content == "" {
		return
	}
	if msg.Role != models.RoleUser && msg.Role != models.RoleAssistant {
		return
	}
	m.history = append(m.history, models.Message{
		Role:    msg.Role,
		Content: content,
	})
	if len(m.history) > maxHistoryMessages {
		m.history = m.history[len(m.history)-maxHistoryMessages:]
	}
}

func cloneHistory(in []models.Message) []models.Message {
	if len(in) == 0 {
		return nil
	}
	out := make([]models.Message, len(in))
	copy(out, in)
	return out
}

func (m *model) startSession(query string) tea.Cmd {
	m.submitted++
	agentID := fallbackAgent(strings.TrimSpace(m.activeAgent), m.opts.DefaultAgentID)
	m.resetSessionVisuals()
	m.initDashboardState()
	m.appendChatMessage(chatMessage{Role: "user", Content: query})
	m.appendChatMessage(chatMessage{Role: "assistant", AgentID: agentID, Content: "..."})
	m.streamMsgIdx = len(m.messages) - 1
	m.rawStream = ""
	m.lastFinal = ""
	m.outputTokens = 0
	m.pendingUser = query
	m.running = true
	m.runStartedAt = time.Now()
	m.loaderHint = "starting " + agentID
	m.currentRunAgent = agentID
	m.status = "Running"
	m.activeSessionsByAgent = map[string]int{agentID: 1}
	m.refreshRoleCards(agentID, "Starting run", "run")
	m.addRuntimeTimeline("user_prompt", agentID, "Prompt submitted", truncate(strings.TrimSpace(query), 120), "info")
	m.chatScroll = 0
	m.input.SetValue("")
	m.logInfo(
		"submit_prompt",
		logging.F("agent", agentID),
		logging.F("workspace", m.workspaceRel),
		logging.F("prompt_len", len(query)),
	)
	m.logDebug(
		"chat_user",
		logging.F("agent", agentID),
		logging.F("workspace", m.workspaceRel),
		logging.F("content", query),
	)

	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel

	events, err := m.rt.RunSession(ctx, runtime.SessionParams{
		UserInput:      query,
		AgentID:        agentID,
		Workspace:      m.workspaceRel,
		History:        cloneHistory(m.history),
		PatchDecisions: m.patchDecisions,
		ToolApprovals:  m.toolApprovals,
		AutoRoute:      true,
		AutoReflect:    true,
	})
	if err != nil {
		m.running = false
		m.runStartedAt = time.Time{}
		m.loaderHint = ""
		m.currentRunAgent = ""
		m.pendingUser = ""
		errMsg := presentableError(err)
		m.appendChatMessage(chatMessage{Role: "system", Content: "Error: " + errMsg})
		m.appendTool("error: " + errMsg)
		m.status = "Idle"
		m.logError(
			"run_session_init_error",
			logging.F("agent", agentID),
			logging.F("workspace", m.workspaceRel),
			logging.F("err", err),
		)
		return nil
	}
	m.events = events
	return tea.Batch(listenForRuntime(events), tickCmd())
}

func (m *model) startSpecOperation(label string, userPrompt string, fn func(context.Context) (<-chan runtime.Event, error)) tea.Cmd {
	if m.specCtl == nil {
		m.appendChatMessage(chatMessage{Role: "system", Content: "Error: spec workflow controller is not configured."})
		m.status = "Command error"
		return nil
	}
	if userPrompt != "" {
		m.appendChatMessage(chatMessage{Role: "user", Content: userPrompt})
	}
	m.initDashboardState()
	m.running = true
	m.runStartedAt = time.Now()
	m.loaderHint = strings.ToLower(strings.TrimSpace(label))
	m.currentRunAgent = ""
	m.status = "Running"
	m.activeSessionsByAgent = make(map[string]int)
	m.addRuntimeTimeline("spec_operation", "orchestrator", strings.TrimSpace(label), truncate(strings.TrimSpace(userPrompt), 120), "run")
	m.input.SetValue("")
	m.rawStream = ""
	m.streamMsgIdx = -1
	m.pendingUser = userPrompt
	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	events, err := fn(ctx)
	if err != nil {
		m.running = false
		m.runStartedAt = time.Time{}
		m.loaderHint = ""
		m.currentRunAgent = ""
		m.pendingUser = ""
		m.cancel = nil
		m.appendChatMessage(chatMessage{Role: "system", Content: "Error: " + err.Error()})
		m.status = "Command error"
		return nil
	}
	m.logInfo("spec_operation_start", logging.F("workspace", m.workspaceRel), logging.F("operation", label))
	m.events = events
	return tea.Batch(listenForRuntime(events), tickCmd())
}

func (m *model) startSpecFromPrompt(prompt string) tea.Cmd {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil
	}
	return m.startSpecOperation("spec start", prompt, func(ctx context.Context) (<-chan runtime.Event, error) {
		return m.specCtl.Start(ctx, m.workspaceRel, prompt)
	})
}

func (m *model) startSpecFeedback(feedback string) tea.Cmd {
	feedback = strings.TrimSpace(feedback)
	if feedback == "" {
		return nil
	}
	return m.startSpecOperation("spec feedback", feedback, func(ctx context.Context) (<-chan runtime.Event, error) {
		return m.specCtl.SubmitFeedback(ctx, m.workspaceRel, feedback)
	})
}

func (m *model) approveSpecGate() tea.Cmd {
	return m.startSpecOperation("spec approve", "", func(ctx context.Context) (<-chan runtime.Event, error) {
		return m.specCtl.Approve(ctx, m.workspaceRel)
	})
}

func (m *model) refreshSpecState() {
	if m.specCtl == nil {
		return
	}
	st, err := m.specCtl.Status(m.workspaceRel)
	if err != nil {
		return
	}
	m.specState = st
}

func (m *model) syncSpecGateNotice() {
	if m.specCtl == nil {
		return
	}
	m.refreshSpecState()
	key, msg, status, placeholder := m.specGateNotice()
	if key == "" {
		m.lastSpecGateNotice = ""
		if m.pendingConfirmID == "" && !m.running {
			m.input.Placeholder = "Ask the agent..."
		}
		m.syncApprovalTray()
		return
	}
	if key != m.lastSpecGateNotice {
		m.appendChatMessage(chatMessage{Role: "system", Content: msg})
		m.lastSpecGateNotice = key
	}
	if m.pendingConfirmID == "" && !m.running {
		m.status = status
		if placeholder != "" {
			m.input.Placeholder = placeholder
		}
	}
	m.syncApprovalTray()
}

func (m *model) specGateNotice() (key, message, status, placeholder string) {
	if !m.specInteractiveGatesEnabled() {
		return "", "", "", ""
	}
	feature := strings.TrimSpace(m.specState.FeatureName)
	phase := strings.TrimSpace(string(m.specState.Phase))
	switch {
	case m.specState.AwaitingApproval:
		msg := reviewPendingNoticeForPhase(m.specState.Phase)
		ph := "Spec review pending: type feedback, or press y/n"
		switch m.specState.Phase {
		case specflow.PhaseClarification:
			ph = "Clarification review pending: type feedback, or press y/n"
		case specflow.PhaseRequirements:
			ph = "Requirements review pending: type feedback, or press y/n"
		case specflow.PhaseDesign:
			ph = "Design review pending: type feedback, or press y/n"
		case specflow.PhaseTasks:
			ph = "Tasks review pending: type feedback, or press y/n"
		}
		return "approval:" + feature + ":" + phase,
			msg,
			reviewPendingStatusForPhase(m.specState.Phase),
			ph
	case m.specState.AwaitingStartConfirmation:
		return "start:" + feature + ":" + phase,
			"Spec is ready to execute. Press Y to start development or N to keep it paused.",
			"Spec start pending",
			"Spec start pending: press y or n"
	case m.specState.AwaitingFeedback:
		return "feedback:" + feature + ":" + phase,
			"Spec review rejected. Provide feedback in your next prompt.",
			"Spec awaiting feedback",
			"Provide spec feedback and press Enter..."
	default:
		return "", "", "", ""
	}
}

func reviewPendingNoticeForPhase(phase specflow.Phase) string {
	switch phase {
	case specflow.PhaseRequirements:
		return "Requirements review is pending. Press Y to approve, N to request changes, or type feedback directly and press Enter."
	case specflow.PhaseDesign:
		return "Design review is pending. Press Y to approve, N to request changes, or type feedback directly and press Enter."
	case specflow.PhaseTasks:
		return "Tasks review is pending. Press Y to approve, N to request changes, or type feedback directly and press Enter."
	case specflow.PhaseClarification:
		return "Clarification review is pending. Press Y to approve, N to request changes, or type feedback directly and press Enter."
	default:
		return "Spec review is pending. Press Y to approve, N to request changes, or type feedback directly and press Enter."
	}
}

func reviewPendingStatusForPhase(phase specflow.Phase) string {
	switch phase {
	case specflow.PhaseRequirements:
		return "Requirements review pending (press Y to approve / N to revise)"
	case specflow.PhaseDesign:
		return "Design review pending (press Y to approve / N to revise)"
	case specflow.PhaseTasks:
		return "Tasks review pending (press Y to approve / N to revise)"
	case specflow.PhaseClarification:
		return "Clarification review pending (press Y to approve / N to revise)"
	default:
		return "Spec review pending (press Y to approve / N to revise)"
	}
}

func reviewBadgeForPhase(phase specflow.Phase) string {
	switch phase {
	case specflow.PhaseRequirements:
		return "requirements review y/n"
	case specflow.PhaseDesign:
		return "design review y/n"
	case specflow.PhaseTasks:
		return "tasks review y/n"
	case specflow.PhaseClarification:
		return "clarification review y/n"
	default:
		return "spec review y/n"
	}
}

func (m *model) executeSlashCommand(cmd ParsedCommand) tea.Cmd {
	name := strings.ToLower(strings.TrimSpace(cmd.Name))
	args := strings.TrimSpace(cmd.Args)
	agentID := fallbackAgent(strings.TrimSpace(m.activeAgent), m.opts.DefaultAgentID)

	switch name {
	case "/help":
		lines := []string{"Available commands:"}
		for _, def := range commandCatalog() {
			lines = append(lines, fmt.Sprintf("- %s: %s (example: %s)", commandSignature(def), def.Description, def.Example))
		}
		m.appendChatMessage(chatMessage{Role: "system", Content: strings.Join(lines, "\n")})
		m.status = "Help displayed"
		m.logInfo("command_help", logging.F("agent", agentID), logging.F("workspace", m.workspaceRel))
		return nil
	case "/spec":
		if m.specCtl == nil {
			m.appendChatMessage(chatMessage{Role: "system", Content: "Error: spec workflow controller is not configured."})
			m.status = "Command error"
			return nil
		}
		parts := strings.Fields(args)
		if len(parts) == 0 {
			if err := m.specCtl.Arm(m.workspaceRel); err != nil {
				m.appendChatMessage(chatMessage{Role: "system", Content: "Error: " + err.Error()})
				m.status = "Command error"
				return nil
			}
			m.refreshSpecState()
			m.appendChatMessage(chatMessage{Role: "system", Content: "Spec mode armed. Your next prompt will start the spec workflow."})
			m.status = "Spec armed"
			m.logInfo("command_spec_arm", logging.F("agent", agentID), logging.F("workspace", m.workspaceRel))
			return nil
		}
		sub := strings.ToLower(parts[0])
		switch sub {
		case "status":
			m.refreshSpecState()
			st := m.specState
			gate := "none"
			if st.ExecutionMode != specflow.ExecutionModeAutonomous {
				switch {
				case st.AwaitingApproval:
					gate = "review_approval"
				case st.AwaitingFeedback:
					gate = "feedback"
				case st.AwaitingStartConfirmation:
					gate = "start_confirmation"
				}
			}
			lines := []string{
				"Spec Status",
				fmt.Sprintf("- Feature: %s", valueOrDash(st.FeatureName)),
				fmt.Sprintf("- Phase: %s", st.Phase),
				fmt.Sprintf("- Mode: %s", st.Mode),
				fmt.Sprintf("- Execution Mode: %s", valueOrDash(string(st.ExecutionMode))),
				fmt.Sprintf("- Autonomy State: %s", valueOrDash(string(st.AutonomyState))),
				fmt.Sprintf("- Workspace: %s", valueOrDash(st.Workspace)),
				fmt.Sprintf("- Active: %t", st.Active),
				fmt.Sprintf("- Armed: %t", st.Armed),
				fmt.Sprintf("- Pending Gate: %s", gate),
				fmt.Sprintf("- Current Task: %s", valueOrDash(st.CurrentTaskID)),
				fmt.Sprintf("- Last Error: %s", valueOrDash(st.LastError)),
				fmt.Sprintf("- Active Sessions: %s", valueOrDash(formatActiveAgents(m.activeSessionsByAgent))),
			}
			if st.PendingEscalation != nil {
				lines = append(lines, fmt.Sprintf("- Escalation: %s", st.PendingEscalation.Message))
			}
			m.appendChatMessage(chatMessage{Role: "system", Content: strings.Join(lines, "\n")})
			m.status = "Spec status shown"
			return nil
		case "stop":
			if err := m.specCtl.Stop(m.workspaceRel); err != nil {
				m.appendChatMessage(chatMessage{Role: "system", Content: "Error: " + err.Error()})
				m.status = "Command error"
				return nil
			}
			if m.cancel != nil {
				m.cancel()
			}
			m.refreshSpecState()
			m.appendChatMessage(chatMessage{Role: "system", Content: "Spec workflow stopped."})
			m.status = "Spec stopped"
			return nil
		case "resume":
			if m.running {
				m.appendChatMessage(chatMessage{Role: "system", Content: "A session is already running."})
				m.status = "Running"
				return nil
			}
			return m.startSpecOperation("spec resume", "", func(ctx context.Context) (<-chan runtime.Event, error) {
				return m.specCtl.Resume(ctx, m.workspaceRel)
			})
		case "use":
			if len(parts) < 2 {
				m.appendChatMessage(chatMessage{Role: "system", Content: "Error: usage is /spec use <feature_name>"})
				m.status = "Command error"
				return nil
			}
			feature := strings.TrimSpace(strings.Join(parts[1:], " "))
			if err := m.specCtl.UseFeature(m.workspaceRel, feature); err != nil {
				m.appendChatMessage(chatMessage{Role: "system", Content: "Error: " + err.Error()})
				m.status = "Command error"
				return nil
			}
			m.refreshSpecState()
			m.appendChatMessage(chatMessage{Role: "system", Content: fmt.Sprintf("Spec feature selected: %q.", feature)})
			m.status = "Spec feature selected"
			return nil
		default:
			if m.running {
				m.appendChatMessage(chatMessage{Role: "system", Content: "A session is already running."})
				m.status = "Running"
				return nil
			}
			return m.startSpecFromPrompt(strings.TrimSpace(args))
		}
	case "/workspace":
		if args == "" {
			m.appendChatMessage(chatMessage{Role: "system", Content: fmt.Sprintf("Current workspace: %q", m.workspaceRel)})
			m.status = "Workspace shown"
			return nil
		}
		if strings.EqualFold(args, "reset") {
			m.workspaceRel = "."
			m.status = "Workspace reset"
			m.appendChatMessage(chatMessage{Role: "system", Content: `Workspace reset to ".". Applies to next submission.`})
			m.logInfo("command_workspace_reset", logging.F("agent", agentID), logging.F("workspace", m.workspaceRel))
			return nil
		}
		norm, err := normalizeWorkspace(args)
		if err != nil {
			m.slashError = "workspace error: " + err.Error()
			m.status = "Command error"
			m.appendChatMessage(chatMessage{Role: "system", Content: "Error: " + err.Error()})
			return nil
		}
		m.workspaceRel = norm
		m.status = "Workspace set"
		m.appendChatMessage(chatMessage{Role: "system", Content: fmt.Sprintf("Workspace set to %q. Applies to next submission.", m.workspaceRel)})
		m.logInfo("command_workspace_set", logging.F("agent", agentID), logging.F("workspace", m.workspaceRel))
		return nil
	case "/agent":
		if args == "" {
			available := strings.Join(m.agentIDs, ", ")
			m.appendChatMessage(chatMessage{
				Role:    "system",
				Content: fmt.Sprintf("Current agent: %q. Available: [%s]", agentID, available),
			})
			m.status = "Agent shown"
			return nil
		}
		next := strings.ToLower(strings.TrimSpace(args))
		if !m.isKnownAgent(next) {
			m.slashError = fmt.Sprintf("unknown agent %q. Use /agent to list valid IDs.", next)
			m.status = "Command error"
			m.appendChatMessage(chatMessage{Role: "system", Content: "Error: " + m.slashError})
			return nil
		}
		m.activeAgent = next
		m.status = "Agent switched"
		m.appendChatMessage(chatMessage{Role: "system", Content: fmt.Sprintf("Active agent set to %q. Applies to next submission.", next)})
		m.logInfo("command_agent_set", logging.F("agent", next), logging.F("workspace", m.workspaceRel))
		return nil
	case "/clear":
		m.replaceChatMessages([]chatMessage{{Role: "system", Content: "Chat cleared. Tool timeline and diff preview were kept."}})
		m.history = nil
		m.rawStream = ""
		m.lastFinal = ""
		m.pendingUser = ""
		m.streamMsgIdx = -1
		m.chatScroll = 0
		m.status = "Chat cleared"
		m.logInfo("command_clear", logging.F("agent", agentID), logging.F("workspace", m.workspaceRel))
		return nil
	case "/status":
		modelLabel := "n/a"
		if m.modelProvider != "" && m.modelName != "" {
			modelLabel = m.modelProvider + "/" + m.modelName
		}
		changePolicy := "confirm"
		if m.allowAllChangesForWorkspace() {
			changePolicy = "allow_all"
		}
		m.appendChatMessage(chatMessage{
			Role: "system",
			Content: fmt.Sprintf(
				"Status: state=%s agent=%s workspace=%s changes=%s model=%s step=%d tokens=%d tokens_total=%d health=%s running=%t",
				m.stateLabel(),
				agentID,
				m.workspaceRel,
				changePolicy,
				modelLabel,
				m.modelStep,
				m.outputTokens,
				m.totalTokens,
				m.healthLabel(),
				m.running,
			),
		})
		m.status = "Status shown"
		return nil
	case "/changes":
		if args == "" {
			mode := "confirm each patch"
			if m.allowAllChangesForWorkspace() {
				mode = "allow all changes"
			}
			m.appendChatMessage(chatMessage{
				Role:    "system",
				Content: fmt.Sprintf("Workspace %q change policy: %s.", m.workspaceRel, mode),
			})
			m.status = "Change policy shown"
			return nil
		}
		switch strings.ToLower(strings.TrimSpace(args)) {
		case "allow", "all", "on", "enable":
			m.setAllowAllChangesForWorkspace(true)
			m.appendChatMessage(chatMessage{
				Role: "system",
				Content: fmt.Sprintf(
					"Workspace %q change policy set to allow all changes. apply_patch confirmations will be auto-approved.",
					m.workspaceRel,
				),
			})
			m.status = "Change policy: allow all"
			m.logInfo("command_changes_allow", logging.F("agent", agentID), logging.F("workspace", m.workspaceRel))
		case "confirm", "ask", "off", "disable":
			m.setAllowAllChangesForWorkspace(false)
			m.appendChatMessage(chatMessage{
				Role:    "system",
				Content: fmt.Sprintf("Workspace %q change policy set to confirm each patch.", m.workspaceRel),
			})
			m.status = "Change policy: confirm"
			m.logInfo("command_changes_confirm", logging.F("agent", agentID), logging.F("workspace", m.workspaceRel))
		default:
			m.slashError = `invalid /changes argument. Use "/changes allow" or "/changes confirm".`
			m.status = "Command error"
			m.appendChatMessage(chatMessage{Role: "system", Content: "Error: " + m.slashError})
		}
		return nil
	default:
		m.slashError = fmt.Sprintf("Unknown command %q. Use /help.", name)
		m.status = "Command error"
		m.appendChatMessage(chatMessage{Role: "system", Content: m.slashError})
		return nil
	}
}

func (m model) isKnownAgent(agentID string) bool {
	agentID = strings.ToLower(strings.TrimSpace(agentID))
	if agentID == "" {
		return false
	}
	for _, id := range m.agentIDs {
		if strings.EqualFold(id, agentID) {
			return true
		}
	}
	return false
}

func (m model) workspaceApprovalKey() string {
	key := strings.TrimSpace(m.workspaceRel)
	if key == "" {
		return "."
	}
	return key
}

func (m model) shouldExpandDiffPanel() bool {
	if m.pendingConfirmID != "" {
		return true
	}
	if m.focusPanel == moduleReview {
		return true
	}
	return false
}

func hasRenderableDiffContent(lines []string) bool {
	if len(lines) == 0 {
		return false
	}
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if strings.EqualFold(s, "No diff preview.") {
			continue
		}
		return true
	}
	return false
}

func (m model) allowAllChangesForWorkspace() bool {
	if len(m.workspaceAutoApprove) == 0 {
		return false
	}
	return m.workspaceAutoApprove[m.workspaceApprovalKey()]
}

func (m *model) setAllowAllChangesForWorkspace(allow bool) {
	if m.workspaceAutoApprove == nil {
		m.workspaceAutoApprove = make(map[string]bool)
	}
	key := m.workspaceApprovalKey()
	if !allow {
		delete(m.workspaceAutoApprove, key)
		return
	}
	m.workspaceAutoApprove[key] = true
}

func (m model) logInfo(msg string, fields ...logging.Field) {
	if m.opts.Logger != nil {
		m.opts.Logger.Infow(msg, append([]logging.Field{logging.F("component", "tui")}, fields...)...)
	}
}

func (m model) logDebug(msg string, fields ...logging.Field) {
	if m.opts.Logger != nil {
		m.opts.Logger.Debugw(msg, append([]logging.Field{logging.F("component", "tui")}, fields...)...)
	}
}

func (m model) logError(msg string, fields ...logging.Field) {
	if m.opts.Logger != nil {
		m.opts.Logger.Errorw(msg, append([]logging.Field{logging.F("component", "tui")}, fields...)...)
	}
}

func streamPreview(raw string) string {
	if v, _, found := extractJSONContentField(raw, "content"); found {
		if strings.TrimSpace(v) == "" {
			return "..."
		}
		return v
	}
	plain := strings.TrimSpace(raw)
	if plain == "" {
		return "..."
	}
	// Avoid dumping raw envelope fragments to chat.
	if strings.HasPrefix(plain, "{") || strings.Contains(plain, "\"type\"") {
		return "..."
	}
	return plain
}

func estimateTokenCount(text string) int {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	wordCount := len(strings.Fields(text))
	charEstimate := utf8.RuneCountInString(text) / 4
	if charEstimate < 1 {
		charEstimate = 1
	}
	if wordCount == 0 {
		return charEstimate
	}
	if charEstimate > wordCount {
		return charEstimate
	}
	return wordCount
}

func formatPatchPreviewLines(preview any) []string {
	if preview == nil {
		return []string{"No diff preview."}
	}
	parsed, ok := decodePatchPreview(preview)
	if !ok {
		return []string{"Patch preview unavailable."}
	}
	lines := make([]string, 0, 128)
	lines = append(lines, fmt.Sprintf("Files changed: %d", len(parsed.Files)))
	lines = append(lines, fmt.Sprintf("Validated: %t  Applied: %t", parsed.Validated, parsed.Applied))
	if len(parsed.Files) == 0 {
		lines = append(lines, "No file hunks found.")
		return lines
	}

	const maxRenderedHunkLines = 180
	rendered := 0
	truncated := false

	for _, file := range parsed.Files {
		added, removed := countPatchDelta(file.Hunks)
		lines = append(lines, "")
		lines = append(lines, fmt.Sprintf("File: %s  hunks=%d  +%d -%d", file.Path, len(file.Hunks), added, removed))
		for i, h := range file.Hunks {
			lines = append(lines, fmt.Sprintf("  Hunk %d: @@ -%d,%d +%d,%d @@", i+1, h.OldStart, h.OldLines, h.NewStart, h.NewLines))
			for _, raw := range h.Lines {
				rendered++
				if rendered > maxRenderedHunkLines {
					truncated = true
					break
				}
				lines = append(lines, "    "+raw)
			}
			if truncated {
				break
			}
		}
		if truncated {
			break
		}
	}

	if truncated {
		lines = append(lines, "", "(diff preview truncated)")
	}
	return lines
}

func decodePatchPreview(preview any) (tools.ApplyPatchResult, bool) {
	switch v := preview.(type) {
	case tools.ApplyPatchResult:
		return v, true
	case *tools.ApplyPatchResult:
		if v == nil {
			return tools.ApplyPatchResult{}, false
		}
		return *v, true
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return tools.ApplyPatchResult{}, false
		}
		var out tools.ApplyPatchResult
		if err := json.Unmarshal(b, &out); err != nil {
			return tools.ApplyPatchResult{}, false
		}
		return out, true
	}
}

func countPatchDelta(hunks []tools.ApplyPatchHunkPreview) (added, removed int) {
	for _, h := range hunks {
		for _, line := range h.Lines {
			if line == "" {
				continue
			}
			switch line[0] {
			case '+':
				added++
			case '-':
				removed++
			}
		}
	}
	return added, removed
}

func extractJSONContentField(raw, field string) (value string, complete bool, found bool) {
	needle := "\"" + field + "\""
	idx := strings.Index(raw, needle)
	if idx < 0 {
		return "", false, false
	}
	rest := raw[idx+len(needle):]
	colon := strings.Index(rest, ":")
	if colon < 0 {
		return "", false, true
	}
	rest = strings.TrimSpace(rest[colon+1:])
	if rest == "" || rest[0] != '"' {
		return "", false, true
	}

	var b strings.Builder
	esc := false
	for i := 1; i < len(rest); i++ {
		c := rest[i]
		if esc {
			esc = false
			switch c {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			default:
				b.WriteByte(c)
			}
			continue
		}
		if c == '\\' {
			esc = true
			continue
		}
		if c == '"' {
			return b.String(), true, true
		}
		b.WriteByte(c)
	}
	return b.String(), false, true
}

func appendWrappedDisplayLine(dst []string, s string, width int, continuationIndent string) []string {
	if width <= 0 {
		return append(dst, "")
	}
	if ansi.StringWidth(s) <= width {
		return append(dst, s)
	}
	remaining := s
	indent := strings.TrimRight(continuationIndent, "\r")
	if indentWidth := ansi.StringWidth(indent); indentWidth >= width {
		capped := width / 3
		if capped >= width {
			capped = width - 1
		}
		if capped < 0 {
			capped = 0
		}
		indent = strings.Repeat(" ", capped)
	}
	first := true
	for ansi.StringWidth(remaining) > width {
		available := width
		prefix := ""
		if !first && indent != "" {
			prefix = indent
			available -= ansi.StringWidth(prefix)
			if available <= 0 {
				available = width
				prefix = ""
			}
		}
		dst = append(dst, prefix+ansi.Cut(remaining, 0, available))
		remaining = ansi.Cut(remaining, available, ansi.StringWidth(remaining))
		first = false
	}
	if !first && indent != "" {
		return append(dst, indent+remaining)
	}
	return append(dst, remaining)
}

func appendWrappedParagraph(dst []string, s string, width int) []string {
	if width <= 4 {
		return append(dst, s)
	}
	if !strings.ContainsAny(s, "\r\n") && ansi.StringWidth(s) <= width {
		return append(dst, s)
	}
	parts := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for _, part := range parts {
		part = strings.TrimRight(part, "\r")
		if part == "" {
			dst = append(dst, "")
			continue
		}
		dst = appendWrappedDisplayLine(dst, part, width, "")
	}
	return dst
}

func truncate(s string, width int) string {
	if ansi.StringWidth(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "...")
}

func fallbackAgent(agentID, fallback string) string {
	if strings.TrimSpace(agentID) != "" {
		return agentID
	}
	return fallback
}

func panelLabel(panel int) string {
	switch panel {
	case moduleMission:
		return "Mission"
	case moduleTimeline:
		return "Timeline"
	case moduleTaskGraph:
		return "Task Graph"
	case moduleReview:
		return "Review Tray"
	case moduleChat:
		return "Chat"
	default:
		return "Mission"
	}
}

func clamp(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func isSubmitKey(msg tea.KeyMsg) bool {
	s := strings.ToLower(strings.TrimSpace(msg.String()))
	return msg.Type == tea.KeyEnter || s == "enter" || s == "ctrl+m" || s == "ctrl+j"
}

func compactSpecStatus(status string) string {
	status = strings.TrimSpace(status)
	if status == "" {
		return ""
	}
	if strings.HasPrefix(status, "[spec ") {
		if end := strings.Index(status, "] "); end >= 0 && end+2 < len(status) {
			return strings.TrimSpace(status[end+2:])
		}
	}
	return status
}

func presentableError(err error) string {
	if err == nil {
		return ""
	}
	if code, ok := runtime.ErrorCodeOf(err); ok {
		switch code {
		case runtime.ErrorCodeModelRouting:
			return "no model endpoint reachable. Check Ollama/OpenAI/OpenRouter config and see autopilot.log for details."
		case runtime.ErrorCodeModelProtocol:
			return "model returned non-protocol output. Response was shown as plain text; tool mode requires JSON envelopes."
		case runtime.ErrorCodeWriteRequired:
			return "no file was changed. The model attempted write steps, but none succeeded."
		case runtime.ErrorCodeToolRateLimit:
			return "tool execution was rate-limited in this session. Wait briefly or reduce repeated tool calls."
		case runtime.ErrorCodeToolConfirmation:
			return "sensitive tool confirmation timed out or was unavailable."
		}
	}
	msg := err.Error()
	if strings.Contains(msg, "context deadline exceeded") {
		return "model request timed out. Put a responsive provider first in models.default_chain (or agent model_chain) and check provider connectivity."
	}
	if strings.Contains(msg, "without successful write operations") {
		return "no file was changed. The model attempted write steps, but none succeeded."
	}
	if strings.Contains(msg, "all model targets failed") {
		return "no model endpoint reachable. Check Ollama/OpenAI/OpenRouter config and see autopilot.log for details."
	}
	if strings.Contains(msg, "envelope missing type field") || strings.Contains(msg, "invalid JSON envelope") {
		return "model returned non-protocol output. Response was shown as plain text; tool mode requires JSON envelopes."
	}
	return msg
}

func normalizeWorkspace(workspace string) (string, error) {
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		workspace = "."
	}
	if filepath.IsAbs(workspace) || strings.HasPrefix(workspace, "~") {
		return "", fmt.Errorf("workspace must be a relative path inside repo root")
	}
	clean := filepath.ToSlash(filepath.Clean(workspace))
	if clean == "." {
		return ".", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("workspace path escapes repo root")
	}
	return clean, nil
}

func commandCatalog() []CommandDef {
	return []CommandDef{
		{Name: "/help", Description: "Show available slash commands", Example: "/help"},
		{Name: "/spec", Description: "Arm spec workflow; next prompt starts it", Example: "/spec"},
		{Name: "/spec", Args: "<prompt>", Description: "Start spec workflow immediately", Example: "/spec Build a repo TUI"},
		{Name: "/spec", Args: "status", Description: "Show spec workflow status", Example: "/spec status"},
		{Name: "/spec", Args: "stop", Description: "Stop active spec workflow", Example: "/spec stop"},
		{Name: "/spec", Args: "resume", Description: "Resume spec workflow", Example: "/spec resume"},
		{Name: "/spec", Args: "use <feature_name>", Description: "Select an existing feature spec", Example: "/spec use repo-tui"},
		{Name: "/workspace", Description: "Show current workspace", Example: "/workspace"},
		{Name: "/workspace", Args: "<path>", Description: "Set workspace for next submits", Example: "/workspace sandbox"},
		{Name: "/workspace", Args: "reset", Description: "Reset workspace to repo root", Example: "/workspace reset"},
		{Name: "/changes", Description: "Show change confirmation policy for workspace", Example: "/changes"},
		{Name: "/changes", Args: "allow", Description: "Allow all patch changes for current workspace", Example: "/changes allow"},
		{Name: "/changes", Args: "confirm", Description: "Require per-patch confirmation for workspace", Example: "/changes confirm"},
		{Name: "/agent", Description: "Show current agent", Example: "/agent"},
		{Name: "/agent", Args: "<id>", Description: "Switch active agent", Example: "/agent editor"},
		{Name: "/clear", Description: "Clear chat and in-memory history", Example: "/clear"},
		{Name: "/status", Description: "Show session status summary", Example: "/status"},
	}
}

func commandSignature(cmd CommandDef) string {
	if strings.TrimSpace(cmd.Args) == "" {
		return cmd.Name
	}
	return cmd.Name + " " + strings.TrimSpace(cmd.Args)
}

func parseSlashCommand(query string) ParsedCommand {
	raw := strings.TrimSpace(query)
	if !strings.HasPrefix(raw, "/") {
		return ParsedCommand{}
	}
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ParsedCommand{}
	}
	nameRaw := fields[0]
	name := strings.ToLower(strings.TrimSpace(nameRaw))
	args := strings.TrimSpace(strings.TrimPrefix(raw, nameRaw))
	return ParsedCommand{
		Name:      name,
		Args:      args,
		IsCommand: isKnownSlashCommand(name),
	}
}

func isKnownSlashCommand(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "/help", "/spec", "/workspace", "/changes", "/agent", "/clear", "/status":
		return true
	default:
		return false
	}
}

func matchSlashCommands(query string) []CommandDef {
	catalog := commandCatalog()
	token := slashFilterToken(query)
	if token == "" {
		return catalog
	}
	prefix := make([]CommandDef, 0, len(catalog))
	fuzzy := make([]CommandDef, 0, len(catalog))
	for _, cmd := range catalog {
		name := strings.TrimPrefix(strings.ToLower(cmd.Name), "/")
		signature := strings.ToLower(commandSignature(cmd))
		desc := strings.ToLower(strings.TrimSpace(cmd.Description))
		switch {
		case strings.HasPrefix(name, token):
			prefix = append(prefix, cmd)
		case strings.Contains(name, token), strings.Contains(signature, token), strings.Contains(desc, token):
			fuzzy = append(fuzzy, cmd)
		}
	}
	return append(prefix, fuzzy...)
}

func slashFilterToken(query string) string {
	raw := strings.TrimSpace(query)
	if !strings.HasPrefix(raw, "/") {
		return ""
	}
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	token := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(fields[0])), "/")
	return token
}

func firstToken(query string) string {
	fields := strings.Fields(strings.TrimSpace(query))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func normalizeAgentIDs(ids []string, fallback string) []string {
	seen := make(map[string]bool, len(ids)+1)
	out := make([]string, 0, len(ids)+1)
	for _, raw := range ids {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	fallback = strings.ToLower(strings.TrimSpace(fallback))
	if fallback != "" && !seen[fallback] {
		out = append(out, fallback)
	}
	sort.Strings(out)
	return out
}

func normalizeHealthLines(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(lines))
	out := make([]string, 0, len(lines))
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	return out
}

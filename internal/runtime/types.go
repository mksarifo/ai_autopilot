package runtime

import (
	"errors"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/logging"
	"autopilot/internal/models"
	"autopilot/internal/tools"
)

// EventType represents the kind of update emitted by the runtime for the TUI.
type EventType string

const (
	EventTypeToken        EventType = "token"
	EventTypeEnvelope     EventType = "envelope"
	EventTypeTool         EventType = "tool"
	EventTypeToolConfirm  EventType = "tool_confirm"
	EventTypeModel        EventType = "model"
	EventTypeSession      EventType = "session"
	EventTypeMission      EventType = "mission"
	EventTypePatchPreview EventType = "patch_preview"
	EventTypeAgentSwitch  EventType = "agent_switch"
	EventTypeStatus       EventType = "status"
	EventTypeError        EventType = "error"
	EventTypeDone         EventType = "done"
)

type MissionProgress struct {
	Total      int
	Done       int
	Pending    int
	InProgress int
	Verifying  int
	Repairing  int
	Blocked    int
}

type MissionFinding struct {
	Role     string
	Severity string
	Summary  string
}

type PendingApproval struct {
	Kind     string
	ID       string
	ToolName string
	Summary  string
}

type MissionEscalation struct {
	Kind      string
	Message   string
	TaskID    string
	CreatedAt time.Time
}

type MissionUpdate struct {
	Workflow          string
	FeatureName       string
	Phase             string
	AutonomyState     string
	Kind              string
	Summary           string
	Detail            string
	CurrentTaskIDs    []string
	CurrentTaskTitles []string
	ActiveAgent       string
	ActiveAgents      []string
	Progress          MissionProgress
	Findings          []MissionFinding
	PendingApproval   *PendingApproval
	PendingEscalation *MissionEscalation
	UpdatedAt         time.Time
}

// Event is a high-level runtime notification consumed by the TUI.
type Event struct {
	Type          EventType
	AgentID       string
	Token         string
	Content       string
	ModelProvider string
	ModelName     string
	Step          int
	Envelope      *ParsedEnvelope
	ToolName      string
	ConfirmID     string
	PatchID       string
	PatchPreview  any
	Message       string
	Mission       *MissionUpdate
	SessionAction string
	Err           error
}

// PatchDecision captures user approval/rejection for a pending patch.
type PatchDecision struct {
	ID      string
	Approve bool
}

// ToolApproval captures user approval/rejection for a sensitive tool call.
type ToolApproval struct {
	ID      string
	Tool    string
	Approve bool
}

// Options defines runtime defaults and limits.
type Options struct {
	DefaultAgentID        string
	DefaultModelChain     []agents.ModelTarget
	DefaultMaxSteps       int
	DefaultStepTimeout    time.Duration
	FirstTokenTimeout     time.Duration
	ProviderStrikeLimit   int
	MaxToolCalls          int
	ToolMinInterval       time.Duration
	MaxRepeatDelegations  int
	MaxRepeatedToolErrors int
	MaxDelegateDepth      int
	PatchConfirmTimeout   time.Duration
	ToolConfirmTimeout    time.Duration
	SensitiveTools        []string
	Logger                *logging.Logger
}

// SessionParams control behavior of one user interaction.
type SessionParams struct {
	UserInput      string
	AgentID        string
	Workspace      string
	History        []models.Message
	PatchDecisions <-chan PatchDecision
	ToolApprovals  <-chan ToolApproval
	AutoRoute      bool
	AutoReflect    bool
	// DisableDelegation blocks delegate_agent tool execution for this session.
	DisableDelegation bool
	// DisableTools blocks all tool execution for this session.
	DisableTools bool
	// WriteScopePrefixes constrains write-capable tools to repo-relative prefixes.
	// Empty means unrestricted (subject to normal repo sandboxing).
	WriteScopePrefixes []string
	// BlockedWritePrefixes denies writes to these repo-relative prefixes.
	BlockedWritePrefixes []string
}

// Runtime owns orchestration over model clients and tools.
type Runtime struct {
	router                *models.Router
	tools                 *tools.Registry
	agents                map[string]agents.Spec
	repoRoot              string
	defaultAgentID        string
	defaultModelChain     []agents.ModelTarget
	defaultMaxSteps       int
	defaultStepTimeout    time.Duration
	firstTokenTimeout     time.Duration
	providerStrikeLimit   int
	maxToolCalls          int
	toolMinInterval       time.Duration
	maxRepeatDelegations  int
	maxRepeatedToolErrors int
	maxDelegateDepth      int
	patchConfirmTimeout   time.Duration
	toolConfirmTimeout    time.Duration
	sensitiveTools        map[string]struct{}
	toolGuardrailPrompts  map[string]string
	logger                *logging.Logger
}

type loopParams struct {
	AgentID              string
	Prompt               string
	Depth                int
	LoopID               string
	WorkspaceRel         string
	WorkspaceRoot        string
	History              []models.Message
	PatchDecisions       <-chan PatchDecision
	ToolApprovals        <-chan ToolApproval
	AutoReflect          bool
	DisableDelegation    bool
	DisableTools         bool
	WriteScopePrefixes   []string
	BlockedWritePrefixes []string
	State                *sessionState
}

type loopResult struct {
	FinalContent   string
	WriteSucceeded bool
}

type delegateAgentArgs struct {
	AgentID string `json:"agent_id"`
	Prompt  string `json:"prompt"`
}

type sessionState struct {
	Strikes               map[string]int
	SkipNotified          map[string]bool
	DelegateAttempts      map[string]int
	DelegateFailures      map[string]string
	DelegateResults       map[string]loopResult
	DelegateSuccessInLoop map[string]loopResult
	LastToolError         map[string]string
	ToolErrorCounts       map[string]int
	WriteConflicts        map[string]int
	LastWriteAttempt      map[string]writeAttempt
	ModelSuccesses        map[string]int
	ToolCallsTotal        int
	LastToolCallAt        time.Time
	NextLoopID            int64
}

type writeAttempt struct {
	Path    string
	Content string
}

var errDelegateLoopDetected = errors.New("delegate loop detected")
var errRepeatedToolLoopDetected = errors.New("repeated tool failure loop detected")

package specflow

import "time"

// Phase represents the current stage of the spec workflow.
type Phase string

const (
	PhaseIdle           Phase = "idle"
	PhaseArmed          Phase = "armed"
	PhaseClarification  Phase = "clarification"
	PhaseRequirements   Phase = "requirements"
	PhaseDesign         Phase = "design"
	PhaseTasks          Phase = "tasks"
	PhaseReadyToExecute Phase = "ready_to_execute"
	PhaseExecuting      Phase = "executing"
	PhaseStopped        Phase = "stopped"
	PhaseCompleted      Phase = "completed"
)

// RunMode tracks the high-level intent for the workflow state.
type RunMode string

const (
	RunModeNew     RunMode = "new"
	RunModeUpdate  RunMode = "update"
	RunModeExecute RunMode = "execute"
)

type ExecutionMode string

const (
	ExecutionModeInteractive ExecutionMode = "interactive"
	ExecutionModeAutonomous  ExecutionMode = "autonomous"
)

type AutonomyState string

const (
	AutonomyStateIdle              AutonomyState = "idle"
	AutonomyStateRunning           AutonomyState = "running"
	AutonomyStateVerifying         AutonomyState = "verifying"
	AutonomyStateRepairing         AutonomyState = "repairing"
	AutonomyStateBlocked           AutonomyState = "blocked"
	AutonomyStateEscalationPending AutonomyState = "escalation_pending"
	AutonomyStateCompleted         AutonomyState = "completed"
)

type ReviewFinding struct {
	Role     string `json:"role"`
	Severity string `json:"severity,omitempty"`
	Summary  string `json:"summary"`
}

type Escalation struct {
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
	TaskID    string    `json:"task_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

const workflowVersion = 2

// State is persisted on disk and restored for resume/status behavior.
type State struct {
	Version                   int               `json:"version"`
	Active                    bool              `json:"active"`
	Workspace                 string            `json:"workspace"`
	FeatureName               string            `json:"feature_name"`
	Phase                     Phase             `json:"phase"`
	Mode                      RunMode           `json:"mode"`
	ExecutionMode             ExecutionMode     `json:"execution_mode,omitempty"`
	ApprovalPolicy            string            `json:"approval_policy,omitempty"`
	AssumptionPolicy          string            `json:"assumption_policy,omitempty"`
	VerificationPolicy        string            `json:"verification_policy,omitempty"`
	EscalationPolicy          string            `json:"escalation_policy,omitempty"`
	AutonomyState             AutonomyState     `json:"autonomy_state,omitempty"`
	AwaitingApproval          bool              `json:"awaiting_approval"`
	AwaitingFeedback          bool              `json:"awaiting_feedback"`
	AwaitingClarificationQA   bool              `json:"awaiting_clarification_qa"`
	AwaitingStartConfirmation bool              `json:"awaiting_start_confirmation"`
	Armed                     bool              `json:"armed"`
	CurrentTaskID             string            `json:"current_task_id"`
	TaskAttempts              map[string]int    `json:"task_attempts"`
	ClarificationQuestions    []string          `json:"clarification_questions,omitempty"`
	ClarificationAnswers      map[string]string `json:"clarification_answers,omitempty"`
	ClarificationQuestionIdx  int               `json:"clarification_question_idx"`
	LastError                 string            `json:"last_error"`
	UpdatedAt                 time.Time         `json:"updated_at"`
	InitialPrompt             string            `json:"initial_prompt,omitempty"`
	ClarifiedSummary          string            `json:"clarified_summary,omitempty"`
	PendingEscalation         *Escalation       `json:"pending_escalation,omitempty"`
	Escalations               []Escalation      `json:"escalations,omitempty"`
	LatestFindings            []ReviewFinding   `json:"latest_findings,omitempty"`
}

func (s *State) clearInteractiveGates() {
	if s == nil {
		return
	}
	s.AwaitingApproval = false
	s.AwaitingFeedback = false
	s.AwaitingClarificationQA = false
	s.AwaitingStartConfirmation = false
}

func (s *State) ensureDefaults() {
	if s == nil {
		return
	}
	if s.Version <= 0 {
		s.Version = workflowVersion
	}
	if s.TaskAttempts == nil {
		s.TaskAttempts = make(map[string]int)
	}
	if s.ClarificationAnswers == nil {
		s.ClarificationAnswers = make(map[string]string)
	}
	if s.ClarificationQuestionIdx < 0 {
		s.ClarificationQuestionIdx = 0
	}
	if s.ClarificationQuestionIdx > len(s.ClarificationQuestions) {
		s.ClarificationQuestionIdx = len(s.ClarificationQuestions)
	}
	// Clarification is enhancement-only now; migrate legacy Q/A-gated state on load.
	if s.AwaitingClarificationQA {
		s.AwaitingClarificationQA = false
		s.ClarificationQuestionIdx = 0
	}
	// Clarification review gate was removed; old persisted states should not keep
	// showing approval/start prompts while phase is still clarification.
	if s.Phase == PhaseClarification {
		s.AwaitingClarificationQA = false
		s.AwaitingApproval = false
		s.AwaitingStartConfirmation = false
	}
	if s.Phase == "" {
		s.Phase = PhaseIdle
	}
	if s.Mode == "" {
		s.Mode = RunModeNew
	}
	if s.ExecutionMode == "" {
		s.ExecutionMode = ExecutionModeInteractive
	}
	if s.ExecutionMode == ExecutionModeAutonomous {
		s.clearInteractiveGates()
	}
	if s.ApprovalPolicy == "" {
		s.ApprovalPolicy = "manual"
	}
	if s.AssumptionPolicy == "" {
		s.AssumptionPolicy = "ask_first"
	}
	if s.VerificationPolicy == "" {
		s.VerificationPolicy = "both"
	}
	if s.EscalationPolicy == "" {
		s.EscalationPolicy = "stop_on_blocked"
	}
	if s.AutonomyState == "" {
		s.AutonomyState = AutonomyStateIdle
	}
	if s.Phase == PhaseExecuting && s.ExecutionMode == ExecutionModeAutonomous && s.AutonomyState == AutonomyStateIdle {
		s.AutonomyState = AutonomyStateRunning
	}
	if s.Phase == PhaseCompleted {
		s.AutonomyState = AutonomyStateCompleted
	}
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = time.Now().UTC()
	}
}

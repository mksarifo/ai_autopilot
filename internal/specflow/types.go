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

const workflowVersion = 1

// State is persisted on disk and restored for resume/status behavior.
type State struct {
	Version                   int               `json:"version"`
	Active                    bool              `json:"active"`
	Workspace                 string            `json:"workspace"`
	FeatureName               string            `json:"feature_name"`
	Phase                     Phase             `json:"phase"`
	Mode                      RunMode           `json:"mode"`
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
	if s.Phase == "" {
		s.Phase = PhaseIdle
	}
	if s.Mode == "" {
		s.Mode = RunModeNew
	}
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = time.Now().UTC()
	}
}

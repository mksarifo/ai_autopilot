package specflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/logging"
	"autopilot/internal/models"
	"autopilot/internal/runtime"
)

// Controller orchestrates the /spec workflow while delegating execution to runtime.
type Controller struct {
	rt                      *runtime.Runtime
	repoRoot                string
	logger                  *logging.Logger
	mu                      sync.Mutex
	armedByWorkspace        map[string]bool
	selectedFeatureByWS     map[string]string
	runningOpByWorkspace    map[string]bool
	missionOpsByWorkspace   map[string]*missionOperationState
	maxTaskAttemptsPerTask  int
	maxParallelTaskWorkers  int
	maxParallelSpawnByAgent map[string]int
	maxDocValidationRepairs int
	options                 Options
}

func NewController(rt *runtime.Runtime, repoRoot string, logger *logging.Logger) *Controller {
	return NewControllerWithOptions(rt, repoRoot, logger, DefaultOptions())
}

func NewControllerWithOptions(rt *runtime.Runtime, repoRoot string, logger *logging.Logger, opts Options) *Controller {
	opts.applyDefaults()
	return &Controller{
		rt:                      rt,
		repoRoot:                repoRoot,
		logger:                  logger,
		armedByWorkspace:        make(map[string]bool),
		selectedFeatureByWS:     make(map[string]string),
		runningOpByWorkspace:    make(map[string]bool),
		missionOpsByWorkspace:   make(map[string]*missionOperationState),
		maxTaskAttemptsPerTask:  opts.MaxTaskRetries,
		maxParallelTaskWorkers:  opts.SwarmWidth,
		maxParallelSpawnByAgent: map[string]int{agents.AgentEditor: 1},
		maxDocValidationRepairs: 4,
		options:                 opts,
	}
}

func (c *Controller) SetAgentParallelSpawnLimits(limits map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := make(map[string]int)
	for agentID, limit := range limits {
		id := strings.TrimSpace(agentID)
		if id == "" || limit <= 0 {
			continue
		}
		next[id] = limit
	}
	if len(next) == 0 {
		next[agents.AgentEditor] = 2
	}
	c.maxParallelSpawnByAgent = next
}

func (c *Controller) logInfo(msg string, fields ...logging.Field) {
	if c.logger != nil {
		c.logger.Infow(msg, append([]logging.Field{logging.F("component", "specflow")}, fields...)...)
	}
}

func (c *Controller) logWarn(msg string, fields ...logging.Field) {
	if c.logger != nil {
		c.logger.Warnw(msg, append([]logging.Field{logging.F("component", "specflow")}, fields...)...)
	}
}

func (c *Controller) logDebug(msg string, fields ...logging.Field) {
	if c.logger != nil {
		c.logger.Debugw(msg, append([]logging.Field{logging.F("component", "specflow")}, fields...)...)
	}
}

func (c *Controller) emitStatus(out chan<- runtime.Event, workspaceRel string, phase Phase, feature string, message string) {
	if out == nil {
		return
	}
	prefix := strings.TrimSpace(message)
	if strings.TrimSpace(feature) != "" {
		prefix = fmt.Sprintf("[spec %s/%s] %s", feature, phase, prefix)
	} else {
		prefix = fmt.Sprintf("[spec %s] %s", phase, prefix)
	}
	out <- runtime.Event{Type: runtime.EventTypeStatus, AgentID: agents.AgentOrchestrator, Message: prefix}
	c.emitMissionSummary(out, workspaceRel, feature, string(phase), "status", strings.TrimSpace(message), "", agents.AgentOrchestrator)
}

func (c *Controller) runOperation(ctx context.Context, workspace string, fn func(chan<- runtime.Event) error) (<-chan runtime.Event, error) {
	workspace = normalizeWorkspace(workspace)
	c.mu.Lock()
	if c.runningOpByWorkspace[workspace] {
		c.mu.Unlock()
		return nil, fmt.Errorf("a spec operation is already running for workspace %q", workspace)
	}
	c.runningOpByWorkspace[workspace] = true
	c.missionOpsByWorkspace[workspace] = &missionOperationState{}
	c.mu.Unlock()

	ch := make(chan runtime.Event, 64)
	go func() {
		done := make(chan struct{})
		var heartbeatWG sync.WaitGroup
		heartbeatWG.Add(1)
		go func() {
			defer heartbeatWG.Done()
			c.runMissionHeartbeat(done, ch, workspace)
		}()
		defer func() {
			close(done)
			heartbeatWG.Wait()
			close(ch)
		}()
		defer func() {
			c.mu.Lock()
			delete(c.runningOpByWorkspace, workspace)
			delete(c.missionOpsByWorkspace, workspace)
			c.mu.Unlock()
		}()
		if err := fn(ch); err != nil {
			ch <- runtime.Event{Type: runtime.EventTypeError, AgentID: agents.AgentOrchestrator, Err: err}
		}
	}()
	return ch, nil
}

func (c *Controller) Arm(workspace string) error {
	_, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.armedByWorkspace[wsRel] = true
	c.logInfo("spec_arm", logging.F("workspace", wsRel))
	return nil
}

func (c *Controller) UseFeature(workspace, featureName string) error {
	workspaceRoot, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return err
	}
	featureName, err = sanitizeFeatureName(featureName)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.selectedFeatureByWS[wsRel] = featureName
	statePath := workflowPath(workspaceRoot, featureName)
	if _, err := os.Stat(statePath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat workflow: %w", err)
	}
	st := State{
		Version:            workflowVersion,
		Active:             false,
		Workspace:          wsRel,
		FeatureName:        featureName,
		Phase:              PhaseStopped,
		Mode:               RunModeUpdate,
		ExecutionMode:      c.options.DefaultExecutionMode,
		ApprovalPolicy:     c.options.ApprovalPolicy,
		AssumptionPolicy:   c.options.AssumptionPolicy,
		VerificationPolicy: c.options.VerificationPolicy,
		EscalationPolicy:   c.options.EscalationPolicy,
		AutonomyState:      AutonomyStateIdle,
		TaskAttempts:       map[string]int{},
	}
	if err := writeStateAtomic(statePath, st); err != nil {
		return err
	}
	c.logInfo("spec_use_feature", logging.F("workspace", wsRel), logging.F("feature", featureName))
	return nil
}

func (c *Controller) Status(workspace string) (State, error) {
	workspaceRoot, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return State{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.armedByWorkspace[wsRel] {
		return State{
			Version:            workflowVersion,
			Workspace:          wsRel,
			Phase:              PhaseArmed,
			Mode:               RunModeNew,
			ExecutionMode:      c.options.DefaultExecutionMode,
			ApprovalPolicy:     c.options.ApprovalPolicy,
			AssumptionPolicy:   c.options.AssumptionPolicy,
			VerificationPolicy: c.options.VerificationPolicy,
			EscalationPolicy:   c.options.EscalationPolicy,
			AutonomyState:      AutonomyStateIdle,
			Armed:              true,
			TaskAttempts:       map[string]int{},
		}, nil
	}
	preferred := c.selectedFeatureByWS[wsRel]
	st, _, err := discoverFeatureState(workspaceRoot, preferred)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{Version: workflowVersion, Workspace: wsRel, Phase: PhaseIdle, TaskAttempts: map[string]int{}}, nil
		}
		return State{}, err
	}
	st.Workspace = wsRel
	st.ensureDefaults()
	return st, nil
}

func (c *Controller) Stop(workspace string) error {
	workspaceRoot, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st, statePath, err := c.loadFeatureStateLocked(workspaceRoot, wsRel)
	if err != nil {
		return err
	}
	st.Active = true
	st.Armed = false
	st.AwaitingApproval = false
	st.AwaitingClarificationQA = false
	st.AwaitingFeedback = false
	st.AwaitingStartConfirmation = false
	st.Phase = PhaseStopped
	if err := writeStateAtomic(statePath, st); err != nil {
		return err
	}
	c.logInfo("spec_stop", logging.F("workspace", wsRel), logging.F("feature", st.FeatureName))
	return nil
}

func (c *Controller) Start(ctx context.Context, workspace, prompt string) (<-chan runtime.Event, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, fmt.Errorf("spec start requires a prompt")
	}
	workspaceRoot, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	if c.armedByWorkspace[wsRel] {
		delete(c.armedByWorkspace, wsRel)
	}
	preferred := c.selectedFeatureByWS[wsRel]
	featureName := ""
	mode := RunModeNew
	if preferred != "" {
		preferredPath := workflowPath(workspaceRoot, preferred)
		if existing, err := readState(preferredPath); err == nil {
			if existing.Active && existing.Phase != PhaseCompleted {
				c.mu.Unlock()
				return nil, fmt.Errorf("a spec workflow is already active for feature %q; use /spec status, /spec stop, or /spec resume", preferred)
			}
			featureName = preferred
			mode = RunModeUpdate
		} else if !errors.Is(err, os.ErrNotExist) {
			c.mu.Unlock()
			return nil, fmt.Errorf("read workflow state for feature %q: %w", preferred, err)
		}
		featureName = preferred
	}
	c.mu.Unlock()

	if featureName == "" {
		baseName := c.suggestFeatureName(ctx, wsRel, prompt)
		var allocErr error
		featureName, allocErr = allocateFeatureName(workspaceRoot, baseName)
		if allocErr != nil {
			return nil, allocErr
		}
	}
	if _, err := sanitizeFeatureName(featureName); err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.selectedFeatureByWS[wsRel] = featureName
	statePath := workflowPath(workspaceRoot, featureName)
	st := State{
		Version:            workflowVersion,
		Active:             true,
		Workspace:          wsRel,
		FeatureName:        featureName,
		Phase:              PhaseClarification,
		Mode:               mode,
		ExecutionMode:      c.options.DefaultExecutionMode,
		ApprovalPolicy:     c.options.ApprovalPolicy,
		AssumptionPolicy:   c.options.AssumptionPolicy,
		VerificationPolicy: c.options.VerificationPolicy,
		EscalationPolicy:   c.options.EscalationPolicy,
		AutonomyState:      AutonomyStateRunning,
		InitialPrompt:      prompt,
		TaskAttempts:       map[string]int{},
	}
	if err := writeStateAtomic(statePath, st); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	c.mu.Unlock()

	c.logInfo("spec_start", logging.F("workspace", wsRel), logging.F("feature", featureName))
	return c.runOperation(ctx, wsRel, func(out chan<- runtime.Event) error {
		final, err := c.runClarification(ctx, out, wsRel, prompt, "", "")
		if err != nil {
			return c.markFailed(workspaceRoot, wsRel, featureName, PhaseClarification, err)
		}
		c.mu.Lock()
		st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
		if err != nil {
			c.mu.Unlock()
			return err
		}
		st.ClarifiedSummary = boundedClarifiedSummary(final)
		st.Active = true
		st.Phase = PhaseClarification
		st.ClarificationQuestions = nil
		st.ClarificationAnswers = map[string]string{}
		st.ClarificationQuestionIdx = 0
		st.AwaitingClarificationQA = false
		st.AwaitingApproval = false
		st.AwaitingFeedback = false
		st.AwaitingStartConfirmation = false
		if err := writeStateAtomic(path, st); err != nil {
			c.mu.Unlock()
			return err
		}
		c.mu.Unlock()
		c.emitStatus(out, wsRel, PhaseClarification, featureName, "Clarification draft:\n"+compactForStatus(st.ClarifiedSummary))
		c.emitStatus(out, wsRel, PhaseClarification, featureName, "Clarification complete. Generating requirements.")
		return c.generateRequirements(ctx, out, workspaceRoot, wsRel, featureName)
	})
}

func (c *Controller) Resume(ctx context.Context, workspace string) (<-chan runtime.Event, error) {
	workspaceRoot, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	st, _, err := c.loadFeatureStateLocked(workspaceRoot, wsRel)
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}

	return c.runOperation(ctx, wsRel, func(out chan<- runtime.Event) error {
		resumePhase := st.Phase
		if resumePhase == PhaseStopped {
			resumePhase = inferResumePhaseFromArtifacts(workspaceRoot, st.FeatureName)
		}
		if st.Phase == PhaseClarification && !st.AwaitingFeedback {
			c.emitStatus(out, wsRel, PhaseClarification, st.FeatureName, "Resuming from clarification. Generating requirements.")
			return c.generateRequirements(ctx, out, workspaceRoot, wsRel, st.FeatureName)
		}
		if st.ExecutionMode == ExecutionModeAutonomous {
			if st.PendingEscalation != nil {
				resumed, err := c.prepareAutonomousResume(workspaceRoot, wsRel, st.FeatureName)
				if err != nil {
					return err
				}
				if !resumed {
					c.emitStatus(out, wsRel, st.Phase, st.FeatureName, "Autonomous workflow is awaiting escalation handling: "+st.PendingEscalation.Message)
					return nil
				}
				resumePhase = inferResumePhaseFromArtifacts(workspaceRoot, st.FeatureName)
				c.emitStatus(out, wsRel, resumePhase, st.FeatureName, "Resuming autonomous execution after previous failure.")
			}
			if st.Phase == PhaseStopped {
				switch resumePhase {
				case PhaseRequirements:
					return c.generateRequirements(ctx, out, workspaceRoot, wsRel, st.FeatureName)
				case PhaseDesign:
					return c.generateDesign(ctx, out, workspaceRoot, wsRel, st.FeatureName, "")
				case PhaseTasks:
					return c.generateTasks(ctx, out, workspaceRoot, wsRel, st.FeatureName, "")
				case PhaseCompleted:
					c.emitStatus(out, wsRel, PhaseCompleted, st.FeatureName, "All tasks are completed.")
					return nil
				default:
					return c.executeAutonomousTasksLoop(ctx, out, workspaceRoot, wsRel, st.FeatureName)
				}
			}
			switch resumePhase {
			case PhaseRequirements:
				return c.generateDesign(ctx, out, workspaceRoot, wsRel, st.FeatureName, "")
			case PhaseDesign:
				return c.generateTasks(ctx, out, workspaceRoot, wsRel, st.FeatureName, "")
			case PhaseTasks, PhaseReadyToExecute, PhaseExecuting, PhaseStopped:
				return c.executeAutonomousTasksLoop(ctx, out, workspaceRoot, wsRel, st.FeatureName)
			case PhaseCompleted:
				c.emitStatus(out, wsRel, PhaseCompleted, st.FeatureName, "All tasks are completed.")
				return nil
			}
		}
		switch {
		case st.Armed || st.Phase == PhaseArmed:
			c.emitStatus(out, wsRel, PhaseArmed, st.FeatureName, "Spec mode is armed. Enter a prompt to start.")
			return nil
		case st.AwaitingApproval:
			c.emitStatus(out, wsRel, st.Phase, st.FeatureName, reviewPendingMessage(st.Phase))
			return nil
		case st.AwaitingFeedback:
			c.emitStatus(out, wsRel, st.Phase, st.FeatureName, "Feedback pending. Enter a revision prompt.")
			return nil
		case st.AwaitingStartConfirmation:
			c.emitStatus(out, wsRel, PhaseReadyToExecute, st.FeatureName, "Ready to execute tasks. Press Y to start development.")
			return nil
		case st.Phase == PhaseStopped:
			switch resumePhase {
			case PhaseRequirements:
				c.emitStatus(out, wsRel, PhaseRequirements, st.FeatureName, "Resuming stopped workflow. Regenerating requirements.")
				return c.generateRequirements(ctx, out, workspaceRoot, wsRel, st.FeatureName)
			case PhaseDesign:
				c.emitStatus(out, wsRel, PhaseDesign, st.FeatureName, "Resuming stopped workflow. Regenerating design.")
				return c.generateDesign(ctx, out, workspaceRoot, wsRel, st.FeatureName, "")
			case PhaseTasks:
				c.emitStatus(out, wsRel, PhaseTasks, st.FeatureName, "Resuming stopped workflow. Regenerating tasks.")
				return c.generateTasks(ctx, out, workspaceRoot, wsRel, st.FeatureName, "")
			default:
				return c.executeTasksLoop(ctx, out, workspaceRoot, wsRel, st.FeatureName)
			}
		case st.Phase == PhaseExecuting || st.Phase == PhaseReadyToExecute:
			return c.executeTasksLoop(ctx, out, workspaceRoot, wsRel, st.FeatureName)
		case st.Phase == PhaseCompleted:
			c.emitStatus(out, wsRel, PhaseCompleted, st.FeatureName, "All tasks are completed.")
			return nil
		default:
			c.emitStatus(out, wsRel, st.Phase, st.FeatureName, "No resumable action in current state.")
			return nil
		}
	})
}

func inferResumePhaseFromArtifacts(workspaceRoot, featureName string) Phase {
	if !workflowDocumentValid(requirementsPath(workspaceRoot, featureName), validateRequirementsDocument) {
		return PhaseRequirements
	}
	if !workflowDocumentValid(designPath(workspaceRoot, featureName), validateDesignDocument) {
		return PhaseDesign
	}
	if !workflowDocumentValid(tasksPath(workspaceRoot, featureName), validateTasksDocument) {
		return PhaseTasks
	}
	return PhaseExecuting
}

func workflowDocumentValid(path string, validator func(string) error) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return validator(string(raw)) == nil
}

func (c *Controller) Approve(ctx context.Context, workspace string) (<-chan runtime.Event, error) {
	workspaceRoot, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return nil, err
	}

	return c.runOperation(ctx, wsRel, func(out chan<- runtime.Event) error {
		c.mu.Lock()
		st, _, err := c.loadFeatureStateLocked(workspaceRoot, wsRel)
		c.mu.Unlock()
		if err != nil {
			return err
		}

		if st.AwaitingStartConfirmation {
			return c.executeTasksLoop(ctx, out, workspaceRoot, wsRel, st.FeatureName)
		}
		if !st.AwaitingApproval {
			return fmt.Errorf("no spec document is currently awaiting approval")
		}

		switch st.Phase {
		case PhaseClarification:
			return c.generateRequirements(ctx, out, workspaceRoot, wsRel, st.FeatureName)
		case PhaseRequirements:
			return c.generateDesign(ctx, out, workspaceRoot, wsRel, st.FeatureName, "")
		case PhaseDesign:
			return c.generateTasks(ctx, out, workspaceRoot, wsRel, st.FeatureName, "")
		case PhaseTasks:
			c.mu.Lock()
			latest, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, st.FeatureName)
			if err != nil {
				c.mu.Unlock()
				return err
			}
			latest.AwaitingApproval = false
			latest.AwaitingClarificationQA = false
			latest.AwaitingFeedback = false
			latest.AwaitingStartConfirmation = true
			latest.Phase = PhaseReadyToExecute
			latest.Active = true
			if err := writeStateAtomic(path, latest); err != nil {
				c.mu.Unlock()
				return err
			}
			c.mu.Unlock()
			c.emitStatus(out, wsRel, PhaseReadyToExecute, st.FeatureName, "Tasks approved. Press Y to start development or /spec stop to pause.")
			return nil
		default:
			return fmt.Errorf("phase %s cannot be approved", st.Phase)
		}
	})
}

func (c *Controller) Reject(workspace string) error {
	workspaceRoot, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st, path, err := c.loadFeatureStateLocked(workspaceRoot, wsRel)
	if err != nil {
		return err
	}
	if st.AwaitingStartConfirmation {
		st.Phase = PhaseReadyToExecute
		st.AwaitingStartConfirmation = true
		st.AwaitingApproval = false
		st.AwaitingClarificationQA = false
		st.AwaitingFeedback = false
		return writeStateAtomic(path, st)
	}
	if !st.AwaitingApproval {
		return fmt.Errorf("no review is awaiting approval")
	}
	st.AwaitingApproval = false
	st.AwaitingClarificationQA = false
	st.AwaitingFeedback = true
	if err := writeStateAtomic(path, st); err != nil {
		return err
	}
	c.logInfo("spec_reject", logging.F("workspace", wsRel), logging.F("feature", st.FeatureName), logging.F("phase", st.Phase))
	return nil
}

func (c *Controller) SubmitFeedback(ctx context.Context, workspace, feedback string) (<-chan runtime.Event, error) {
	feedback = strings.TrimSpace(feedback)
	if feedback == "" {
		return nil, fmt.Errorf("feedback must not be empty")
	}
	workspaceRoot, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return nil, err
	}

	return c.runOperation(ctx, wsRel, func(out chan<- runtime.Event) error {
		c.mu.Lock()
		st, _, err := c.loadFeatureStateLocked(workspaceRoot, wsRel)
		c.mu.Unlock()
		if err != nil {
			return err
		}
		if !st.AwaitingFeedback && !st.AwaitingApproval {
			return fmt.Errorf("workflow is not waiting for feedback")
		}
		if st.AwaitingApproval {
			c.mu.Lock()
			latest, path, lerr := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, st.FeatureName)
			if lerr == nil {
				latest.AwaitingApproval = false
				latest.AwaitingFeedback = true
				_ = writeStateAtomic(path, latest)
			}
			c.mu.Unlock()
		}
		switch st.Phase {
		case PhaseClarification:
			final, err := c.runClarification(ctx, out, wsRel, st.InitialPrompt, st.ClarifiedSummary, feedback)
			if err != nil {
				return c.markFailed(workspaceRoot, wsRel, st.FeatureName, st.Phase, err)
			}
			c.mu.Lock()
			latest, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, st.FeatureName)
			if err != nil {
				c.mu.Unlock()
				return err
			}
			latest.ClarifiedSummary = boundedClarifiedSummary(final)
			latest.ClarificationQuestions = nil
			if latest.ClarificationAnswers == nil {
				latest.ClarificationAnswers = map[string]string{}
			}
			latest.ClarificationQuestionIdx = 0
			latest.AwaitingClarificationQA = false
			latest.AwaitingFeedback = false
			latest.AwaitingApproval = false
			if err := writeStateAtomic(path, latest); err != nil {
				c.mu.Unlock()
				return err
			}
			c.mu.Unlock()
			c.emitStatus(out, wsRel, PhaseClarification, st.FeatureName, "Clarification draft:\n"+compactForStatus(latest.ClarifiedSummary))
			c.emitStatus(out, wsRel, PhaseClarification, st.FeatureName, "Clarification revised. Generating requirements.")
			return c.generateRequirements(ctx, out, workspaceRoot, wsRel, st.FeatureName)
		case PhaseRequirements:
			return c.generateRequirements(ctx, out, workspaceRoot, wsRel, st.FeatureName, feedback)
		case PhaseDesign:
			return c.generateDesign(ctx, out, workspaceRoot, wsRel, st.FeatureName, feedback)
		case PhaseTasks:
			return c.generateTasks(ctx, out, workspaceRoot, wsRel, st.FeatureName, feedback)
		default:
			return fmt.Errorf("feedback is not supported in phase %s", st.Phase)
		}
	})
}

func (c *Controller) generateRequirements(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName string, feedback ...string) error {
	fb := ""
	if len(feedback) > 0 {
		fb = strings.TrimSpace(feedback[0])
	}
	if _, err := c.beginDocumentPhase(workspaceRoot, wsRel, featureName, PhaseRequirements); err != nil {
		return err
	}
	c.emitStatus(out, wsRel, PhaseRequirements, featureName, "Generating requirements.")
	reqAbs := requirementsPath(workspaceRoot, featureName)
	reqRel, _ := filepath.Rel(workspaceRoot, reqAbs)
	reqRel = filepath.ToSlash(reqRel)
	if err := ensureFileExists(reqAbs); err != nil {
		return err
	}
	previousContent := ""
	if raw, err := os.ReadFile(reqAbs); err == nil {
		previousContent = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read existing requirements: %w", err)
	}

	c.mu.Lock()
	st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	answerCount := 0
	if st.ClarificationAnswers != nil {
		for _, ans := range st.ClarificationAnswers {
			if strings.TrimSpace(ans) != "" && !strings.EqualFold(strings.TrimSpace(ans), "(unanswered)") {
				answerCount++
			}
		}
	}
	c.logDebug(
		"spec_requirements_context",
		logging.F("workspace", wsRel),
		logging.F("feature", featureName),
		logging.F("clarification_questions", len(st.ClarificationQuestions)),
		logging.F("clarification_answers", answerCount),
		logging.F("feedback_len", len(fb)),
	)
	prompt := buildMissionDirective(featureName, st.InitialPrompt, st) + "\n\n" + buildRequirementsPrompt(reqRel, st.ClarifiedSummary, st.ClarificationQuestions, st.ClarificationAnswers, fb)
	validator := func(content string) error {
		if err := validateRequirementsDocument(content); err != nil {
			return err
		}
		return validateFeedbackIncorporation(content, previousContent, fb)
	}
	requirementsAgent := c.pickSpecAgent(agents.AgentArchitect, agents.AgentEditor, agents.AgentOrchestrator)
	if err := c.generateDocWithValidation(ctx, out, wsRel, featureName, PhaseRequirements, reqAbs, requirementsAgent, prompt, validator); err != nil {
		return err
	}
	c.mu.Lock()
	latest, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	latest.Phase = PhaseRequirements
	setDocumentReadyState(&latest)
	latest.Active = true
	if err := writeStateAtomic(path, latest); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	if latest.ExecutionMode == ExecutionModeAutonomous {
		c.emitStatus(out, wsRel, PhaseRequirements, featureName, "Requirements ready. Generating design.")
		return c.generateDesign(ctx, out, workspaceRoot, wsRel, featureName, "")
	}
	if strings.TrimSpace(fb) != "" {
		c.emitStatus(out, wsRel, PhaseRequirements, featureName, "Feedback applied to requirements.md. Requirements ready. Press Y to approve or N to revise.")
	} else {
		c.emitStatus(out, wsRel, PhaseRequirements, featureName, "Requirements ready. Press Y to approve or N to revise.")
	}
	return nil
}

func (c *Controller) generateDesign(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName, feedback string) error {
	if _, err := c.beginDocumentPhase(workspaceRoot, wsRel, featureName, PhaseDesign); err != nil {
		return err
	}
	c.emitStatus(out, wsRel, PhaseDesign, featureName, "Generating design.")
	reqAbs := requirementsPath(workspaceRoot, featureName)
	designAbs := designPath(workspaceRoot, featureName)
	reqRel, _ := filepath.Rel(workspaceRoot, reqAbs)
	designRel, _ := filepath.Rel(workspaceRoot, designAbs)
	reqRel = filepath.ToSlash(reqRel)
	designRel = filepath.ToSlash(designRel)
	if err := ensureFileExists(designAbs); err != nil {
		return err
	}
	previousContent := ""
	if raw, err := os.ReadFile(designAbs); err == nil {
		previousContent = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read existing design: %w", err)
	}
	prompt := buildMissionDirective(featureName, "", State{}) + "\n\n" + buildDesignPrompt(reqRel, designRel, feedback)
	validator := func(content string) error {
		if err := validateDesignDocument(content); err != nil {
			return err
		}
		return validateFeedbackIncorporation(content, previousContent, feedback)
	}
	designAgent := c.pickSpecAgent(agents.AgentArchitect, agents.AgentOrchestrator, agents.AgentEditor)
	if err := c.generateDocWithValidation(ctx, out, wsRel, featureName, PhaseDesign, designAbs, designAgent, prompt, validator); err != nil {
		return err
	}
	c.mu.Lock()
	latest, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	latest.Phase = PhaseDesign
	setDocumentReadyState(&latest)
	latest.Active = true
	if err := writeStateAtomic(path, latest); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	if latest.ExecutionMode == ExecutionModeAutonomous {
		c.emitStatus(out, wsRel, PhaseDesign, featureName, "Design ready. Generating tasks.")
		return c.generateTasks(ctx, out, workspaceRoot, wsRel, featureName, "")
	}
	if strings.TrimSpace(feedback) != "" {
		c.emitStatus(out, wsRel, PhaseDesign, featureName, "Feedback applied to design.md. Design ready. Press Y to approve or N to revise.")
	} else {
		c.emitStatus(out, wsRel, PhaseDesign, featureName, "Design ready. Press Y to approve or N to revise.")
	}
	return nil
}

func (c *Controller) generateTasks(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName, feedback string) error {
	if _, err := c.beginDocumentPhase(workspaceRoot, wsRel, featureName, PhaseTasks); err != nil {
		return err
	}
	c.emitStatus(out, wsRel, PhaseTasks, featureName, "Generating tasks.")
	reqAbs := requirementsPath(workspaceRoot, featureName)
	designAbs := designPath(workspaceRoot, featureName)
	tasksAbs := tasksPath(workspaceRoot, featureName)
	reqRel, _ := filepath.Rel(workspaceRoot, reqAbs)
	designRel, _ := filepath.Rel(workspaceRoot, designAbs)
	tasksRel, _ := filepath.Rel(workspaceRoot, tasksAbs)
	reqRel = filepath.ToSlash(reqRel)
	designRel = filepath.ToSlash(designRel)
	tasksRel = filepath.ToSlash(tasksRel)
	if err := ensureFileExists(tasksAbs); err != nil {
		return err
	}
	previousContent := ""
	if raw, err := os.ReadFile(tasksAbs); err == nil {
		previousContent = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read existing tasks: %w", err)
	}
	requireBootstrap, bootstrapSummary := detectWorkspaceBootstrapNeeds(workspaceRoot)
	prompt := buildMissionDirective(featureName, "", State{}) + "\n\n" + buildTasksPrompt(reqRel, designRel, tasksRel, feedback, requireBootstrap, bootstrapSummary)
	validator := func(content string) error {
		if err := validateTasksDocument(content); err != nil {
			return err
		}
		if requireBootstrap {
			if err := validateTasksIncludeBootstrap(content); err != nil {
				return err
			}
		}
		return validateFeedbackIncorporation(content, previousContent, feedback)
	}
	tasksAgent := c.pickSpecAgent(agents.AgentArchitect, agents.AgentEditor, agents.AgentOrchestrator)
	if err := c.generateDocWithValidation(ctx, out, wsRel, featureName, PhaseTasks, tasksAbs, tasksAgent, prompt, validator); err != nil {
		return err
	}
	c.mu.Lock()
	latest, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	latest.Phase = PhaseTasks
	setDocumentReadyState(&latest)
	latest.Active = true
	if err := writeStateAtomic(path, latest); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	if _, err := c.syncTaskGraphFromMarkdown(workspaceRoot, featureName); err != nil {
		return err
	}
	if latest.ExecutionMode == ExecutionModeAutonomous {
		c.emitStatus(out, wsRel, PhaseTasks, featureName, "Task graph ready. Starting autonomous execution.")
		return c.executeAutonomousTasksLoop(ctx, out, workspaceRoot, wsRel, featureName)
	}
	if strings.TrimSpace(feedback) != "" {
		c.emitStatus(out, wsRel, PhaseTasks, featureName, "Feedback applied to tasks.md. Tasks ready. Press Y to approve or N to revise.")
	} else {
		c.emitStatus(out, wsRel, PhaseTasks, featureName, "Tasks ready. Press Y to approve or N to revise.")
	}
	return nil
}

func (c *Controller) generateDocWithValidation(
	ctx context.Context,
	out chan<- runtime.Event,
	workspaceRel string,
	featureName string,
	phase Phase,
	docAbsPath string,
	agentID string,
	prompt string,
	validator func(string) error,
) error {
	workspaceRoot, _, err := resolveWorkspaceRoot(c.repoRoot, workspaceRel)
	if err != nil {
		return err
	}
	docRel, err := filepath.Rel(workspaceRoot, docAbsPath)
	if err != nil {
		return fmt.Errorf("resolve document path: %w", err)
	}
	docRel = filepath.ToSlash(docRel)
	writePrefix := specDocWritePrefix(featureName)
	basePrompt := strings.TrimSpace(prompt)

	var lastErr error
	for attempt := 1; attempt <= c.maxDocValidationRepairs; attempt++ {
		c.logDebug(
			"spec_doc_generation_attempt",
			logging.F("workspace", workspaceRel),
			logging.F("feature", featureName),
			logging.F("phase", phase),
			logging.F("attempt", attempt),
			logging.F("prompt_len", len(prompt)),
			logging.F("doc", docRel),
		)
		runCfg := agentRunConfig{
			writeScopePrefixes:        []string{specDocWritePrefix(featureName)},
			autoReflect:               false,
			disableDelegation:         agentID != agents.AgentOrchestrator,
			autoApprovePatches:        true,
			autoApproveSensitiveTools: false,
		}
		if _, err := c.runAgentWithConfig(ctx, out, workspaceRel, agentID, prompt, runCfg); err != nil {
			lastErr = err
			c.logDebug(
				"spec_doc_generation_error",
				logging.F("workspace", workspaceRel),
				logging.F("feature", featureName),
				logging.F("phase", phase),
				logging.F("attempt", attempt),
				logging.F("err", err),
			)
			c.emitStatus(out, workspaceRel, phase, featureName, fmt.Sprintf("generation failed (attempt %d/%d): %v", attempt, c.maxDocValidationRepairs, err))
			prompt = buildDocRepairPrompt(phase, basePrompt, docRel, writePrefix, err, attempt)
			continue
		}
		raw, err := os.ReadFile(docAbsPath)
		if err != nil {
			lastErr = fmt.Errorf("read generated document: %w", err)
			c.logDebug(
				"spec_doc_read_error",
				logging.F("workspace", workspaceRel),
				logging.F("feature", featureName),
				logging.F("phase", phase),
				logging.F("attempt", attempt),
				logging.F("err", lastErr),
			)
			continue
		}
		c.logDebug(
			"spec_doc_generated",
			logging.F("workspace", workspaceRel),
			logging.F("feature", featureName),
			logging.F("phase", phase),
			logging.F("attempt", attempt),
			logging.F("bytes", len(raw)),
		)
		if err := validator(string(raw)); err != nil {
			lastErr = err
			c.logDebug(
				"spec_doc_validation_error",
				logging.F("workspace", workspaceRel),
				logging.F("feature", featureName),
				logging.F("phase", phase),
				logging.F("attempt", attempt),
				logging.F("err", err),
			)
			c.emitStatus(out, workspaceRel, phase, featureName, fmt.Sprintf("validation failed (attempt %d/%d): %v", attempt, c.maxDocValidationRepairs, err))
			prompt = buildDocRepairPrompt(phase, basePrompt, docRel, writePrefix, err, attempt)
			continue
		}
		c.logDebug(
			"spec_doc_validation_ok",
			logging.F("workspace", workspaceRel),
			logging.F("feature", featureName),
			logging.F("phase", phase),
			logging.F("attempt", attempt),
		)
		return nil
	}
	return c.markFailedByName(workspaceRel, featureName, phase, fmt.Errorf("document generation failed: %w", lastErr))
}

func buildDocRepairPrompt(phase Phase, basePrompt, docRel, writePrefix string, cause error, attempt int) string {
	var b strings.Builder
	b.WriteString(basePrompt)
	b.WriteString("\n\n---\n")
	b.WriteString(fmt.Sprintf("REPAIR MODE (attempt %d): previous output invalid or failed.\n", attempt))
	b.WriteString("Latest error:\n")
	b.WriteString(strings.TrimSpace(fmt.Sprintf("%v", cause)))
	b.WriteString("\n\nHard requirements for this retry:\n")
	b.WriteString("- Perform exactly one write_file call that overwrites this exact file: ")
	b.WriteString(docRel)
	b.WriteString(" (create_dirs=true, overwrite=true).\n")
	b.WriteString("- Return only JSON envelopes (no plain text, no markdown code fences).\n")
	b.WriteString("- One envelope per assistant reply; this retry is multi-turn (write_file turn, then final turn).\n")
	b.WriteString("- The first envelope in this retry must be that write_file tool_call.\n")
	b.WriteString("- Do not emit final before write_file succeeds.\n")
	b.WriteString("- Never output meta/protocol chatter like \"Invalid input\", \"Understood\", or \"Protocol violation\".\n")
	b.WriteString("- Do not create or modify any other file.\n")
	b.WriteString("- Do not write under prompts/.\n")
	b.WriteString("- You must only write inside ")
	b.WriteString(writePrefix)
	b.WriteString(".\n")
	switch phase {
	case PhaseRequirements:
		b.WriteString("- Ensure requirements follow the exact template and include at least 7 requirement sections.\n")
		b.WriteString("- Each requirement must include User Story and at least 3 EARS SHALL criteria.\n")
	case PhaseDesign:
		b.WriteString("- Ensure design includes all required sections with deep implementation details.\n")
		b.WriteString("- Components and Interfaces must include at least 3 component subsections (### headings).\n")
		b.WriteString("- Testing Strategy must explicitly cover unit, integration, and e2e.\n")
	case PhaseTasks:
		b.WriteString("- tasks.md must start with '# Implementation Plan'.\n")
		b.WriteString("- Use only checkbox numbered lines in canonical format: '- [ ] 1. ...' and '- [ ] 1.1 ...'.\n")
		b.WriteString("- Include at least 12 coding tasks, each with implementation detail bullets and '_Requirements: ..._' line.\n")
		b.WriteString("- Include at least 6 real subtask checkbox lines numbered like 1.1, 1.2, 2.1.\n")
		b.WriteString("- Include [parallel:<group>] tags for independent tasks.\n")
		b.WriteString("- Deployment/config/build tasks are allowed; do not include marketing, user training, UAT, or manual user-testing tasks.\n")
		errText := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", cause)))
		switch {
		case strings.Contains(errText, "invalid requirements reference format"), strings.Contains(errText, "missing requirements reference"):
			b.WriteString("- Every task block must include a requirements line in this exact form: '  - _Requirements: 1, 2.3_'.\n")
			b.WriteString("- Requirements references may use top-level numbers (1, 2) and dotted numbers (2.3), comma-separated.\n")
		case strings.Contains(errText, "at least 6 subtasks"):
			b.WriteString("- Rewrite the task list into a mixed hierarchy with parent tasks and checkbox subtasks.\n")
			b.WriteString("- The file must literally contain numbered checkbox lines like '- [ ] 1.1 ...' and '- [ ] 2.1 ...'.\n")
		case strings.Contains(errText, "non-coding activity"):
			b.WriteString("- Remove non-coding work items such as marketing, training, UAT, and manual user testing.\n")
		}
	}
	b.WriteString("After write_file succeeds, return final envelope.\n")
	return b.String()
}

func (c *Controller) executeTasksLoop(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName string) error {
	c.mu.Lock()
	st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	st.Active = true
	st.Phase = PhaseExecuting
	st.AwaitingClarificationQA = false
	st.AwaitingApproval = false
	st.AwaitingFeedback = false
	st.AwaitingStartConfirmation = false
	if err := writeStateAtomic(path, st); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	reqAbs := requirementsPath(workspaceRoot, featureName)
	designAbs := designPath(workspaceRoot, featureName)
	tasksAbs := tasksPath(workspaceRoot, featureName)
	reqRel, _ := filepath.Rel(workspaceRoot, reqAbs)
	designRel, _ := filepath.Rel(workspaceRoot, designAbs)
	tasksRel, _ := filepath.Rel(workspaceRoot, tasksAbs)
	reqRel = filepath.ToSlash(reqRel)
	designRel = filepath.ToSlash(designRel)
	tasksRel = filepath.ToSlash(tasksRel)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		raw, err := os.ReadFile(tasksAbs)
		if err != nil {
			return c.markFailed(workspaceRoot, wsRel, featureName, PhaseExecuting, fmt.Errorf("read tasks.md: %w", err))
		}
		content := string(raw)
		if err := validateTasksDocument(content); err != nil {
			return c.markFailed(workspaceRoot, wsRel, featureName, PhaseExecuting, err)
		}
		items, _ := parseTaskItems(content)
		pending := pendingTasksOrdered(items)
		inProgress := inProgressTasks(items)
		if len(pending) == 0 {
			if len(inProgress) > 0 {
				for _, it := range inProgress {
					if err := setTaskStatus(tasksAbs, it.Number, taskNotStarted); err != nil {
						return c.markFailed(workspaceRoot, wsRel, featureName, PhaseExecuting, err)
					}
				}
				c.emitStatus(
					out,
					wsRel,
					PhaseExecuting,
					featureName,
					fmt.Sprintf("Recovered %d stale in-progress task marker(s); resuming execution.", len(inProgress)),
				)
				continue
			}
			c.mu.Lock()
			latest, wfPath, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
			if err != nil {
				c.mu.Unlock()
				return err
			}
			latest.Phase = PhaseCompleted
			latest.Active = false
			latest.CurrentTaskID = ""
			latest.AwaitingClarificationQA = false
			latest.AwaitingStartConfirmation = false
			if err := writeStateAtomic(wfPath, latest); err != nil {
				c.mu.Unlock()
				return err
			}
			c.mu.Unlock()
			c.emitStatus(out, wsRel, PhaseCompleted, featureName, "All tasks completed.")
			return nil
		}
		batch := selectExecutionBatch(items)
		if len(batch) == 0 {
			return c.markFailed(
				workspaceRoot,
				wsRel,
				featureName,
				PhaseExecuting,
				fmt.Errorf("internal: pending tasks exist but no execution batch was selected"),
			)
		}

		for _, task := range batch {
			if err := setTaskStatus(tasksAbs, task.Number, taskInProgress); err != nil {
				return c.markFailed(workspaceRoot, wsRel, featureName, PhaseExecuting, err)
			}
		}
		c.mu.Lock()
		latest, wfPath, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
		if err != nil {
			c.mu.Unlock()
			return err
		}
		latest.CurrentTaskID = joinTaskNumbers(batch)
		if latest.TaskAttempts == nil {
			latest.TaskAttempts = make(map[string]int)
		}
		if err := writeStateAtomic(wfPath, latest); err != nil {
			c.mu.Unlock()
			return err
		}
		c.mu.Unlock()

		if len(batch) == 1 {
			c.emitStatus(out, wsRel, PhaseExecuting, featureName, fmt.Sprintf("Executing task %s: %s", batch[0].Number, batch[0].Title))
		} else {
			group := strings.TrimSpace(batch[0].ParallelGroup)
			if group == "" {
				group = "batch"
			}
			c.emitStatus(out, wsRel, PhaseExecuting, featureName, fmt.Sprintf("Executing parallel tasks [%s]: %s", group, joinTaskNumbers(batch)))
		}
		results := c.runTaskBatch(ctx, out, workspaceRoot, wsRel, featureName, agents.AgentEditor, reqRel, designRel, tasksRel, batch)

		succeeded := make([]string, 0, len(results))
		failed := make([]taskRunResult, 0)
		for _, res := range results {
			if res.Err != nil {
				failed = append(failed, res)
				if err := setTaskStatus(tasksAbs, res.Task.Number, taskNotStarted); err != nil {
					return c.markFailed(workspaceRoot, wsRel, featureName, PhaseExecuting, err)
				}
				continue
			}
			if err := setTaskStatus(tasksAbs, res.Task.Number, taskDone); err != nil {
				return c.markFailed(workspaceRoot, wsRel, featureName, PhaseExecuting, err)
			}
			succeeded = append(succeeded, res.Task.Number)
			c.emitStatus(out, wsRel, PhaseExecuting, featureName, fmt.Sprintf("Completed task %s", res.Task.Number))
		}

		c.mu.Lock()
		latest, wfPath, err = c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
		if err == nil {
			for _, taskNum := range succeeded {
				delete(latest.TaskAttempts, taskNum)
			}
			if len(failed) == 0 {
				latest.LastError = ""
			} else {
				latest.LastError = failed[0].Err.Error()
			}
			latest.CurrentTaskID = ""
			_ = writeStateAtomic(wfPath, latest)
		}
		c.mu.Unlock()
		if len(failed) > 0 {
			return c.markFailed(
				workspaceRoot,
				wsRel,
				featureName,
				PhaseStopped,
				fmt.Errorf("task batch failed: %s", summarizeTaskFailures(failed)),
			)
		}
	}
}

type taskRunResult struct {
	Task taskItem
	Err  error
}

func (c *Controller) runTaskBatch(
	ctx context.Context,
	out chan<- runtime.Event,
	workspaceRoot, wsRel, featureName string,
	agentID string,
	reqRel, designRel, tasksRel string,
	batch []taskItem,
) []taskRunResult {
	if len(batch) == 0 {
		return nil
	}
	workers := c.maxParallelTaskWorkers
	c.mu.Lock()
	if c.maxParallelSpawnByAgent != nil {
		if perAgent := c.maxParallelSpawnByAgent[strings.TrimSpace(agentID)]; perAgent > 0 && perAgent < workers {
			workers = perAgent
		}
	}
	c.mu.Unlock()
	if workers <= 0 {
		workers = 1
	}
	if workers > len(batch) {
		workers = len(batch)
	}

	sem := make(chan struct{}, workers)
	results := make(chan taskRunResult, len(batch))
	var wg sync.WaitGroup
	for _, task := range batch {
		task := task
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			err := c.runTaskWithRetry(ctx, out, workspaceRoot, wsRel, featureName, reqRel, designRel, tasksRel, task)
			results <- taskRunResult{Task: task, Err: err}
		}()
	}
	wg.Wait()
	close(results)

	outResults := make([]taskRunResult, 0, len(batch))
	for res := range results {
		outResults = append(outResults, res)
	}
	sort.Slice(outResults, func(i, j int) bool {
		return compareTaskNumber(outResults[i].Task.Number, outResults[j].Task.Number) < 0
	})
	return outResults
}

func (c *Controller) runTaskWithRetry(
	ctx context.Context,
	out chan<- runtime.Event,
	workspaceRoot, wsRel, featureName string,
	reqRel, designRel, tasksRel string,
	task taskItem,
) error {
	c.mu.Lock()
	latest, _, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	attempts := 0
	if err == nil && latest.TaskAttempts != nil {
		attempts = latest.TaskAttempts[task.Number]
	}
	c.mu.Unlock()

	var lastErr error
	for attempts < c.maxTaskAttemptsPerTask {
		attempts++
		reqAbs := filepath.Join(workspaceRoot, filepath.FromSlash(reqRel))
		designAbs := filepath.Join(workspaceRoot, filepath.FromSlash(designRel))
		reqRaw, reqErr := os.ReadFile(reqAbs)
		if reqErr != nil {
			return fmt.Errorf("read requirements reference %s: %w", reqRel, reqErr)
		}
		designRaw, designErr := os.ReadFile(designAbs)
		if designErr != nil {
			return fmt.Errorf("read design reference %s: %w", designRel, designErr)
		}
		if strings.TrimSpace(string(reqRaw)) == "" {
			return fmt.Errorf("requirements reference %s is empty", reqRel)
		}
		if strings.TrimSpace(string(designRaw)) == "" {
			return fmt.Errorf("design reference %s is empty", designRel)
		}
		reqRef := compactTaskReference(string(reqRaw), 3500, 1200)
		designRef := compactTaskReference(string(designRaw), 3500, 1200)
		prompt := buildTaskExecutionPrompt(
			reqRel,
			reqRef,
			designRel,
			designRef,
			tasksRel,
			task,
			attempts,
			lastErr,
		)
		_, runErr := c.runAgent(
			ctx,
			out,
			wsRel,
			agents.AgentEditor,
			prompt,
			nil,
			nil,
			[]string{filepath.ToSlash(filepath.Join(".autopilot", "specs"))},
			false,
		)
		if runErr == nil {
			return nil
		}
		lastErr = runErr
		c.mu.Lock()
		latest, wfPath, lerr := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
		if lerr == nil {
			if latest.TaskAttempts == nil {
				latest.TaskAttempts = make(map[string]int)
			}
			latest.TaskAttempts[task.Number] = attempts
			latest.LastError = runErr.Error()
			_ = writeStateAtomic(wfPath, latest)
		}
		c.mu.Unlock()
		if attempts < c.maxTaskAttemptsPerTask {
			if delay := transientTaskRetryDelay(runErr); delay > 0 {
				c.emitStatus(
					out,
					wsRel,
					PhaseExecuting,
					featureName,
					fmt.Sprintf("Task %s hit transient model/provider failure; retrying in %s (%d/%d)", task.Number, delay.Round(time.Second), attempts, c.maxTaskAttemptsPerTask),
				)
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
				continue
			}
			c.emitStatus(
				out,
				wsRel,
				PhaseExecuting,
				featureName,
				fmt.Sprintf("Task %s failed; retrying (%d/%d)", task.Number, attempts, c.maxTaskAttemptsPerTask),
			)
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("unknown task execution error")
	}
	return fmt.Errorf("task %s failed after %d attempts: %w", task.Number, c.maxTaskAttemptsPerTask, lastErr)
}

func joinTaskNumbers(tasks []taskItem) string {
	if len(tasks) == 0 {
		return ""
	}
	out := make([]string, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, t.Number)
	}
	sort.Slice(out, func(i, j int) bool { return compareTaskNumber(out[i], out[j]) < 0 })
	return strings.Join(out, ", ")
}

func summarizeTaskFailures(failed []taskRunResult) string {
	if len(failed) == 0 {
		return ""
	}
	if len(failed) == 1 {
		return fmt.Sprintf("%s: %v", failed[0].Task.Number, failed[0].Err)
	}
	parts := make([]string, 0, len(failed))
	for _, item := range failed {
		parts = append(parts, fmt.Sprintf("%s", item.Task.Number))
	}
	sort.Slice(parts, func(i, j int) bool { return compareTaskNumber(parts[i], parts[j]) < 0 })
	return fmt.Sprintf("failed tasks %s", strings.Join(parts, ", "))
}

func reviewPendingMessage(phase Phase) string {
	switch phase {
	case PhaseRequirements:
		return "Requirements review is pending. Press Y to approve or N to request revision."
	case PhaseDesign:
		return "Design review is pending. Press Y to approve or N to request revision."
	case PhaseTasks:
		return "Tasks review is pending. Press Y to approve or N to request revision."
	case PhaseClarification:
		return "Clarification review is pending. Press Y to approve or N to request revision."
	default:
		return "Spec review is pending. Press Y to approve or N to request revision."
	}
}

func setDocumentReadyState(st *State) {
	if st == nil {
		return
	}
	st.AwaitingClarificationQA = false
	st.AwaitingFeedback = false
	st.AwaitingStartConfirmation = false
	st.AwaitingApproval = st.ExecutionMode != ExecutionModeAutonomous
}

func (c *Controller) beginDocumentPhase(workspaceRoot, wsRel, featureName string, phase Phase) (State, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		return State{}, err
	}
	st.Phase = phase
	st.Active = true
	st.LastError = ""
	st.AwaitingClarificationQA = false
	st.AwaitingApproval = false
	st.AwaitingFeedback = false
	st.AwaitingStartConfirmation = false
	if err := writeStateAtomic(path, st); err != nil {
		return State{}, err
	}
	return st, nil
}

func (c *Controller) pickSpecAgent(preferred ...string) string {
	for _, id := range preferred {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if c.rt != nil && c.rt.HasAgent(id) {
			return id
		}
	}
	if len(preferred) > 0 {
		return strings.TrimSpace(preferred[0])
	}
	return agents.AgentOrchestrator
}

type agentRunConfig struct {
	history                   []models.Message
	writeScopePrefixes        []string
	blockedWritePrefixes      []string
	disableTools              bool
	autoReflect               bool
	disableDelegation         bool
	autoApprovePatches        bool
	autoApproveSensitiveTools bool
}

func (c *Controller) runAgent(
	ctx context.Context,
	out chan<- runtime.Event,
	workspaceRel, agentID, prompt string,
	history []models.Message,
	writeScopePrefixes []string,
	blockedWritePrefixes []string,
	disableTools bool,
) (string, error) {
	return c.runAgentWithConfig(ctx, out, workspaceRel, agentID, prompt, agentRunConfig{
		history:              history,
		writeScopePrefixes:   writeScopePrefixes,
		blockedWritePrefixes: blockedWritePrefixes,
		disableTools:         disableTools,
		autoReflect:          false,
		disableDelegation:    true,
		autoApprovePatches:   true,
	})
}

func (c *Controller) runAgentWithConfig(
	ctx context.Context,
	out chan<- runtime.Event,
	workspaceRel, agentID, prompt string,
	cfg agentRunConfig,
) (string, error) {
	c.logDebug(
		"spec_run_agent_start",
		logging.F("workspace", workspaceRel),
		logging.F("agent", agentID),
		logging.F("prompt_len", len(prompt)),
		logging.F("history_len", len(cfg.history)),
		logging.F("disable_tools", cfg.disableTools),
		logging.F("auto_reflect", cfg.autoReflect),
		logging.F("disable_delegation", cfg.disableDelegation),
		logging.F("write_scope_count", len(cfg.writeScopePrefixes)),
		logging.F("blocked_write_scope_count", len(cfg.blockedWritePrefixes)),
	)
	patchDecisions := make(chan runtime.PatchDecision, 16)
	toolApprovals := make(chan runtime.ToolApproval, 16)
	events, err := c.rt.RunSession(ctx, runtime.SessionParams{
		UserInput:            prompt,
		AgentID:              agentID,
		Workspace:            workspaceRel,
		History:              cfg.history,
		PatchDecisions:       patchDecisions,
		ToolApprovals:        toolApprovals,
		AutoRoute:            false,
		AutoReflect:          cfg.autoReflect,
		DisableDelegation:    cfg.disableDelegation,
		DisableTools:         cfg.disableTools,
		WriteScopePrefixes:   cfg.writeScopePrefixes,
		BlockedWritePrefixes: cfg.blockedWritePrefixes,
	})
	if err != nil {
		c.logDebug(
			"spec_run_agent_start_error",
			logging.F("workspace", workspaceRel),
			logging.F("agent", agentID),
			logging.F("err", err),
		)
		return "", err
	}
	final := ""
	eventCount := 0
	doneSeen := false
	for ev := range events {
		eventCount++
		switch ev.Type {
		case runtime.EventTypePatchPreview:
			if cfg.autoApprovePatches && strings.TrimSpace(ev.PatchID) != "" {
				patchDecisions <- runtime.PatchDecision{ID: ev.PatchID, Approve: true}
			}
		case runtime.EventTypeToolConfirm:
			if strings.TrimSpace(ev.ConfirmID) != "" {
				approve := cfg.autoApproveSensitiveTools
				toolApprovals <- runtime.ToolApproval{ID: ev.ConfirmID, Tool: ev.ToolName, Approve: approve}
			}
		}
		if out != nil {
			out <- ev
		}
		if ev.Type == runtime.EventTypeDone {
			final = strings.TrimSpace(ev.Content)
			doneSeen = true
		}
		if ev.Type == runtime.EventTypeError {
			if ev.Err != nil {
				c.logDebug(
					"spec_run_agent_error_event",
					logging.F("workspace", workspaceRel),
					logging.F("agent", agentID),
					logging.F("event_count", eventCount),
					logging.F("done_seen", doneSeen),
					logging.F("err", ev.Err),
				)
				return "", ev.Err
			}
			c.logDebug(
				"spec_run_agent_error_event",
				logging.F("workspace", workspaceRel),
				logging.F("agent", agentID),
				logging.F("event_count", eventCount),
				logging.F("done_seen", doneSeen),
				logging.F("err", "session failed"),
			)
			return "", fmt.Errorf("session failed")
		}
	}
	if final == "" {
		err := fmt.Errorf("session returned empty final content")
		c.logDebug(
			"spec_run_agent_empty_final",
			logging.F("workspace", workspaceRel),
			logging.F("agent", agentID),
			logging.F("event_count", eventCount),
			logging.F("done_seen", doneSeen),
		)
		return "", err
	}
	c.logDebug(
		"spec_run_agent_done",
		logging.F("workspace", workspaceRel),
		logging.F("agent", agentID),
		logging.F("event_count", eventCount),
		logging.F("done_seen", doneSeen),
		logging.F("final_len", len(final)),
	)
	return final, nil
}

func (c *Controller) runClarification(
	ctx context.Context,
	out chan<- runtime.Event,
	workspaceRel string,
	initialPrompt string,
	previousSummary string,
	feedback string,
) (string, error) {
	c.logDebug(
		"spec_clarification_run_start",
		logging.F("workspace", workspaceRel),
		logging.F("initial_prompt_len", len(strings.TrimSpace(initialPrompt))),
		logging.F("previous_summary_len", len(strings.TrimSpace(previousSummary))),
		logging.F("feedback_len", len(strings.TrimSpace(feedback))),
	)
	prompt := buildClarificationPrompt(initialPrompt, previousSummary, feedback)
	final, err := c.runAgent(ctx, nil, workspaceRel, agents.AgentOrchestrator, prompt, nil, nil, nil, true)
	if err == nil {
		c.logDebug(
			"spec_clarification_run_done",
			logging.F("workspace", workspaceRel),
			logging.F("source", "model"),
			logging.F("final_len", len(strings.TrimSpace(final))),
		)
		return final, nil
	}
	if !isDelegationDisabledErr(err) {
		if !isClarificationDisallowedToolErr(err) {
			c.logDebug(
				"spec_clarification_run_error",
				logging.F("workspace", workspaceRel),
				logging.F("err", err),
			)
			return "", err
		}
		c.emitStatus(out, workspaceRel, PhaseClarification, "", "orchestrator emitted disallowed tool_call during clarification; using deterministic clarification fallback")
		c.logDebug(
			"spec_clarification_run_fallback",
			logging.F("workspace", workspaceRel),
			logging.F("reason", "disallowed_tool_call"),
			logging.F("err", err),
		)
		return synthesizeClarification(initialPrompt, previousSummary, feedback), nil
	}
	c.emitStatus(out, workspaceRel, PhaseClarification, "", "orchestrator attempted forbidden delegation; using deterministic clarification fallback")
	c.logDebug(
		"spec_clarification_run_fallback",
		logging.F("workspace", workspaceRel),
		logging.F("reason", "delegation_disabled"),
		logging.F("err", err),
	)
	return synthesizeClarification(initialPrompt, previousSummary, feedback), nil
}

func (c *Controller) suggestFeatureName(ctx context.Context, workspaceRel, initialPrompt string) string {
	fallback := slugifyFeatureName(initialPrompt)
	prompt := buildFeatureNamePrompt(initialPrompt)
	final, err := c.runAgent(ctx, nil, workspaceRel, agents.AgentOrchestrator, prompt, nil, nil, nil, true)
	if err != nil {
		c.logDebug(
			"spec_feature_name_fallback",
			logging.F("workspace", workspaceRel),
			logging.F("reason", "model_error"),
			logging.F("err", err),
			logging.F("fallback", fallback),
		)
		return fallback
	}
	candidate := featureNameCandidateFromModel(final)
	if candidate == "" {
		c.logDebug(
			"spec_feature_name_fallback",
			logging.F("workspace", workspaceRel),
			logging.F("reason", "empty_candidate"),
			logging.F("fallback", fallback),
		)
		return fallback
	}
	return candidate
}

func isDelegationDisabledErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(msg, "delegate_agent") && strings.Contains(msg, "disabled for this workflow")
}

func isClarificationDisallowedToolErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(msg, "tools are disabled for this workflow") ||
		(strings.Contains(msg, "tool") && strings.Contains(msg, "is not allowed"))
}

func specDocWritePrefix(featureName string) string {
	featureName = strings.TrimSpace(featureName)
	if featureName == "" {
		return filepath.ToSlash(filepath.Join(".autopilot", "specs"))
	}
	return filepath.ToSlash(filepath.Join(".autopilot", "specs", featureName))
}

func compactForStatus(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "(empty)"
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	out := strings.Join(lines, "\n")
	if len(out) > 1200 {
		return out[:1200] + "\n..."
	}
	return out
}

func boundedClarifiedSummary(s string) string {
	return compactTaskReference(s, 5000, 1200)
}

func compactTaskReference(content string, head, tail int) string {
	content = strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	if content == "" {
		return content
	}
	if head <= 0 {
		head = 3000
	}
	if tail < 0 {
		tail = 0
	}
	if len(content) <= head+tail+64 {
		return content
	}
	if tail == 0 {
		return strings.TrimSpace(content[:head]) + "\n...[truncated]"
	}
	if head > len(content) {
		head = len(content)
	}
	if tail > len(content)-head {
		tail = len(content) - head
	}
	return strings.TrimSpace(content[:head]) + "\n...[truncated]...\n" + strings.TrimSpace(content[len(content)-tail:])
}

var retryAfterSecondsPattern = regexp.MustCompile(`(?i)try again in\s+([0-9]+(?:\.[0-9]+)?)s`)

func isTransientWorkflowFailure(message string) bool {
	msg := strings.ToLower(strings.TrimSpace(message))
	if msg == "" {
		return false
	}
	for _, marker := range []string{
		"rate_limit_exceeded",
		"rate limit",
		"timeout",
		"context deadline exceeded",
		"context canceled",
		"stream ended without content",
		"all model targets failed",
		"connection refused",
		"connection reset",
		"connection closed",
		"broken pipe",
		"no such host",
		"network is unreachable",
		"temporary network",
		"tls handshake timeout",
		"i/o timeout",
		"dial tcp",
		"eof",
		"bad gateway",
		"service unavailable",
		"gateway timeout",
		" 502",
		" 503",
		" 504",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func transientTaskRetryDelay(err error) time.Duration {
	if err == nil {
		return 0
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	if msg == "" {
		return 0
	}
	if !isTransientWorkflowFailure(msg) {
		return 0
	}
	if m := retryAfterSecondsPattern.FindStringSubmatch(msg); len(m) > 1 {
		if sec, convErr := time.ParseDuration(strings.TrimSpace(m[1]) + "s"); convErr == nil {
			if sec < 1500*time.Millisecond {
				sec = 1500 * time.Millisecond
			}
			if sec > 8*time.Second {
				sec = 8 * time.Second
			}
			return sec + 250*time.Millisecond
		}
	}
	return 2 * time.Second
}

func detectWorkspaceBootstrapNeeds(workspaceRoot string) (bool, string) {
	indicatorFiles := map[string]struct{}{
		"package.json":        {},
		"go.mod":              {},
		"pyproject.toml":      {},
		"requirements.txt":    {},
		"pipfile":             {},
		"cargo.toml":          {},
		"pom.xml":             {},
		"build.gradle":        {},
		"build.gradle.kts":    {},
		"settings.gradle":     {},
		"settings.gradle.kts": {},
		"composer.json":       {},
		"gemfile":             {},
		"mix.exs":             {},
	}
	indicatorDirs := map[string]struct{}{
		"src":    {},
		"app":    {},
		"cmd":    {},
		"server": {},
		"client": {},
		"lib":    {},
	}
	codeExt := map[string]struct{}{
		".go": {}, ".js": {}, ".jsx": {}, ".ts": {}, ".tsx": {}, ".mjs": {}, ".cjs": {},
		".py": {}, ".rs": {}, ".java": {}, ".kt": {}, ".cs": {}, ".swift": {}, ".cpp": {}, ".c": {},
		".php": {}, ".rb": {}, ".scala": {}, ".svelte": {}, ".vue": {},
	}
	ignoredDirs := map[string]struct{}{
		".autopilot": {}, ".git": {}, ".idea": {}, ".vscode": {},
		"node_modules": {}, "vendor": {}, "dist": {}, "build": {}, "coverage": {},
	}

	const maxDepth = 2
	evidence := make([]string, 0, 6)
	seen := map[string]struct{}{}

	addEvidence := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		evidence = append(evidence, v)
	}

	_ = filepath.WalkDir(workspaceRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(workspaceRoot, path)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		depth := strings.Count(rel, "/")
		nameLower := strings.ToLower(d.Name())
		if d.IsDir() {
			if _, skip := ignoredDirs[nameLower]; skip {
				return filepath.SkipDir
			}
			if depth > maxDepth {
				return filepath.SkipDir
			}
			if _, ok := indicatorDirs[nameLower]; ok {
				addEvidence(rel + "/")
			}
			return nil
		}
		if depth > maxDepth || strings.HasPrefix(rel, ".autopilot/") {
			return nil
		}
		if _, ok := indicatorFiles[nameLower]; ok {
			addEvidence(rel)
		}
		if _, ok := codeExt[strings.ToLower(filepath.Ext(nameLower))]; ok {
			addEvidence(rel)
		}
		return nil
	})

	if len(evidence) == 0 {
		return true, "workspace appears uninitialized (no manifest/source indicators found in top-level scan)"
	}
	sort.Strings(evidence)
	if len(evidence) > 5 {
		evidence = evidence[:5]
	}
	return false, fmt.Sprintf("workspace appears initialized (detected: %s)", strings.Join(evidence, ", "))
}

func (c *Controller) loadFeatureStateLocked(workspaceRoot, wsRel string) (State, string, error) {
	preferred := c.selectedFeatureByWS[wsRel]
	st, path, err := discoverFeatureState(workspaceRoot, preferred)
	if err != nil {
		return State{}, "", err
	}
	if path == "" {
		return State{}, "", fmt.Errorf("no active spec workflow found")
	}
	if st.Workspace == "" {
		st.Workspace = wsRel
	}
	if strings.TrimSpace(st.FeatureName) == "" {
		st.FeatureName = filepath.Base(filepath.Dir(path))
	}
	c.selectedFeatureByWS[wsRel] = st.FeatureName
	return st, path, nil
}

func (c *Controller) loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName string) (State, string, error) {
	path := workflowPath(workspaceRoot, featureName)
	st, err := readState(path)
	if err != nil {
		return State{}, "", err
	}
	if st.Workspace == "" {
		st.Workspace = wsRel
	}
	if st.FeatureName == "" {
		st.FeatureName = featureName
	}
	c.selectedFeatureByWS[wsRel] = st.FeatureName
	return st, path, nil
}

func (c *Controller) markFailed(workspaceRoot, wsRel, featureName string, phase Phase, err error) error {
	return c.markFailedByName(wsRel, featureName, phase, err)
}

func (c *Controller) markFailedByName(wsRel, featureName string, phase Phase, err error) error {
	if err == nil {
		return nil
	}
	workspaceRoot, _, rerr := resolveWorkspaceRoot(c.repoRoot, wsRel)
	if rerr != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st, path, lerr := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if lerr == nil {
		st.Active = true
		st.Phase = PhaseStopped
		st.AwaitingApproval = false
		st.AwaitingClarificationQA = false
		st.AwaitingFeedback = false
		st.AwaitingStartConfirmation = false
		st.LastError = err.Error()
		_ = writeStateAtomic(path, st)
	}
	c.logWarn("spec_failed", logging.F("workspace", wsRel), logging.F("feature", featureName), logging.F("phase", phase), logging.F("err", err))
	return err
}

package specflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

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
	maxTaskAttemptsPerTask  int
	maxParallelTaskWorkers  int
	maxParallelSpawnByAgent map[string]int
	maxDocValidationRepairs int
}

func NewController(rt *runtime.Runtime, repoRoot string, logger *logging.Logger) *Controller {
	return &Controller{
		rt:                      rt,
		repoRoot:                repoRoot,
		logger:                  logger,
		armedByWorkspace:        make(map[string]bool),
		selectedFeatureByWS:     make(map[string]string),
		runningOpByWorkspace:    make(map[string]bool),
		maxTaskAttemptsPerTask:  3,
		maxParallelTaskWorkers:  3,
		maxParallelSpawnByAgent: map[string]int{agents.AgentEditor: 2},
		maxDocValidationRepairs: 2,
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

func (c *Controller) emitStatus(out chan<- runtime.Event, phase Phase, feature string, message string) {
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
}

func (c *Controller) runOperation(ctx context.Context, workspace string, fn func(chan<- runtime.Event) error) (<-chan runtime.Event, error) {
	workspace = normalizeWorkspace(workspace)
	c.mu.Lock()
	if c.runningOpByWorkspace[workspace] {
		c.mu.Unlock()
		return nil, fmt.Errorf("a spec operation is already running for workspace %q", workspace)
	}
	c.runningOpByWorkspace[workspace] = true
	c.mu.Unlock()

	ch := make(chan runtime.Event, 64)
	go func() {
		defer close(ch)
		defer func() {
			c.mu.Lock()
			delete(c.runningOpByWorkspace, workspace)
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
		Version:      workflowVersion,
		Active:       false,
		Workspace:    wsRel,
		FeatureName:  featureName,
		Phase:        PhaseStopped,
		Mode:         RunModeUpdate,
		TaskAttempts: map[string]int{},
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
			Version:      workflowVersion,
			Workspace:    wsRel,
			Phase:        PhaseArmed,
			Mode:         RunModeNew,
			Armed:        true,
			TaskAttempts: map[string]int{},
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
		} else {
			featureName = preferred
		}
	}
	if featureName == "" {
		var allocErr error
		featureName, allocErr = allocateFeatureName(workspaceRoot, prompt)
		if allocErr != nil {
			c.mu.Unlock()
			return nil, allocErr
		}
	}
	if _, err := sanitizeFeatureName(featureName); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	c.selectedFeatureByWS[wsRel] = featureName
	statePath := workflowPath(workspaceRoot, featureName)
	st := State{
		Version:       workflowVersion,
		Active:        true,
		Workspace:     wsRel,
		FeatureName:   featureName,
		Phase:         PhaseClarification,
		Mode:          mode,
		InitialPrompt: prompt,
		TaskAttempts:  map[string]int{},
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
		st.ClarifiedSummary = strings.TrimSpace(final)
		st.Active = true
		st.Phase = PhaseClarification
		st.ClarificationQuestions = extractClarificationQuestions(st.ClarifiedSummary, prompt, "")
		st.ClarificationAnswers = map[string]string{}
		st.ClarificationQuestionIdx = 0
		st.AwaitingClarificationQA = len(st.ClarificationQuestions) > 0
		st.AwaitingApproval = !st.AwaitingClarificationQA
		st.AwaitingFeedback = false
		st.AwaitingStartConfirmation = false
		if err := writeStateAtomic(path, st); err != nil {
			c.mu.Unlock()
			return err
		}
		c.mu.Unlock()
		c.emitStatus(out, PhaseClarification, featureName, "Clarification draft:\n"+compactForStatus(st.ClarifiedSummary))
		if st.AwaitingClarificationQA {
			c.emitStatus(out, PhaseClarification, featureName, clarificationQuestionPrompt(st))
		} else {
			c.emitStatus(out, PhaseClarification, featureName, "Clarification ready. Press Y to approve or N to request revision.")
		}
		return nil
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
		switch {
		case st.Armed || st.Phase == PhaseArmed:
			c.emitStatus(out, PhaseArmed, st.FeatureName, "Spec mode is armed. Enter a prompt to start.")
			return nil
		case st.AwaitingClarificationQA:
			c.emitStatus(out, st.Phase, st.FeatureName, clarificationQuestionPrompt(st))
			return nil
		case st.AwaitingApproval:
			c.emitStatus(out, st.Phase, st.FeatureName, reviewPendingMessage(st.Phase))
			return nil
		case st.AwaitingFeedback:
			c.emitStatus(out, st.Phase, st.FeatureName, "Feedback pending. Enter a revision prompt.")
			return nil
		case st.AwaitingStartConfirmation:
			c.emitStatus(out, PhaseReadyToExecute, st.FeatureName, "Ready to execute tasks. Press Y to start development.")
			return nil
		case st.Phase == PhaseExecuting || st.Phase == PhaseStopped || st.Phase == PhaseReadyToExecute:
			return c.executeTasksLoop(ctx, out, workspaceRoot, wsRel, st.FeatureName)
		case st.Phase == PhaseCompleted:
			c.emitStatus(out, PhaseCompleted, st.FeatureName, "All tasks are completed.")
			return nil
		default:
			c.emitStatus(out, st.Phase, st.FeatureName, "No resumable action in current state.")
			return nil
		}
	})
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
		if st.AwaitingClarificationQA {
			return fmt.Errorf("clarification questions are still pending; answer the current question before approving")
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
			c.emitStatus(out, PhaseReadyToExecute, st.FeatureName, "Tasks approved. Press Y to start development or /spec stop to pause.")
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
	if st.AwaitingClarificationQA {
		return fmt.Errorf("clarification questions are pending; provide an answer first")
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
		if !st.AwaitingFeedback && !st.AwaitingApproval && !st.AwaitingClarificationQA {
			return fmt.Errorf("workflow is not waiting for feedback")
		}
		if st.AwaitingClarificationQA {
			return c.answerClarificationQuestion(out, workspaceRoot, wsRel, st, feedback)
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
			latest.ClarifiedSummary = strings.TrimSpace(final)
			latest.ClarificationQuestions = extractClarificationQuestions(latest.ClarifiedSummary, latest.InitialPrompt, feedback)
			latest.ClarificationAnswers = map[string]string{}
			latest.ClarificationQuestionIdx = 0
			latest.AwaitingClarificationQA = len(latest.ClarificationQuestions) > 0
			latest.AwaitingFeedback = false
			latest.AwaitingApproval = !latest.AwaitingClarificationQA
			if err := writeStateAtomic(path, latest); err != nil {
				c.mu.Unlock()
				return err
			}
			c.mu.Unlock()
			c.emitStatus(out, PhaseClarification, st.FeatureName, "Clarification draft:\n"+compactForStatus(latest.ClarifiedSummary))
			if latest.AwaitingClarificationQA {
				c.emitStatus(out, PhaseClarification, st.FeatureName, clarificationQuestionPrompt(latest))
			} else {
				c.emitStatus(out, PhaseClarification, st.FeatureName, "Clarification revised. Press Y to approve or N for more changes.")
			}
			return nil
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
	reqAbs := requirementsPath(workspaceRoot, featureName)
	reqRel, _ := filepath.Rel(workspaceRoot, reqAbs)
	reqRel = filepath.ToSlash(reqRel)
	if err := ensureFileExists(reqAbs); err != nil {
		return err
	}

	c.mu.Lock()
	st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	prompt := buildRequirementsPrompt(reqRel, st.ClarifiedSummary, fb)
	if err := c.generateDocWithValidation(ctx, out, wsRel, featureName, PhaseRequirements, reqAbs, agents.AgentPlanner, prompt, validateRequirementsDocument); err != nil {
		return err
	}
	c.emitStatus(out, PhaseRequirements, featureName, "Requirements ready. Press Y to approve or N to revise.")
	c.mu.Lock()
	latest, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	latest.Phase = PhaseRequirements
	latest.AwaitingClarificationQA = false
	latest.AwaitingApproval = true
	latest.AwaitingFeedback = false
	latest.AwaitingStartConfirmation = false
	latest.Active = true
	if err := writeStateAtomic(path, latest); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	return nil
}

func (c *Controller) generateDesign(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName, feedback string) error {
	reqAbs := requirementsPath(workspaceRoot, featureName)
	designAbs := designPath(workspaceRoot, featureName)
	reqRel, _ := filepath.Rel(workspaceRoot, reqAbs)
	designRel, _ := filepath.Rel(workspaceRoot, designAbs)
	reqRel = filepath.ToSlash(reqRel)
	designRel = filepath.ToSlash(designRel)
	if err := ensureFileExists(designAbs); err != nil {
		return err
	}
	prompt := buildDesignPrompt(reqRel, designRel, feedback)
	if err := c.generateDocWithValidation(ctx, out, wsRel, featureName, PhaseDesign, designAbs, agents.AgentPlanner, prompt, validateDesignDocument); err != nil {
		return err
	}
	c.emitStatus(out, PhaseDesign, featureName, "Design ready. Press Y to approve or N to revise.")
	c.mu.Lock()
	latest, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	latest.Phase = PhaseDesign
	latest.AwaitingClarificationQA = false
	latest.AwaitingApproval = true
	latest.AwaitingFeedback = false
	latest.AwaitingStartConfirmation = false
	latest.Active = true
	if err := writeStateAtomic(path, latest); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	return nil
}

func (c *Controller) generateTasks(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName, feedback string) error {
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
	prompt := buildTasksPrompt(reqRel, designRel, tasksRel, feedback)
	if err := c.generateDocWithValidation(ctx, out, wsRel, featureName, PhaseTasks, tasksAbs, agents.AgentPlanner, prompt, validateTasksDocument); err != nil {
		return err
	}
	c.emitStatus(out, PhaseTasks, featureName, "Tasks ready. Press Y to approve or N to revise.")
	c.mu.Lock()
	latest, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	latest.Phase = PhaseTasks
	latest.AwaitingClarificationQA = false
	latest.AwaitingApproval = true
	latest.AwaitingFeedback = false
	latest.AwaitingStartConfirmation = false
	latest.Active = true
	if err := writeStateAtomic(path, latest); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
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

	var lastErr error
	for attempt := 1; attempt <= c.maxDocValidationRepairs; attempt++ {
		if _, err := c.runAgent(ctx, out, workspaceRel, agentID, prompt, nil, []string{specDocWritePrefix(featureName)}, nil, false); err != nil {
			lastErr = err
			c.emitStatus(out, phase, featureName, fmt.Sprintf("generation failed (attempt %d/%d): %v", attempt, c.maxDocValidationRepairs, err))
			prompt = fmt.Sprintf(
				"Previous generation failed: %v. Overwrite and rewrite the whole file at %s using write_file only (overwrite=true, create_dirs=true). "+
					"You must only write inside %s and must not create or modify prompts/autopilot_spec.txt.",
				err,
				docRel,
				writePrefix,
			)
			continue
		}
		raw, err := os.ReadFile(docAbsPath)
		if err != nil {
			lastErr = fmt.Errorf("read generated document: %w", err)
			continue
		}
		if err := validator(string(raw)); err != nil {
			lastErr = err
			c.emitStatus(out, phase, featureName, fmt.Sprintf("validation failed (attempt %d/%d): %v", attempt, c.maxDocValidationRepairs, err))
			prompt = fmt.Sprintf(
				"The last %s is invalid: %v. Overwrite and rewrite the whole file at %s (write_file with overwrite=true, create_dirs=true) to satisfy all required sections and structure. "+
					"You must only write inside %s and must not create or modify prompts/autopilot_spec.txt.",
				phase,
				err,
				docRel,
				writePrefix,
			)
			continue
		}
		return nil
	}
	return c.markFailedByName(workspaceRel, featureName, phase, fmt.Errorf("document generation failed: %w", lastErr))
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
			c.emitStatus(out, PhaseCompleted, featureName, "All tasks completed.")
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
			c.emitStatus(out, PhaseExecuting, featureName, fmt.Sprintf("Executing task %s: %s", batch[0].Number, batch[0].Title))
		} else {
			group := strings.TrimSpace(batch[0].ParallelGroup)
			if group == "" {
				group = "batch"
			}
			c.emitStatus(out, PhaseExecuting, featureName, fmt.Sprintf("Executing parallel tasks [%s]: %s", group, joinTaskNumbers(batch)))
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
			c.emitStatus(out, PhaseExecuting, featureName, fmt.Sprintf("Completed task %s", res.Task.Number))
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
		prompt := buildTaskExecutionPrompt(reqRel, designRel, tasksRel, task, attempts, lastErr)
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
			c.emitStatus(
				out,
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

func (c *Controller) answerClarificationQuestion(out chan<- runtime.Event, workspaceRoot, wsRel string, st State, answer string) error {
	c.mu.Lock()
	latest, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, st.FeatureName)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if !latest.AwaitingClarificationQA || len(latest.ClarificationQuestions) == 0 {
		c.mu.Unlock()
		return fmt.Errorf("clarification is not waiting for a question answer")
	}
	if latest.ClarificationAnswers == nil {
		latest.ClarificationAnswers = make(map[string]string)
	}
	idx := latest.ClarificationQuestionIdx
	if idx < 0 {
		idx = 0
	}
	if idx >= len(latest.ClarificationQuestions) {
		idx = len(latest.ClarificationQuestions) - 1
	}
	question := strings.TrimSpace(latest.ClarificationQuestions[idx])
	if question == "" {
		question = fmt.Sprintf("Question %d", idx+1)
	}
	latest.ClarificationAnswers[question] = strings.TrimSpace(answer)
	latest.ClarificationQuestionIdx = idx + 1
	if latest.ClarificationQuestionIdx < len(latest.ClarificationQuestions) {
		if err := writeStateAtomic(path, latest); err != nil {
			c.mu.Unlock()
			return err
		}
		nextPrompt := clarificationQuestionPrompt(latest)
		c.mu.Unlock()
		c.emitStatus(out, PhaseClarification, latest.FeatureName, nextPrompt)
		return nil
	}
	latest.ClarifiedSummary = mergeClarificationWithAnswers(latest.ClarifiedSummary, latest)
	latest.AwaitingClarificationQA = false
	latest.AwaitingApproval = true
	latest.AwaitingFeedback = false
	latest.AwaitingStartConfirmation = false
	latest.Active = true
	if err := writeStateAtomic(path, latest); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	c.emitStatus(out, PhaseClarification, latest.FeatureName, "Clarification draft:\n"+compactForStatus(latest.ClarifiedSummary))
	c.emitStatus(out, PhaseClarification, latest.FeatureName, "Clarification complete. Press Y to approve or N to request revision.")
	return nil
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

func (c *Controller) runAgent(
	ctx context.Context,
	out chan<- runtime.Event,
	workspaceRel, agentID, prompt string,
	history []models.Message,
	writeScopePrefixes []string,
	blockedWritePrefixes []string,
	disableTools bool,
) (string, error) {
	events, err := c.rt.RunSession(ctx, runtime.SessionParams{
		UserInput:            prompt,
		AgentID:              agentID,
		Workspace:            workspaceRel,
		History:              history,
		AutoRoute:            false,
		AutoReflect:          false,
		DisableDelegation:    true,
		DisableTools:         disableTools,
		WriteScopePrefixes:   writeScopePrefixes,
		BlockedWritePrefixes: blockedWritePrefixes,
	})
	if err != nil {
		return "", err
	}
	final := ""
	for ev := range events {
		if out != nil {
			out <- ev
		}
		if ev.Type == runtime.EventTypeDone {
			final = strings.TrimSpace(ev.Content)
		}
		if ev.Type == runtime.EventTypeError {
			if ev.Err != nil {
				return "", ev.Err
			}
			return "", fmt.Errorf("session failed")
		}
	}
	if final == "" {
		return "", fmt.Errorf("session returned empty final content")
	}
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
	prompt := buildClarificationPrompt(initialPrompt, previousSummary, feedback)
	final, err := c.runAgent(ctx, nil, workspaceRel, agents.AgentOrchestrator, prompt, nil, nil, nil, true)
	if err == nil {
		return final, nil
	}
	if !isDelegationDisabledErr(err) {
		if !isClarificationDisallowedToolErr(err) {
			return "", err
		}
		c.emitStatus(out, PhaseClarification, "", "orchestrator emitted disallowed tool_call during clarification; using deterministic clarification fallback")
		return synthesizeClarification(initialPrompt, previousSummary, feedback), nil
	}
	c.emitStatus(out, PhaseClarification, "", "orchestrator attempted forbidden delegation; using deterministic clarification fallback")
	return synthesizeClarification(initialPrompt, previousSummary, feedback), nil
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

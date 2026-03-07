package specflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/logging"
	"autopilot/internal/runtime"
)

type autonomousTaskAttemptResult struct {
	Task          TaskNode
	EditorSummary string
	Err           error
}

func (c *Controller) autoApproveSensitiveTools() bool {
	switch strings.ToLower(strings.TrimSpace(c.options.ApprovalPolicy)) {
	case "auto", "escalation_only":
		return true
	default:
		return false
	}
}

func (c *Controller) syncTaskGraphFromMarkdown(workspaceRoot, featureName string) (TaskGraph, error) {
	raw, err := os.ReadFile(tasksPath(workspaceRoot, featureName))
	if err != nil {
		return TaskGraph{}, fmt.Errorf("read tasks.md: %w", err)
	}
	graph, err := deriveTaskGraph(workspaceRoot, featureName, string(raw))
	if err != nil {
		return TaskGraph{}, err
	}
	path := taskGraphPath(workspaceRoot, featureName)
	if err := writeTaskGraphAtomic(path, graph); err != nil {
		return TaskGraph{}, err
	}
	return graph, nil
}

func (c *Controller) recoverInterruptedAutonomousTasks(workspaceRoot, featureName string) (int, error) {
	graphPath := taskGraphPath(workspaceRoot, featureName)
	graph, err := readTaskGraph(graphPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	recovered := 0
	for i := range graph.Tasks {
		node := &graph.Tasks[i]
		switch node.Status {
		case TaskNodeInProgress, TaskNodeVerifying:
			node.Status = TaskNodeRepairing
			if strings.TrimSpace(node.ReopenReason) == "" {
				node.ReopenReason = "previous autonomous run ended before the task completed"
			}
			if err := setTaskStatus(tasksPath(workspaceRoot, featureName), node.Number, taskNotStarted); err != nil {
				return 0, err
			}
			recovered++
		}
	}
	if recovered == 0 {
		return 0, nil
	}
	if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
		return 0, err
	}
	return recovered, nil
}

func (c *Controller) reopenTransientBlockedAutonomousTasks(workspaceRoot, featureName string) (int, error) {
	graphPath := taskGraphPath(workspaceRoot, featureName)
	graph, err := readTaskGraph(graphPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	reopened := 0
	for i := range graph.Tasks {
		node := &graph.Tasks[i]
		if node.Status != TaskNodeBlocked {
			continue
		}
		if !isTransientWorkflowFailure(node.LastError) && !isTransientWorkflowFailure(node.ReopenReason) {
			continue
		}
		node.Status = TaskNodeRepairing
		node.Retries = 0
		node.LastError = ""
		if err := setTaskStatus(tasksPath(workspaceRoot, featureName), node.Number, taskNotStarted); err != nil {
			return 0, err
		}
		reopened++
	}
	if reopened == 0 {
		return 0, nil
	}
	if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
		return 0, err
	}
	return reopened, nil
}

func (c *Controller) prepareAutonomousResume(workspaceRoot, wsRel, featureName string) (bool, error) {
	recovered, err := c.recoverInterruptedAutonomousTasks(workspaceRoot, featureName)
	if err != nil {
		return false, err
	}
	c.mu.Lock()
	st, _, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		c.mu.Unlock()
		return false, err
	}
	pending := st.PendingEscalation
	lastError := st.LastError
	c.mu.Unlock()

	if pending == nil {
		return true, nil
	}
	if recovered == 0 && !isTransientWorkflowFailure(pending.Message) && !isTransientWorkflowFailure(lastError) {
		return false, nil
	}
	if isTransientWorkflowFailure(pending.Message) || isTransientWorkflowFailure(lastError) {
		if _, err := c.reopenTransientBlockedAutonomousTasks(workspaceRoot, featureName); err != nil {
			return false, err
		}
	}

	c.mu.Lock()
	st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		c.mu.Unlock()
		return false, err
	}
	st.PendingEscalation = nil
	st.LastError = ""
	if st.AutonomyState == AutonomyStateEscalationPending {
		st.AutonomyState = AutonomyStateRunning
	}
	if err := writeStateAtomic(path, st); err != nil {
		c.mu.Unlock()
		return false, err
	}
	c.mu.Unlock()
	return true, nil
}

func (c *Controller) executeAutonomousTasksLoop(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName string) error {
	if err := c.updateAutonomousState(workspaceRoot, wsRel, featureName, PhaseExecuting, AutonomyStateRunning, "", nil); err != nil {
		return err
	}
	recovered, err := c.recoverInterruptedAutonomousTasks(workspaceRoot, featureName)
	if err != nil {
		return err
	}
	if recovered > 0 {
		c.emitStatus(out, PhaseExecuting, featureName, fmt.Sprintf("Recovered %d interrupted autonomous task(s); resuming execution.", recovered))
	}

	graphPath := taskGraphPath(workspaceRoot, featureName)
	graph, err := readTaskGraph(graphPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		graph, err = c.syncTaskGraphFromMarkdown(workspaceRoot, featureName)
		if err != nil {
			return err
		}
	}
	c.emitStatus(out, PhaseExecuting, featureName, "Autonomous execution started.")

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		graph, err = readTaskGraph(graphPath)
		if err != nil {
			return err
		}
		if allTaskNodesDone(graph.Tasks) {
			if err := c.updateAutonomousState(workspaceRoot, wsRel, featureName, PhaseCompleted, AutonomyStateCompleted, "", nil); err != nil {
				return err
			}
			c.emitStatus(out, PhaseCompleted, featureName, "Autonomous mission completed.")
			return nil
		}

		batch := taskGraphNextReadyBatch(graph)
		if len(batch) == 0 {
			return c.raiseAutonomousEscalation(workspaceRoot, wsRel, featureName, "", "no ready tasks remain; task graph is blocked")
		}

		sort.Slice(batch, func(i, j int) bool { return compareTaskNumber(batch[i].Number, batch[j].Number) < 0 })
		for _, task := range batch {
			node := findTaskNode(&graph, task.ID)
			if node == nil {
				continue
			}
			node.Status = TaskNodeInProgress
			node.LastError = ""
			if err := setTaskStatus(tasksPath(workspaceRoot, featureName), task.Number, taskInProgress); err != nil {
				return err
			}
		}
		if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
			return err
		}
		if err := c.updateCurrentTask(workspaceRoot, wsRel, featureName, joinTaskNodeNumbers(batch)); err != nil {
			return err
		}
		c.emitStatus(out, PhaseExecuting, featureName, fmt.Sprintf("Running batch: %s", joinTaskNodeNumbers(batch)))

		results := c.runAutonomousTaskAttempts(ctx, out, workspaceRoot, wsRel, featureName, batch)
		if err := c.updateAutonomousState(workspaceRoot, wsRel, featureName, PhaseExecuting, AutonomyStateVerifying, "", nil); err != nil {
			return err
		}

		graph, err = readTaskGraph(graphPath)
		if err != nil {
			return err
		}
		for _, res := range results {
			node := findTaskNode(&graph, res.Task.ID)
			if node == nil {
				continue
			}
			if res.Err != nil {
				node.Retries++
				node.Status = TaskNodeRepairing
				node.LastError = res.Err.Error()
				node.ReopenReason = res.Err.Error()
				node.Evidence = append(node.Evidence, TaskEvidence{
					Role:      res.Task.AssignedRole,
					Summary:   res.Err.Error(),
					Status:    "error",
					CreatedAt: time.Now().UTC(),
				})
				if node.Retries >= c.maxTaskAttemptsPerTask {
					node.Status = TaskNodeBlocked
					if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
						return err
					}
					return c.raiseAutonomousEscalation(workspaceRoot, wsRel, featureName, node.ID, fmt.Sprintf("task %s exhausted retry budget: %s", node.Number, node.LastError))
				}
				if err := setTaskStatus(tasksPath(workspaceRoot, featureName), node.Number, taskNotStarted); err != nil {
					return err
				}
				continue
			}
			node.Evidence = append(node.Evidence, TaskEvidence{
				Role:      res.Task.AssignedRole,
				Summary:   res.EditorSummary,
				Status:    "implemented",
				CreatedAt: time.Now().UTC(),
			})
			node.Status = TaskNodeVerifying
		}
		if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
			return err
		}

		for _, res := range results {
			if res.Err != nil {
				continue
			}
			reopenReason, findings, evidence, verifyErr := c.verifyAutonomousTask(ctx, out, wsRel, featureName, res.Task, res.EditorSummary)
			graph, err = readTaskGraph(graphPath)
			if err != nil {
				return err
			}
			node := findTaskNode(&graph, res.Task.ID)
			if node == nil {
				continue
			}
			node.Evidence = append(node.Evidence, evidence...)
			node.LastError = ""
			if verifyErr != nil {
				node.Retries++
				node.Status = TaskNodeRepairing
				node.ReopenReason = verifyErr.Error()
				node.LastError = verifyErr.Error()
				if err := setTaskStatus(tasksPath(workspaceRoot, featureName), node.Number, taskNotStarted); err != nil {
					return err
				}
				if node.Retries >= c.maxTaskAttemptsPerTask {
					node.Status = TaskNodeBlocked
					if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
						return err
					}
					return c.raiseAutonomousEscalation(workspaceRoot, wsRel, featureName, node.ID, fmt.Sprintf("task %s failed verification too many times: %s", node.Number, verifyErr))
				}
			} else if reopenReason != "" {
				node.Retries++
				node.Status = TaskNodeRepairing
				node.ReopenReason = reopenReason
				node.LastError = reopenReason
				if err := setTaskStatus(tasksPath(workspaceRoot, featureName), node.Number, taskNotStarted); err != nil {
					return err
				}
				if node.Retries >= c.maxTaskAttemptsPerTask {
					node.Status = TaskNodeBlocked
					if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
						return err
					}
					return c.raiseAutonomousEscalation(workspaceRoot, wsRel, featureName, node.ID, fmt.Sprintf("task %s kept reopening: %s", node.Number, reopenReason))
				}
			} else {
				node.Status = TaskNodeDone
				node.ReopenReason = ""
				if err := setTaskStatus(tasksPath(workspaceRoot, featureName), node.Number, taskDone); err != nil {
					return err
				}
			}
			if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
				return err
			}
			if err := c.updateFindings(workspaceRoot, wsRel, featureName, findings); err != nil {
				return err
			}
		}

		if err := c.updateCurrentTask(workspaceRoot, wsRel, featureName, ""); err != nil {
			return err
		}
		if err := c.updateAutonomousState(workspaceRoot, wsRel, featureName, PhaseExecuting, AutonomyStateRunning, "", nil); err != nil {
			return err
		}
		c.emitStatus(out, PhaseExecuting, featureName, "Batch complete. "+buildTaskGraphStatusSummary(graph))
	}
}

func (c *Controller) runAutonomousTaskAttempts(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName string, batch []TaskNode) []autonomousTaskAttemptResult {
	workers := c.maxParallelTaskWorkers
	if workers <= 0 {
		workers = 1
	}
	if workers > len(batch) {
		workers = len(batch)
	}
	results := make(chan autonomousTaskAttemptResult, len(batch))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, task := range batch {
		task := task
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			summary, err := c.runAutonomousTaskAttempt(ctx, out, workspaceRoot, wsRel, featureName, task)
			results <- autonomousTaskAttemptResult{Task: task, EditorSummary: summary, Err: err}
		}()
	}
	wg.Wait()
	close(results)

	outResults := make([]autonomousTaskAttemptResult, 0, len(batch))
	for res := range results {
		outResults = append(outResults, res)
	}
	sort.Slice(outResults, func(i, j int) bool {
		return compareTaskNumber(outResults[i].Task.Number, outResults[j].Task.Number) < 0
	})
	return outResults
}

func (c *Controller) runAutonomousTaskAttempt(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName string, task TaskNode) (string, error) {
	reqRaw, err := os.ReadFile(requirementsPath(workspaceRoot, featureName))
	if err != nil {
		return "", fmt.Errorf("read requirements: %w", err)
	}
	designRaw, err := os.ReadFile(designPath(workspaceRoot, featureName))
	if err != nil {
		return "", fmt.Errorf("read design: %w", err)
	}
	agentID := strings.TrimSpace(task.AssignedRole)
	switch agentID {
	case agents.AgentArchitect, agents.AgentEditor:
	default:
		agentID = agents.AgentEditor
	}
	prompt := buildAutonomousTaskExecutionPrompt(
		filepath.ToSlash(mustRel(requirementsPath(workspaceRoot, featureName), workspaceRoot)),
		compactTaskReference(string(reqRaw), 3500, 1200),
		filepath.ToSlash(mustRel(designPath(workspaceRoot, featureName), workspaceRoot)),
		compactTaskReference(string(designRaw), 3500, 1200),
		filepath.ToSlash(mustRel(tasksPath(workspaceRoot, featureName), workspaceRoot)),
		task,
		task.ReopenReason,
	)
	writeScope := normalizedWriteScope(task.WriteScope)
	final, err := c.runAgentWithConfig(ctx, out, wsRel, agentID, prompt, agentRunConfig{
		autoReflect:               false,
		disableDelegation:         true,
		autoApprovePatches:        true,
		autoApproveSensitiveTools: false,
		writeScopePrefixes:        writeScope,
		blockedWritePrefixes:      []string{filepath.ToSlash(filepath.Join(".autopilot", "specs"))},
	})
	if err != nil {
		c.logWarn(
			"autonomous_task_attempt_failed",
			logging.F("workspace", wsRel),
			logging.F("feature", featureName),
			logging.F("task", task.Number),
			logging.F("agent", agentID),
			logging.F("err", err),
		)
		return "", err
	}
	return strings.TrimSpace(final), nil
}

func (c *Controller) verifyAutonomousTask(ctx context.Context, out chan<- runtime.Event, wsRel, featureName string, task TaskNode, editorSummary string) (string, []ReviewFinding, []TaskEvidence, error) {
	findings := make([]ReviewFinding, 0)
	evidence := make([]TaskEvidence, 0, 3)

	testerSummary, testerDecision, testerErr := c.runReviewAgent(ctx, out, wsRel, agents.AgentTester, buildTesterVerificationPrompt(featureName, task, editorSummary), true)
	if testerSummary != "" {
		evidence = append(evidence, TaskEvidence{Role: agents.AgentTester, Summary: testerSummary, Status: testerDecision.Decision, CreatedAt: time.Now().UTC()})
	}
	if testerErr != nil {
		return "", findings, evidence, testerErr
	}
	findings = append(findings, testerDecision.Findings...)
	if testerDecision.Decision != "pass" {
		return composeReopenReason("tester", testerDecision), findings, evidence, nil
	}

	reviewerSummary, reviewerDecision, reviewerErr := c.runReviewAgent(ctx, out, wsRel, agents.AgentReviewer, buildReviewerPrompt(agents.AgentReviewer, featureName, task, editorSummary, testerSummary), false)
	if reviewerSummary != "" {
		evidence = append(evidence, TaskEvidence{Role: agents.AgentReviewer, Summary: reviewerSummary, Status: reviewerDecision.Decision, CreatedAt: time.Now().UTC()})
	}
	if reviewerErr != nil {
		return "", findings, evidence, reviewerErr
	}
	findings = append(findings, reviewerDecision.Findings...)
	if reviewerDecision.Decision != "approve" {
		return composeReopenReason("reviewer", reviewerDecision), findings, evidence, nil
	}

	if task.SecurityRelevant {
		securitySummary, securityDecision, securityErr := c.runReviewAgent(ctx, out, wsRel, agents.AgentSecurityAnalyst, buildReviewerPrompt(agents.AgentSecurityAnalyst, featureName, task, editorSummary, testerSummary), false)
		if securitySummary != "" {
			evidence = append(evidence, TaskEvidence{Role: agents.AgentSecurityAnalyst, Summary: securitySummary, Status: securityDecision.Decision, CreatedAt: time.Now().UTC()})
		}
		if securityErr != nil {
			return "", findings, evidence, securityErr
		}
		findings = append(findings, securityDecision.Findings...)
		if securityDecision.Decision != "approve" {
			return composeReopenReason("security", securityDecision), findings, evidence, nil
		}
	}

	return "", findings, evidence, nil
}

func (c *Controller) runReviewAgent(ctx context.Context, out chan<- runtime.Event, wsRel, agentID, prompt string, approveSensitive bool) (string, reviewDecision, error) {
	final, err := c.runAgentWithConfig(ctx, out, wsRel, agentID, prompt, agentRunConfig{
		autoReflect:               false,
		disableDelegation:         true,
		autoApprovePatches:        true,
		autoApproveSensitiveTools: approveSensitive,
	})
	if err != nil {
		return "", reviewDecision{}, err
	}
	return strings.TrimSpace(final), parseReviewDecision(agentID, final), nil
}

func (c *Controller) updateAutonomousState(workspaceRoot, wsRel, featureName string, phase Phase, autonomy AutonomyState, lastError string, pending *Escalation) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		return err
	}
	st.Active = phase != PhaseCompleted
	st.Phase = phase
	st.AutonomyState = autonomy
	st.AwaitingApproval = false
	st.AwaitingFeedback = false
	st.AwaitingClarificationQA = false
	st.AwaitingStartConfirmation = false
	st.PendingEscalation = pending
	st.LastError = strings.TrimSpace(lastError)
	if autonomy == AutonomyStateCompleted {
		st.Active = false
	}
	return writeStateAtomic(path, st)
}

func (c *Controller) updateCurrentTask(workspaceRoot, wsRel, featureName, current string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		return err
	}
	st.CurrentTaskID = strings.TrimSpace(current)
	return writeStateAtomic(path, st)
}

func (c *Controller) updateFindings(workspaceRoot, wsRel, featureName string, findings []ReviewFinding) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		return err
	}
	st.LatestFindings = findings
	return writeStateAtomic(path, st)
}

func (c *Controller) raiseAutonomousEscalation(workspaceRoot, wsRel, featureName, taskID, message string) error {
	escalation := Escalation{
		Kind:      "blocked",
		Message:   strings.TrimSpace(message),
		TaskID:    strings.TrimSpace(taskID),
		CreatedAt: time.Now().UTC(),
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st, path, err := c.loadFeatureStateByNameLocked(workspaceRoot, wsRel, featureName)
	if err != nil {
		return err
	}
	st.Active = true
	st.Phase = PhaseStopped
	st.AutonomyState = AutonomyStateEscalationPending
	st.AwaitingApproval = false
	st.AwaitingFeedback = false
	st.AwaitingClarificationQA = false
	st.AwaitingStartConfirmation = false
	st.PendingEscalation = &escalation
	st.Escalations = append(st.Escalations, escalation)
	st.LastError = escalation.Message
	return writeStateAtomic(path, st)
}

func allTaskNodesDone(tasks []TaskNode) bool {
	if len(tasks) == 0 {
		return false
	}
	for _, task := range tasks {
		if task.Status != TaskNodeDone {
			return false
		}
	}
	return true
}

func normalizedWriteScope(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	if len(in) == 1 && strings.TrimSpace(in[0]) == "." {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item == "" || item == "." {
			return nil
		}
		out = append(out, item)
	}
	return out
}

func composeReopenReason(source string, decision reviewDecision) string {
	reason := strings.TrimSpace(decision.Summary)
	if len(decision.Findings) > 0 {
		parts := make([]string, 0, len(decision.Findings))
		for _, finding := range decision.Findings {
			parts = append(parts, finding.Summary)
		}
		if reason != "" {
			reason += ": "
		}
		reason += strings.Join(parts, "; ")
	}
	if reason == "" {
		reason = strings.TrimSpace(decision.Raw)
	}
	if reason == "" {
		reason = "verification requested reopen"
	}
	return fmt.Sprintf("%s requested reopen: %s", source, reason)
}

func joinTaskNodeNumbers(tasks []TaskNode) string {
	if len(tasks) == 0 {
		return ""
	}
	out := make([]string, 0, len(tasks))
	for _, task := range tasks {
		out = append(out, task.Number)
	}
	sort.Slice(out, func(i, j int) bool { return compareTaskNumber(out[i], out[j]) < 0 })
	return strings.Join(out, ", ")
}

func mustRel(absPath, root string) string {
	rel, err := filepath.Rel(root, absPath)
	if err != nil {
		return absPath
	}
	return rel
}

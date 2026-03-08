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
		c.emitStatus(out, wsRel, PhaseExecuting, featureName, fmt.Sprintf("Recovered %d interrupted autonomous task(s); resuming execution.", recovered))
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
	c.emitStatus(out, wsRel, PhaseExecuting, featureName, "Autonomous execution started.")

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
			verified, err := c.runAutonomousFinalVerification(ctx, out, workspaceRoot, wsRel, featureName, graph.Tasks)
			if err != nil {
				return err
			}
			if !verified {
				continue
			}
			if err := c.updateAutonomousState(workspaceRoot, wsRel, featureName, PhaseCompleted, AutonomyStateCompleted, "", nil); err != nil {
				return err
			}
			if err := c.updateCurrentTask(workspaceRoot, wsRel, featureName, ""); err != nil {
				return err
			}
			if err := c.updateFindings(workspaceRoot, wsRel, featureName, nil); err != nil {
				return err
			}
			c.emitStatus(out, wsRel, PhaseCompleted, featureName, "Autonomous mission completed.")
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
		c.emitStatus(out, wsRel, PhaseExecuting, featureName, fmt.Sprintf("Running batch: %s", joinTaskNodeNumbers(batch)))

		results := c.runAutonomousTaskAttempts(ctx, out, workspaceRoot, wsRel, featureName, batch)

		graph, err = readTaskGraph(graphPath)
		if err != nil {
			return err
		}
		needsRepair := false
		for _, res := range results {
			node := findTaskNode(&graph, res.Task.ID)
			if node == nil {
				continue
			}
			if res.Err != nil {
				needsRepair = true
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
					msg := fmt.Sprintf("task %s exhausted retry budget: %s", node.Number, node.LastError)
					c.emitStatus(out, wsRel, PhaseStopped, featureName, "Autonomous escalation: "+msg)
					return c.raiseAutonomousEscalation(workspaceRoot, wsRel, featureName, node.ID, msg)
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
			node.Status = TaskNodeDone
			node.ReopenReason = ""
			node.LastError = ""
			if err := setTaskStatus(tasksPath(workspaceRoot, featureName), node.Number, taskDone); err != nil {
				return err
			}
		}
		if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
			return err
		}

		if err := c.updateCurrentTask(workspaceRoot, wsRel, featureName, ""); err != nil {
			return err
		}
		nextState := AutonomyStateRunning
		if needsRepair {
			nextState = AutonomyStateRepairing
		}
		if err := c.updateAutonomousState(workspaceRoot, wsRel, featureName, PhaseExecuting, nextState, "", nil); err != nil {
			return err
		}
		if !needsRepair {
			if err := c.updateFindings(workspaceRoot, wsRel, featureName, nil); err != nil {
				return err
			}
		}
		c.emitStatus(out, wsRel, PhaseExecuting, featureName, "Batch complete. "+buildTaskGraphStatusSummary(graph))
	}
}

func (c *Controller) runAutonomousFinalVerification(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName string, tasks []TaskNode) (bool, error) {
	if len(tasks) == 0 {
		return false, nil
	}
	if err := c.updateAutonomousState(workspaceRoot, wsRel, featureName, PhaseExecuting, AutonomyStateVerifying, "", nil); err != nil {
		return false, err
	}
	c.emitStatus(out, wsRel, PhaseExecuting, featureName, "All implementation tasks complete. Running final verification.")

	graphPath := taskGraphPath(workspaceRoot, featureName)
	sorted := append([]TaskNode(nil), tasks...)
	sort.Slice(sorted, func(i, j int) bool { return compareTaskNumber(sorted[i].Number, sorted[j].Number) < 0 })

	allFindings := make([]ReviewFinding, 0)
	for _, task := range sorted {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		default:
		}

		graph, err := readTaskGraph(graphPath)
		if err != nil {
			return false, err
		}
		node := findTaskNode(&graph, task.ID)
		if node == nil || node.Status != TaskNodeDone {
			return false, nil
		}
		node.Status = TaskNodeVerifying
		if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
			return false, err
		}
		if err := c.updateCurrentTask(workspaceRoot, wsRel, featureName, task.Number); err != nil {
			return false, err
		}

		editorSummary := latestTaskEvidenceSummary(*node, task.AssignedRole, "implemented")
		reopenReason, findings, evidence, verifyErr := c.verifyAutonomousTask(ctx, out, workspaceRoot, wsRel, featureName, *node, editorSummary)
		allFindings = append(allFindings, findings...)

		graph, err = readTaskGraph(graphPath)
		if err != nil {
			return false, err
		}
		node = findTaskNode(&graph, task.ID)
		if node == nil {
			return false, nil
		}
		node.Evidence = append(node.Evidence, evidence...)
		node.LastError = ""
		if verifyErr != nil {
			if err := c.applyAutonomousVerificationFailure(workspaceRoot, wsRel, featureName, graphPath, graph, node, verifyErr.Error(), fmt.Sprintf("task %s failed verification too many times: %s", node.Number, verifyErr), out); err != nil {
				return false, err
			}
			if err := c.updateFindings(workspaceRoot, wsRel, featureName, findings); err != nil {
				return false, err
			}
			return false, nil
		}
		if reopenReason != "" {
			if err := c.applyAutonomousVerificationFailure(workspaceRoot, wsRel, featureName, graphPath, graph, node, reopenReason, fmt.Sprintf("task %s kept reopening: %s", node.Number, reopenReason), out); err != nil {
				return false, err
			}
			if err := c.updateFindings(workspaceRoot, wsRel, featureName, findings); err != nil {
				return false, err
			}
			return false, nil
		}
		node.Status = TaskNodeDone
		node.ReopenReason = ""
		node.LastError = ""
		if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
			return false, err
		}
	}

	if err := c.updateFindings(workspaceRoot, wsRel, featureName, allFindings); err != nil {
		return false, err
	}
	return true, nil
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
	c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "task_execute", fmt.Sprintf("Implementing task %s", task.Number), task.Title, agentID)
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
		c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "task_error", fmt.Sprintf("Task %s failed", task.Number), err.Error(), agentID)
		return "", err
	}
	c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "task_done", fmt.Sprintf("Task %s implementation completed", task.Number), strings.TrimSpace(final), agentID)
	return strings.TrimSpace(final), nil
}

func (c *Controller) verifyAutonomousTask(ctx context.Context, out chan<- runtime.Event, workspaceRoot, wsRel, featureName string, task TaskNode, editorSummary string) (string, []ReviewFinding, []TaskEvidence, error) {
	findings := make([]ReviewFinding, 0)
	evidence := make([]TaskEvidence, 0, 3)
	if len(task.Verification) == 0 {
		task.Verification = defaultVerificationSteps(workspaceRoot)
	}

	c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "tester_verify_start", fmt.Sprintf("Tester verifying task %s", task.Number), task.Title, agents.AgentTester)
	testerSummary, testerDecision, testerErr := c.runReviewAgent(
		ctx,
		out,
		wsRel,
		agents.AgentTester,
		buildTesterVerificationPrompt(featureName, task, editorSummary),
		true,
		len(task.Verification) == 0,
	)
	if testerSummary != "" {
		evidence = append(evidence, TaskEvidence{Role: agents.AgentTester, Summary: testerSummary, Status: testerDecision.Decision, CreatedAt: time.Now().UTC()})
	}
	if testerErr != nil {
		c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "tester_verify_error", fmt.Sprintf("Tester failed task %s", task.Number), testerErr.Error(), agents.AgentTester)
		return "", findings, evidence, testerErr
	}
	c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "tester_verify_result", fmt.Sprintf("Tester %s task %s", testerDecision.Decision, task.Number), testerSummary, agents.AgentTester)
	findings = append(findings, testerDecision.Findings...)
	if testerDecision.Decision != "pass" {
		return composeReopenReason("tester", testerDecision), findings, evidence, nil
	}

	c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "review_start", fmt.Sprintf("Reviewer inspecting task %s", task.Number), task.Title, agents.AgentReviewer)
	reviewerSummary, reviewerDecision, reviewerErr := c.runReviewAgent(ctx, out, wsRel, agents.AgentReviewer, buildReviewerPrompt(agents.AgentReviewer, featureName, task, editorSummary, testerSummary), false, false)
	if reviewerSummary != "" {
		evidence = append(evidence, TaskEvidence{Role: agents.AgentReviewer, Summary: reviewerSummary, Status: reviewerDecision.Decision, CreatedAt: time.Now().UTC()})
	}
	if reviewerErr != nil {
		c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "review_error", fmt.Sprintf("Reviewer failed task %s", task.Number), reviewerErr.Error(), agents.AgentReviewer)
		return "", findings, evidence, reviewerErr
	}
	c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "review_result", fmt.Sprintf("Reviewer %s task %s", reviewerDecision.Decision, task.Number), reviewerSummary, agents.AgentReviewer)
	findings = append(findings, reviewerDecision.Findings...)
	if reviewerDecision.Decision != "approve" {
		return composeReopenReason("reviewer", reviewerDecision), findings, evidence, nil
	}

	if task.SecurityRelevant {
		c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "security_review_start", fmt.Sprintf("Security reviewing task %s", task.Number), task.Title, agents.AgentSecurityAnalyst)
		securitySummary, securityDecision, securityErr := c.runReviewAgent(ctx, out, wsRel, agents.AgentSecurityAnalyst, buildReviewerPrompt(agents.AgentSecurityAnalyst, featureName, task, editorSummary, testerSummary), false, false)
		if securitySummary != "" {
			evidence = append(evidence, TaskEvidence{Role: agents.AgentSecurityAnalyst, Summary: securitySummary, Status: securityDecision.Decision, CreatedAt: time.Now().UTC()})
		}
		if securityErr != nil {
			c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "security_review_error", fmt.Sprintf("Security review failed task %s", task.Number), securityErr.Error(), agents.AgentSecurityAnalyst)
			return "", findings, evidence, securityErr
		}
		c.emitMissionSummary(out, wsRel, featureName, string(PhaseExecuting), "security_review_result", fmt.Sprintf("Security %s task %s", securityDecision.Decision, task.Number), securitySummary, agents.AgentSecurityAnalyst)
		findings = append(findings, securityDecision.Findings...)
		if securityDecision.Decision != "approve" {
			return composeReopenReason("security", securityDecision), findings, evidence, nil
		}
	}

	return "", findings, evidence, nil
}

func latestTaskEvidenceSummary(task TaskNode, role, status string) string {
	for i := len(task.Evidence) - 1; i >= 0; i-- {
		ev := task.Evidence[i]
		if strings.TrimSpace(role) != "" && ev.Role != role {
			continue
		}
		if strings.TrimSpace(status) != "" && ev.Status != status {
			continue
		}
		if summary := strings.TrimSpace(ev.Summary); summary != "" {
			return summary
		}
	}
	return strings.TrimSpace(task.Summary)
}

func (c *Controller) applyAutonomousVerificationFailure(
	workspaceRoot, wsRel, featureName, graphPath string,
	graph TaskGraph,
	node *TaskNode,
	reason string,
	escalationMessage string,
	out chan<- runtime.Event,
) error {
	node.Retries++
	node.Status = TaskNodeRepairing
	node.ReopenReason = reason
	node.LastError = reason
	if err := setTaskStatus(tasksPath(workspaceRoot, featureName), node.Number, taskNotStarted); err != nil {
		return err
	}
	if node.Retries >= c.maxTaskAttemptsPerTask {
		node.Status = TaskNodeBlocked
		if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
			return err
		}
		c.emitStatus(out, wsRel, PhaseStopped, featureName, "Autonomous escalation: "+escalationMessage)
		return c.raiseAutonomousEscalation(workspaceRoot, wsRel, featureName, node.ID, escalationMessage)
	}
	if err := writeTaskGraphAtomic(graphPath, graph); err != nil {
		return err
	}
	if err := c.updateAutonomousState(workspaceRoot, wsRel, featureName, PhaseExecuting, AutonomyStateRepairing, reason, nil); err != nil {
		return err
	}
	c.emitStatus(out, wsRel, PhaseExecuting, featureName, fmt.Sprintf("Final verification reopened task %s.", node.Number))
	return nil
}

func (c *Controller) runReviewAgent(ctx context.Context, out chan<- runtime.Event, wsRel, agentID, prompt string, approveSensitive bool, disableTools bool) (string, reviewDecision, error) {
	final, err := c.runAgentWithConfig(ctx, out, wsRel, agentID, prompt, agentRunConfig{
		autoReflect:               false,
		disableDelegation:         true,
		disableTools:              disableTools,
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

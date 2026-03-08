package specflow

import (
	"strings"
	"sync"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/runtime"
)

const missionHeartbeatInterval = 2 * time.Second

type missionOperationState struct {
	mu              sync.Mutex
	lastEmit        time.Time
	lastSummary     string
	lastActiveAgent string
}

func (c *Controller) missionOperation(workspace string) *missionOperationState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.missionOpsByWorkspace[workspace]
}

func (c *Controller) runMissionHeartbeat(done <-chan struct{}, out chan<- runtime.Event, workspaceRel string) {
	ticker := time.NewTicker(missionHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			op := c.missionOperation(workspaceRel)
			if op == nil {
				continue
			}
			op.mu.Lock()
			lastEmit := op.lastEmit
			activeAgent := op.lastActiveAgent
			op.mu.Unlock()
			if !lastEmit.IsZero() && time.Since(lastEmit) < missionHeartbeatInterval {
				continue
			}
			snapshot, err := c.DashboardSnapshot(workspaceRel)
			if err != nil {
				continue
			}
			if !snapshot.State.Active && snapshot.State.Phase != PhaseArmed {
				continue
			}
			summary := heartbeatMissionSummary(snapshot)
			if summary == "" {
				continue
			}
			c.emitMissionUpdate(out, workspaceRel, buildMissionUpdateFromSnapshot(snapshot, "heartbeat", summary, "", activeAgent))
		}
	}
}

func (c *Controller) emitMissionSummary(out chan<- runtime.Event, workspaceRel, feature, phase, kind, summary, detail, activeAgent string) {
	if out == nil {
		return
	}
	update := runtime.MissionUpdate{
		Workflow:      "specflow",
		FeatureName:   strings.TrimSpace(feature),
		Phase:         strings.TrimSpace(phase),
		Kind:          strings.TrimSpace(kind),
		Summary:       strings.TrimSpace(summary),
		Detail:        strings.TrimSpace(detail),
		ActiveAgent:   strings.TrimSpace(activeAgent),
		ActiveAgents:  activeAgentsList(activeAgent),
		UpdatedAt:     time.Now().UTC(),
		AutonomyState: "",
	}
	if workspaceRel != "" {
		if snapshot, err := c.DashboardSnapshot(workspaceRel); err == nil {
			update = buildMissionUpdateFromSnapshot(snapshot, kind, summary, detail, activeAgent)
		}
	}
	if strings.TrimSpace(feature) != "" {
		update.FeatureName = strings.TrimSpace(feature)
	}
	if strings.TrimSpace(phase) != "" {
		update.Phase = strings.TrimSpace(phase)
	}
	if strings.TrimSpace(kind) != "" {
		update.Kind = strings.TrimSpace(kind)
	}
	if strings.TrimSpace(summary) != "" {
		update.Summary = strings.TrimSpace(summary)
	}
	if strings.TrimSpace(detail) != "" || !strings.EqualFold(strings.TrimSpace(kind), "heartbeat") {
		update.Detail = strings.TrimSpace(detail)
	}
	if strings.TrimSpace(activeAgent) != "" {
		update.ActiveAgent = strings.TrimSpace(activeAgent)
	}
	c.emitMissionUpdate(out, workspaceRel, update)
}

func (c *Controller) emitMissionUpdate(out chan<- runtime.Event, workspaceRel string, update runtime.MissionUpdate) {
	if out == nil {
		return
	}
	if strings.TrimSpace(update.Workflow) == "" {
		update.Workflow = "specflow"
	}
	if strings.TrimSpace(update.ActiveAgent) == "" {
		update.ActiveAgent = agents.AgentOrchestrator
	}
	if len(update.ActiveAgents) == 0 {
		update.ActiveAgents = activeAgentsList(update.ActiveAgent)
	}
	if update.UpdatedAt.IsZero() {
		update.UpdatedAt = time.Now().UTC()
	}
	out <- runtime.Event{
		Type:    runtime.EventTypeMission,
		AgentID: strings.TrimSpace(update.ActiveAgent),
		Mission: &update,
	}
	if op := c.missionOperation(workspaceRel); op != nil {
		op.mu.Lock()
		op.lastEmit = update.UpdatedAt
		if strings.TrimSpace(update.Summary) != "" {
			op.lastSummary = strings.TrimSpace(update.Summary)
		}
		if strings.TrimSpace(update.ActiveAgent) != "" {
			op.lastActiveAgent = strings.TrimSpace(update.ActiveAgent)
		}
		op.mu.Unlock()
	}
}

func buildMissionUpdateFromSnapshot(snapshot DashboardSnapshot, kind, summary, detail, activeAgent string) runtime.MissionUpdate {
	update := runtime.MissionUpdate{
		Workflow:          "specflow",
		FeatureName:       strings.TrimSpace(snapshot.State.FeatureName),
		Phase:             string(snapshot.State.Phase),
		AutonomyState:     string(snapshot.State.AutonomyState),
		Kind:              strings.TrimSpace(kind),
		Summary:           strings.TrimSpace(summary),
		Detail:            strings.TrimSpace(detail),
		CurrentTaskIDs:    append([]string(nil), snapshot.CurrentTaskIDs...),
		CurrentTaskTitles: append([]string(nil), snapshot.CurrentTaskTitles...),
		ActiveAgent:       strings.TrimSpace(activeAgent),
		ActiveAgents:      activeAgentsList(activeAgent),
		Progress: runtime.MissionProgress{
			Total:      snapshot.Progress.Total,
			Done:       snapshot.Progress.Done,
			Pending:    snapshot.Progress.Pending,
			InProgress: snapshot.Progress.InProgress,
			Verifying:  snapshot.Progress.Verifying,
			Repairing:  snapshot.Progress.Repairing,
			Blocked:    snapshot.Progress.Blocked,
		},
		UpdatedAt: time.Now().UTC(),
	}
	if update.Summary == "" {
		update.Summary = heartbeatMissionSummary(snapshot)
	}
	if update.Detail == "" && strings.TrimSpace(snapshot.State.LastError) != "" {
		update.Detail = strings.TrimSpace(snapshot.State.LastError)
	}
	if len(snapshot.State.LatestFindings) > 0 {
		update.Findings = make([]runtime.MissionFinding, 0, len(snapshot.State.LatestFindings))
		for _, finding := range snapshot.State.LatestFindings {
			update.Findings = append(update.Findings, runtime.MissionFinding{
				Role:     finding.Role,
				Severity: finding.Severity,
				Summary:  finding.Summary,
			})
		}
	}
	if snapshot.State.PendingEscalation != nil {
		update.PendingEscalation = &runtime.MissionEscalation{
			Kind:      snapshot.State.PendingEscalation.Kind,
			Message:   snapshot.State.PendingEscalation.Message,
			TaskID:    snapshot.State.PendingEscalation.TaskID,
			CreatedAt: snapshot.State.PendingEscalation.CreatedAt,
		}
	}
	if strings.TrimSpace(update.ActiveAgent) == "" {
		update.ActiveAgent = defaultMissionAgent(snapshot)
		update.ActiveAgents = activeAgentsList(update.ActiveAgent)
	}
	return update
}

func heartbeatMissionSummary(snapshot DashboardSnapshot) string {
	switch {
	case len(snapshot.CurrentTaskIDs) > 0 && snapshot.State.AutonomyState == AutonomyStateVerifying:
		return "Verifying task " + strings.Join(snapshot.CurrentTaskIDs, ", ")
	case len(snapshot.CurrentTaskIDs) > 0 && snapshot.State.AutonomyState == AutonomyStateRepairing:
		return "Repairing task " + strings.Join(snapshot.CurrentTaskIDs, ", ")
	case len(snapshot.CurrentTaskIDs) > 0:
		return "Implementing task " + strings.Join(snapshot.CurrentTaskIDs, ", ")
	case snapshot.State.PendingEscalation != nil:
		return "Escalation pending"
	case snapshot.State.Phase == PhaseRequirements:
		return "Generating requirements"
	case snapshot.State.Phase == PhaseDesign:
		return "Generating design"
	case snapshot.State.Phase == PhaseTasks:
		return "Generating task graph"
	case snapshot.State.Phase == PhaseExecuting:
		return "Executing mission"
	case snapshot.State.Phase == PhaseCompleted:
		return "Mission completed"
	case snapshot.State.Phase == PhaseClarification:
		return "Clarifying mission"
	case snapshot.State.Phase == PhaseReadyToExecute:
		return "Ready to execute"
	case snapshot.State.Phase == PhaseStopped:
		return "Mission stopped"
	case snapshot.State.Phase == PhaseArmed:
		return "Mission armed"
	default:
		return ""
	}
}

func defaultMissionAgent(snapshot DashboardSnapshot) string {
	switch snapshot.State.AutonomyState {
	case AutonomyStateVerifying:
		return agents.AgentTester
	case AutonomyStateRepairing:
		return agents.AgentEditor
	default:
		return agents.AgentOrchestrator
	}
}

func activeAgentsList(activeAgent string) []string {
	activeAgent = strings.TrimSpace(activeAgent)
	if activeAgent == "" {
		return []string{agents.AgentOrchestrator}
	}
	return []string{activeAgent}
}

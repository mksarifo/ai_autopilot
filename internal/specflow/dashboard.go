package specflow

import (
	"errors"
	"os"
	"strings"
)

type DashboardProgress struct {
	Total      int
	Done       int
	Pending    int
	InProgress int
	Verifying  int
	Repairing  int
	Blocked    int
}

type DashboardSnapshot struct {
	State             State
	Tasks             []TaskNode
	Progress          DashboardProgress
	CurrentTaskIDs    []string
	CurrentTaskTitles []string
}

func (c *Controller) DashboardSnapshot(workspace string) (DashboardSnapshot, error) {
	workspaceRoot, wsRel, err := resolveWorkspaceRoot(c.repoRoot, workspace)
	if err != nil {
		return DashboardSnapshot{}, err
	}
	st, err := c.Status(wsRel)
	if err != nil {
		return DashboardSnapshot{}, err
	}
	return c.dashboardSnapshot(workspaceRoot, wsRel, st)
}

func (c *Controller) dashboardSnapshot(workspaceRoot, wsRel string, st State) (DashboardSnapshot, error) {
	snapshot := DashboardSnapshot{State: st}
	if strings.TrimSpace(st.Workspace) == "" {
		snapshot.State.Workspace = wsRel
	}
	feature := strings.TrimSpace(st.FeatureName)
	if feature == "" {
		return snapshot, nil
	}
	graph, err := readTaskGraph(taskGraphPath(workspaceRoot, feature))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			snapshot.CurrentTaskIDs = splitCurrentTaskIDs(st.CurrentTaskID)
			return snapshot, nil
		}
		return snapshot, err
	}
	snapshot.Tasks = append(snapshot.Tasks, graph.Tasks...)
	snapshot.Progress = buildDashboardProgress(snapshot.Tasks)
	snapshot.CurrentTaskIDs = splitCurrentTaskIDs(st.CurrentTaskID)
	snapshot.CurrentTaskTitles = currentTaskTitles(snapshot.Tasks, snapshot.CurrentTaskIDs)
	return snapshot, nil
}

func buildDashboardProgress(tasks []TaskNode) DashboardProgress {
	progress := DashboardProgress{Total: len(tasks)}
	for _, task := range tasks {
		switch task.Status {
		case TaskNodeDone:
			progress.Done++
		case TaskNodePending:
			progress.Pending++
		case TaskNodeInProgress:
			progress.InProgress++
		case TaskNodeVerifying:
			progress.Verifying++
		case TaskNodeRepairing:
			progress.Repairing++
		case TaskNodeBlocked:
			progress.Blocked++
		default:
			progress.Pending++
		}
	}
	return progress
}

func splitCurrentTaskIDs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := map[string]struct{}{}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, ok := seen[part]; ok {
			continue
		}
		seen[part] = struct{}{}
		out = append(out, part)
	}
	return out
}

func currentTaskTitles(tasks []TaskNode, ids []string) []string {
	if len(tasks) == 0 || len(ids) == 0 {
		return nil
	}
	lookup := make(map[string]string, len(tasks))
	for _, task := range tasks {
		title := strings.TrimSpace(task.Title)
		if title == "" {
			title = strings.TrimSpace(task.Summary)
		}
		lookup[task.ID] = title
		lookup[task.Number] = title
	}
	out := make([]string, 0, len(ids))
	seen := map[string]struct{}{}
	for _, id := range ids {
		title := strings.TrimSpace(lookup[id])
		if title == "" {
			continue
		}
		if _, ok := seen[title]; ok {
			continue
		}
		seen[title] = struct{}{}
		out = append(out, title)
	}
	return out
}

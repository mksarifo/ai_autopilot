package specflow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type TaskNodeStatus string

const (
	TaskNodePending    TaskNodeStatus = "pending"
	TaskNodeInProgress TaskNodeStatus = "in_progress"
	TaskNodeVerifying  TaskNodeStatus = "verifying"
	TaskNodeRepairing  TaskNodeStatus = "repairing"
	TaskNodeBlocked    TaskNodeStatus = "blocked"
	TaskNodeDone       TaskNodeStatus = "done"
)

type VerificationStep struct {
	Name     string   `json:"name"`
	Command  []string `json:"command,omitempty"`
	Dir      string   `json:"dir,omitempty"`
	Required bool     `json:"required"`
}

type TaskEvidence struct {
	Role      string    `json:"role"`
	Summary   string    `json:"summary"`
	Status    string    `json:"status,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type TaskNode struct {
	ID               string             `json:"id"`
	Number           string             `json:"number"`
	Title            string             `json:"title"`
	Summary          string             `json:"summary"`
	Details          []string           `json:"details,omitempty"`
	Requirements     []string           `json:"requirements,omitempty"`
	Dependencies     []string           `json:"dependencies,omitempty"`
	ParallelGroup    string             `json:"parallel_group,omitempty"`
	WriteScope       []string           `json:"write_scope,omitempty"`
	AssignedRole     string             `json:"assigned_role"`
	Verification     []VerificationStep `json:"verification_steps,omitempty"`
	Status           TaskNodeStatus     `json:"status"`
	Retries          int                `json:"retries"`
	Evidence         []TaskEvidence     `json:"evidence,omitempty"`
	ReopenReason     string             `json:"reopen_reason,omitempty"`
	LastError        string             `json:"last_error,omitempty"`
	SecurityRelevant bool               `json:"security_relevant,omitempty"`
}

type TaskGraph struct {
	Version     int        `json:"version"`
	FeatureName string     `json:"feature_name"`
	Tasks       []TaskNode `json:"tasks"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

const taskGraphVersion = 1

var taskRequirementTokenPattern = regexp.MustCompile(`\d+(?:\.\d+)*`)
var pathHintPattern = regexp.MustCompile(`(?i)([a-z0-9_.-]+(?:/[a-z0-9_.-]+)+|[a-z0-9_.-]+\.(?:go|ts|tsx|js|jsx|py|rs|java|kt|css|scss|json|yaml|yml|toml|md))`)
var explicitPathFilePattern = regexp.MustCompile(`(?i)\.(?:go|ts|tsx|js|jsx|mjs|cjs|py|rs|java|kt|css|scss|json|yaml|yml|toml|md|sql|svelte|html)$`)

var ambiguousTopLevelScopes = map[string]struct{}{
	"api":        {},
	"app":        {},
	"apps":       {},
	"client":     {},
	"cmd":        {},
	"components": {},
	"docs":       {},
	"internal":   {},
	"lib":        {},
	"pkg":        {},
	"scripts":    {},
	"server":     {},
	"test":       {},
	"tests":      {},
	"ui":         {},
	"web":        {},
}

func taskGraphPath(workspaceRoot, featureName string) string {
	return filepath.Join(featureDir(workspaceRoot, featureName), "tasks.json")
}

func readTaskGraph(path string) (TaskGraph, error) {
	var graph TaskGraph
	raw, err := os.ReadFile(path)
	if err != nil {
		return graph, err
	}
	if err := json.Unmarshal(raw, &graph); err != nil {
		return graph, fmt.Errorf("decode task graph: %w", err)
	}
	if graph.Version <= 0 {
		graph.Version = taskGraphVersion
	}
	if workspaceRoot := workspaceRootFromTaskGraphPath(path); workspaceRoot != "" {
		sanitizeTaskGraphWriteScopes(workspaceRoot, &graph)
	}
	return graph, nil
}

func writeTaskGraphAtomic(path string, graph TaskGraph) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir task graph dir: %w", err)
	}
	graph.Version = taskGraphVersion
	graph.UpdatedAt = time.Now().UTC()
	payload, err := json.MarshalIndent(graph, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal task graph: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o644); err != nil {
		return fmt.Errorf("write task graph temp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("commit task graph: %w", err)
	}
	return nil
}

func workspaceRootFromTaskGraphPath(path string) string {
	dir := filepath.Dir(path)
	featureDirName := filepath.Base(dir)
	if featureDirName == "" || featureDirName == "." || featureDirName == string(filepath.Separator) {
		return ""
	}
	specsDir := filepath.Dir(dir)
	if filepath.Base(specsDir) != "specs" {
		return ""
	}
	autopilotDir := filepath.Dir(specsDir)
	if filepath.Base(autopilotDir) != ".autopilot" {
		return ""
	}
	return filepath.Dir(autopilotDir)
}

func sanitizeTaskGraphWriteScopes(workspaceRoot string, graph *TaskGraph) {
	if graph == nil || workspaceRoot == "" {
		return
	}
	for i := range graph.Tasks {
		recomputed := deriveTaskWriteScope(workspaceRoot, taskItem{Title: graph.Tasks[i].Title}, graph.Tasks[i].Details)
		if len(recomputed) == 0 {
			recomputed = []string{"."}
		}
		graph.Tasks[i].WriteScope = recomputed
	}
}

func deriveTaskGraph(workspaceRoot, featureName, tasksContent string) (TaskGraph, error) {
	items, lines := parseTaskItems(tasksContent)
	if len(items) == 0 {
		return TaskGraph{}, fmt.Errorf("tasks document must include at least one checkbox task")
	}
	graph := TaskGraph{
		Version:     taskGraphVersion,
		FeatureName: featureName,
		Tasks:       make([]TaskNode, 0, len(items)),
	}
	groupBarrier := map[string]string{}
	prevSerialID := ""
	for i, item := range items {
		details := taskDetailLines(item, items, lines)
		node := TaskNode{
			ID:               item.Number,
			Number:           item.Number,
			Title:            strings.TrimSpace(item.Title),
			Summary:          buildTaskSummary(item, details),
			Details:          details,
			Requirements:     parseRequirementRefs(item.Requirements),
			ParallelGroup:    strings.TrimSpace(item.ParallelGroup),
			WriteScope:       deriveTaskWriteScope(workspaceRoot, item, details),
			AssignedRole:     deriveTaskRole(item, details),
			Verification:     defaultVerificationSteps(workspaceRoot),
			Status:           TaskNodePending,
			SecurityRelevant: taskNeedsSecurityReview(item.Title, details),
		}
		if node.ParallelGroup == "" {
			if prevSerialID != "" {
				node.Dependencies = []string{prevSerialID}
			}
			prevSerialID = node.ID
		} else {
			if _, ok := groupBarrier[node.ParallelGroup]; !ok {
				groupBarrier[node.ParallelGroup] = prevSerialID
			}
			if dep := strings.TrimSpace(groupBarrier[node.ParallelGroup]); dep != "" {
				node.Dependencies = []string{dep}
			}
		}
		// Preserve lexical order as a tie-breaker in the scheduler.
		if i == 0 && len(node.WriteScope) == 0 {
			node.WriteScope = []string{"."}
		}
		graph.Tasks = append(graph.Tasks, node)
	}
	return graph, nil
}

func taskDetailLines(item taskItem, items []taskItem, lines []string) []string {
	blockStart := item.LineIndex + 1
	blockEnd := len(lines)
	for i := range items {
		if items[i].LineIndex <= item.LineIndex {
			continue
		}
		blockEnd = items[i].LineIndex
		break
	}
	out := make([]string, 0, blockEnd-blockStart)
	for i := blockStart; i < blockEnd; i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "_requirements:") || strings.HasPrefix(strings.ToLower(line), "- _requirements:") {
			continue
		}
		line = strings.TrimPrefix(line, "- ")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

func buildTaskSummary(item taskItem, details []string) string {
	parts := []string{strings.TrimSpace(item.Title)}
	if len(details) > 0 {
		parts = append(parts, strings.Join(details, " "))
	}
	return strings.Join(parts, " ")
}

func parseRequirementRefs(line string) []string {
	matches := taskRequirementTokenPattern.FindAllString(line, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	seen := map[string]struct{}{}
	for _, match := range matches {
		if _, ok := seen[match]; ok {
			continue
		}
		seen[match] = struct{}{}
		out = append(out, match)
	}
	return out
}

func deriveTaskRole(item taskItem, details []string) string {
	text := strings.ToLower(strings.TrimSpace(item.Title + " " + strings.Join(details, " ")))
	switch {
	case strings.Contains(text, "design") || strings.Contains(text, "architecture") || strings.Contains(text, "api contract") || strings.Contains(text, "interface"):
		return "architect"
	default:
		return "editor"
	}
}

func deriveTaskWriteScope(workspaceRoot string, item taskItem, details []string) []string {
	text := item.Title + "\n" + strings.Join(details, "\n")
	matches := pathHintPattern.FindAllString(text, -1)
	if len(matches) == 0 {
		return []string{"."}
	}
	out := make([]string, 0, len(matches))
	seen := map[string]struct{}{}
	for _, match := range matches {
		scope := inferWriteScope(match, workspaceRoot)
		if scope == "" {
			continue
		}
		if scope == "." {
			return []string{"."}
		}
		if _, ok := seen[scope]; ok {
			continue
		}
		seen[scope] = struct{}{}
		out = append(out, scope)
	}
	if len(out) == 0 {
		return []string{"."}
	}
	sort.Strings(out)
	return out
}

func inferWriteScope(match, workspaceRoot string) string {
	candidate := filepath.ToSlash(strings.TrimSpace(match))
	candidate = strings.Trim(candidate, "/")
	if candidate == "" {
		return ""
	}
	if strings.Contains(candidate, ".") && !strings.Contains(candidate, "/") {
		return "."
	}
	if !strings.Contains(candidate, "/") {
		return ""
	}
	if explicitPathFilePattern.MatchString(pathBase(candidate)) {
		scope := normalizeTaskScopePath(filepath.ToSlash(filepath.Dir(candidate)))
		if scope == "." || scope == "" {
			return "."
		}
		if isAmbiguousTopLevelScope(scope) {
			return "."
		}
		return scope
	}
	if workspaceRoot == "" {
		return ""
	}
	dirCandidate := candidate
	dirCandidate = normalizeTaskScopePath(dirCandidate)
	full := filepath.Join(workspaceRoot, filepath.FromSlash(dirCandidate))
	info, err := os.Stat(full)
	if err != nil || !info.IsDir() {
		return ""
	}
	if isAmbiguousTopLevelScope(dirCandidate) {
		return "."
	}
	return dirCandidate
}

func normalizeTaskScopePath(scope string) string {
	scope = strings.Trim(strings.TrimSpace(filepath.ToSlash(scope)), "/")
	if scope == "" || scope == "." {
		return "."
	}
	parts := strings.Split(scope, "/")
	for i, part := range parts {
		if strings.EqualFold(part, "src") {
			return strings.Join(parts[:i+1], "/")
		}
	}
	return scope
}

func pathBase(path string) string {
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		return path[idx+1:]
	}
	return path
}

func isAmbiguousTopLevelScope(scope string) bool {
	scope = strings.Trim(strings.TrimSpace(filepath.ToSlash(scope)), "/")
	if scope == "" || scope == "." {
		return false
	}
	if strings.Contains(scope, "/") {
		return false
	}
	_, ok := ambiguousTopLevelScopes[strings.ToLower(scope)]
	return ok
}

func defaultVerificationSteps(workspaceRoot string) []VerificationStep {
	type candidate struct {
		file string
		step VerificationStep
	}
	candidates := []candidate{
		{
			file: "go.mod",
			step: VerificationStep{Name: "go test", Command: []string{"go", "test", "./..."}, Dir: ".", Required: true},
		},
		{
			file: "package.json",
			step: VerificationStep{Name: "npm test", Command: []string{"npm", "test"}, Dir: ".", Required: false},
		},
		{
			file: "pyproject.toml",
			step: VerificationStep{Name: "pytest", Command: []string{"pytest"}, Dir: ".", Required: false},
		},
		{
			file: "Cargo.toml",
			step: VerificationStep{Name: "cargo test", Command: []string{"cargo", "test"}, Dir: ".", Required: false},
		},
	}
	steps := make([]VerificationStep, 0, len(candidates))
	for _, cand := range candidates {
		if _, err := os.Stat(filepath.Join(workspaceRoot, cand.file)); err == nil {
			steps = append(steps, cand.step)
		}
	}
	return steps
}

func taskGraphNextReadyBatch(graph TaskGraph) []TaskNode {
	if len(graph.Tasks) == 0 {
		return nil
	}
	done := map[string]struct{}{}
	for _, task := range graph.Tasks {
		if task.Status == TaskNodeDone {
			done[task.ID] = struct{}{}
		}
	}
	ready := make([]TaskNode, 0, len(graph.Tasks))
	for _, task := range graph.Tasks {
		if task.Status != TaskNodePending && task.Status != TaskNodeRepairing {
			continue
		}
		if !taskDependenciesSatisfied(task, done) {
			continue
		}
		ready = append(ready, task)
	}
	if len(ready) == 0 {
		return nil
	}
	sort.SliceStable(ready, func(i, j int) bool {
		return compareTaskNumber(ready[i].Number, ready[j].Number) < 0
	})
	first := ready[0]
	if strings.TrimSpace(first.ParallelGroup) == "" {
		return []TaskNode{first}
	}
	batch := make([]TaskNode, 0, len(ready))
	for _, task := range ready {
		if strings.TrimSpace(task.ParallelGroup) != strings.TrimSpace(first.ParallelGroup) {
			continue
		}
		if taskWriteScopesOverlap(first.WriteScope, task.WriteScope) && task.ID != first.ID {
			continue
		}
		batch = append(batch, task)
	}
	return batch
}

func taskDependenciesSatisfied(task TaskNode, done map[string]struct{}) bool {
	for _, dep := range task.Dependencies {
		if _, ok := done[dep]; !ok {
			return false
		}
	}
	return true
}

func taskWriteScopesOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	for _, left := range a {
		left = strings.Trim(strings.TrimSpace(left), "/")
		if left == "" || left == "." {
			return true
		}
		for _, right := range b {
			right = strings.Trim(strings.TrimSpace(right), "/")
			if right == "" || right == "." {
				return true
			}
			if left == right || strings.HasPrefix(left+"/", right+"/") || strings.HasPrefix(right+"/", left+"/") {
				return true
			}
		}
	}
	return false
}

func taskNeedsSecurityReview(title string, details []string) bool {
	text := strings.ToLower(strings.TrimSpace(title + " " + strings.Join(details, " ")))
	hints := []string{
		"auth", "oauth", "token", "session", "permission", "rbac", "secret", "credential",
		"encryption", "security", "csrf", "xss", "sql", "injection", "api", "network",
		"storage", "database", "input validation",
	}
	for _, hint := range hints {
		if strings.Contains(text, hint) {
			return true
		}
	}
	return false
}

func findTaskNode(graph *TaskGraph, id string) *TaskNode {
	if graph == nil {
		return nil
	}
	for i := range graph.Tasks {
		if graph.Tasks[i].ID == id {
			return &graph.Tasks[i]
		}
	}
	return nil
}

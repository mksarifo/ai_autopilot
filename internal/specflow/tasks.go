package specflow

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type taskStatus string

const (
	taskNotStarted taskStatus = " "
	taskInProgress taskStatus = "~"
	taskDone       taskStatus = "x"
)

type taskItem struct {
	LineIndex     int
	Indent        string
	Status        taskStatus
	Number        string
	RawTitle      string
	Title         string
	Requirements  string
	ParallelGroup string
}

var taskLinePattern = regexp.MustCompile(`^(\s*)- \[( |~|x)\] (\d+(?:\.\d+)*)(?:\.)?\s+(.+?)\s*$`)
var parallelTagPattern = regexp.MustCompile(`(?i)\[(?:parallel|p):\s*([a-z0-9][a-z0-9_-]*)\]`)
var requirementsRefLinePattern = regexp.MustCompile(`(?mi)^-?\s*_requirements:\s*\d+(?:\.\d+)*(?:\s*,\s*\d+(?:\.\d+)*)*_?\s*$`)
var bootstrapTaskTitlePattern = regexp.MustCompile(`(?i)\b(setup|set up|scaffold|initialize|initialise|bootstrap|dependency install|install dependencies|project structure|init project|create project)\b`)

func parseTaskItems(content string) ([]taskItem, []string) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	items := make([]taskItem, 0, len(lines))
	for i, line := range lines {
		m := taskLinePattern.FindStringSubmatch(line)
		if len(m) != 5 {
			continue
		}
		rawTitle := strings.TrimSpace(m[4])
		title, group := parseTaskTitleMetadata(rawTitle)
		item := taskItem{
			LineIndex:     i,
			Indent:        m[1],
			Status:        taskStatus(m[2]),
			Number:        m[3],
			RawTitle:      rawTitle,
			Title:         title,
			ParallelGroup: group,
		}
		items = append(items, item)
	}
	for i := range items {
		blockStart := items[i].LineIndex + 1
		blockEnd := len(lines)
		if i+1 < len(items) {
			blockEnd = items[i+1].LineIndex
		}
		for j := blockStart; j < blockEnd; j++ {
			trimmed := strings.TrimSpace(lines[j])
			if strings.HasPrefix(strings.ToLower(trimmed), "- _requirements:") || strings.HasPrefix(strings.ToLower(trimmed), "_requirements:") {
				items[i].Requirements = trimmed
				break
			}
		}
	}
	return items, lines
}

func parseTaskTitleMetadata(raw string) (title string, parallelGroup string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	matches := parallelTagPattern.FindAllStringSubmatch(raw, -1)
	for _, m := range matches {
		if len(m) >= 2 {
			candidate := strings.ToLower(strings.TrimSpace(m[1]))
			if candidate != "" {
				parallelGroup = candidate
			}
		}
	}
	clean := strings.TrimSpace(parallelTagPattern.ReplaceAllString(raw, ""))
	clean = strings.Join(strings.Fields(clean), " ")
	if clean == "" {
		clean = raw
	}
	return clean, parallelGroup
}

func firstPendingTask(items []taskItem) (taskItem, bool) {
	for _, it := range items {
		if it.Status == taskNotStarted {
			return it, true
		}
	}
	return taskItem{}, false
}

func pendingTasksOrdered(items []taskItem) []taskItem {
	out := make([]taskItem, 0, len(items))
	for _, it := range items {
		if it.Status == taskNotStarted {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return compareTaskNumber(out[i].Number, out[j].Number) < 0
	})
	return out
}

func inProgressTasks(items []taskItem) []taskItem {
	out := make([]taskItem, 0, len(items))
	for _, it := range items {
		if it.Status == taskInProgress {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return compareTaskNumber(out[i].Number, out[j].Number) < 0
	})
	return out
}

func selectExecutionBatch(items []taskItem) []taskItem {
	pending := pendingTasksOrdered(items)
	if len(pending) == 0 {
		return nil
	}
	first := pending[0]
	if strings.TrimSpace(first.ParallelGroup) == "" {
		return []taskItem{first}
	}
	depth := taskDepth(first.Number)
	group := strings.TrimSpace(strings.ToLower(first.ParallelGroup))
	batch := make([]taskItem, 0, len(pending))
	for _, it := range pending {
		if strings.TrimSpace(strings.ToLower(it.ParallelGroup)) != group {
			continue
		}
		if taskDepth(it.Number) != depth {
			continue
		}
		batch = append(batch, it)
	}
	if len(batch) == 0 {
		return []taskItem{first}
	}
	sort.Slice(batch, func(i, j int) bool {
		return compareTaskNumber(batch[i].Number, batch[j].Number) < 0
	})
	return batch
}

func taskDepth(number string) int {
	parts := strings.Split(strings.TrimSpace(number), ".")
	if len(parts) == 0 {
		return 0
	}
	return len(parts)
}

func setTaskStatus(path string, number string, status taskStatus) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read tasks: %w", err)
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	items, lines := parseTaskItems(content)
	idx := -1
	for i, it := range items {
		if it.Number == number {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("task %s not found", number)
	}
	it := items[idx]
	title := strings.TrimSpace(it.RawTitle)
	if title == "" {
		title = strings.TrimSpace(it.Title)
	}
	lines[it.LineIndex] = fmt.Sprintf("%s- [%s] %s. %s", it.Indent, string(status), it.Number, title)
	updated := strings.Join(lines, "\n")
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		return fmt.Errorf("write tasks: %w", err)
	}
	return nil
}

func validateTasksDocument(content string) error {
	if !strings.Contains(strings.ToLower(content), "# implementation plan") {
		return fmt.Errorf("tasks document must start with '# Implementation Plan'")
	}
	items, lines := parseTaskItems(content)
	if len(items) == 0 {
		return fmt.Errorf("tasks document must include at least one checkbox task")
	}
	if len(items) < 12 {
		return fmt.Errorf("tasks document must include at least 12 coding tasks for exhaustive breakdown")
	}
	seen := make(map[string]struct{}, len(items))
	parallelGroups := make(map[string]int)
	topLevelCount := 0
	subtaskCount := 0
	for _, it := range items {
		if _, ok := seen[it.Number]; ok {
			return fmt.Errorf("duplicate task number: %s", it.Number)
		}
		seen[it.Number] = struct{}{}
		segments := strings.Split(it.Number, ".")
		if len(segments) > 2 {
			return fmt.Errorf("task %s exceeds max two hierarchy levels", it.Number)
		}
		if len(segments) == 1 {
			topLevelCount++
		}
		if len(segments) == 2 {
			subtaskCount++
		}
		if len(strings.TrimSpace(it.Title)) < 8 {
			return fmt.Errorf("task %s title is too short; use specific implementation wording", it.Number)
		}
		if strings.TrimSpace(it.Requirements) == "" {
			return fmt.Errorf("task %s is missing requirements reference", it.Number)
		}
		if !requirementsRefLinePattern.MatchString(strings.TrimSpace(it.Requirements)) {
			return fmt.Errorf("task %s has invalid requirements reference format", it.Number)
		}
		if strings.TrimSpace(it.ParallelGroup) != "" {
			parallelGroups[it.ParallelGroup]++
		}
	}
	if topLevelCount < 4 {
		return fmt.Errorf("tasks document must include at least 4 top-level tasks")
	}
	if subtaskCount < 6 {
		return fmt.Errorf("tasks document must include at least 6 subtasks for granular breakdown")
	}
	for i, it := range items {
		blockStart := it.LineIndex + 1
		blockEnd := len(lines)
		if i+1 < len(items) {
			blockEnd = items[i+1].LineIndex
		}
		hasImplementationBullet := false
		for j := blockStart; j < blockEnd; j++ {
			trimmed := strings.TrimSpace(lines[j])
			if trimmed == "" {
				continue
			}
			lower := strings.ToLower(trimmed)
			if strings.HasPrefix(lower, "- _requirements:") || strings.HasPrefix(lower, "_requirements:") {
				continue
			}
			if strings.HasPrefix(trimmed, "- ") {
				hasImplementationBullet = true
				break
			}
		}
		if !hasImplementationBullet {
			return fmt.Errorf("task %s must include implementation detail bullets", it.Number)
		}
	}
	if len(items) >= 8 && len(parallelGroups) == 0 {
		return fmt.Errorf("tasks document must include at least one [parallel:<group>] tag for independent tasks")
	}

	lower := strings.ToLower(content)
	for _, banned := range []string{
		"deployment", "deploy to", "marketing", "manual user testing", "user acceptance testing", "uat", "train users",
	} {
		if strings.Contains(lower, banned) {
			return fmt.Errorf("tasks document includes non-coding activity: %s", banned)
		}
	}
	return nil
}

func validateTasksIncludeBootstrap(content string) error {
	items, _ := parseTaskItems(content)
	if len(items) == 0 {
		return fmt.Errorf("tasks document must include at least one checkbox task")
	}
	for _, it := range items {
		if taskDepth(it.Number) != 1 {
			continue
		}
		if bootstrapTaskTitlePattern.MatchString(strings.TrimSpace(it.Title)) {
			return nil
		}
	}
	return fmt.Errorf("tasks must include at least one top-level setup/scaffolding task because workspace appears uninitialized")
}

func orderedTaskNumbers(items []taskItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Number)
	}
	sort.Slice(out, func(i, j int) bool {
		return compareTaskNumber(out[i], out[j]) < 0
	})
	return out
}

func compareTaskNumber(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		ai := 0
		bi := 0
		if i < len(as) {
			ai, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			bi, _ = strconv.Atoi(bs[i])
		}
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
	}
	return 0
}

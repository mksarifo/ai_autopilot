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
	LineIndex    int
	Indent       string
	Status       taskStatus
	Number       string
	Title        string
	Requirements string
}

var taskLinePattern = regexp.MustCompile(`^(\s*)- \[( |~|x)\] (\d+(?:\.\d+)*)\.\s+(.+?)\s*$`)

func parseTaskItems(content string) ([]taskItem, []string) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	items := make([]taskItem, 0, len(lines))
	for i, line := range lines {
		m := taskLinePattern.FindStringSubmatch(line)
		if len(m) != 5 {
			continue
		}
		item := taskItem{
			LineIndex: i,
			Indent:    m[1],
			Status:    taskStatus(m[2]),
			Number:    m[3],
			Title:     strings.TrimSpace(m[4]),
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

func firstPendingTask(items []taskItem) (taskItem, bool) {
	for _, it := range items {
		if it.Status == taskNotStarted {
			return it, true
		}
	}
	return taskItem{}, false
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
	lines[it.LineIndex] = fmt.Sprintf("%s- [%s] %s. %s", it.Indent, string(status), it.Number, it.Title)
	updated := strings.Join(lines, "\n")
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		return fmt.Errorf("write tasks: %w", err)
	}
	return nil
}

func validateTasksDocument(content string) error {
	items, _ := parseTaskItems(content)
	if len(items) == 0 {
		return fmt.Errorf("tasks document must include at least one checkbox task")
	}
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		if _, ok := seen[it.Number]; ok {
			return fmt.Errorf("duplicate task number: %s", it.Number)
		}
		seen[it.Number] = struct{}{}
		segments := strings.Split(it.Number, ".")
		if len(segments) > 2 {
			return fmt.Errorf("task %s exceeds max two hierarchy levels", it.Number)
		}
		if strings.TrimSpace(it.Requirements) == "" {
			return fmt.Errorf("task %s is missing requirements reference", it.Number)
		}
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

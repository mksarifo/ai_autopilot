package runtime

import (
	"regexp"
	"strings"

	"autopilot/internal/models"
)

func shouldAbortOnRepeatedToolError(state *sessionState, toolName string, err error, limit int) bool {
	if state == nil {
		return false
	}
	if state.ToolErrorCounts == nil {
		state.ToolErrorCounts = make(map[string]int)
	}
	if limit <= 0 {
		limit = 4
	}
	key := toolName + "|" + strings.TrimSpace(strings.ToLower(err.Error()))
	next := state.ToolErrorCounts[key] + 1
	// Count only consecutive identical failures. Any different failure or
	// successful tool call resets this state.
	state.ToolErrorCounts = map[string]int{key: next}
	return next >= limit
}

func resetToolErrorLoopState(state *sessionState) {
	if state == nil {
		return
	}
	state.ToolErrorCounts = make(map[string]int)
}

func isToolAllowed(allowlist []string, tool string) bool {
	for _, allowed := range allowlist {
		if allowed == tool {
			return true
		}
	}
	return false
}

func normalizeToolName(name string) string {
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return name
	}
	if canonical, ok := toolNameAliases[name]; ok {
		return canonical
	}
	if token := leadingToolToken(name); token != "" && token != name {
		if canonical, ok := toolNameAliases[token]; ok {
			return canonical
		}
		return token
	}
	return name
}

func leadingToolToken(name string) string {
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return ""
	}
	start := -1
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || c == '_' {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	end := start
	for end < len(name) {
		c := name[end]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			end++
			continue
		}
		break
	}
	if end <= start {
		return ""
	}
	return name[start:end]
}

func formatToolList(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	normalized := make([]string, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		normalized = append(normalized, name)
	}
	if len(normalized) == 0 {
		return "none"
	}
	return strings.Join(normalized, ", ")
}

var toolNameAliases = map[string]string{
	"write":         "write_file",
	"writefile":     "write_file",
	"create_file":   "write_file",
	"read":          "read_file",
	"readfile":      "read_file",
	"search":        "rg_search",
	"grep":          "rg_search",
	"ripgrep":       "rg_search",
	"patch":         "apply_patch",
	"applydiff":     "apply_patch",
	"run":           "run_cmd",
	"cmd":           "run_cmd",
	"shell":         "run_cmd",
	"tree":          "project_tree",
	"list_files":    "project_tree",
	"delegate":      "delegate_agent",
	"delegateagent": "delegate_agent",
}

func buildToolGuardrailPrompt(allowedTools []string) string {
	list := formatToolList(allowedTools)
	return "Tool guardrails: you may call ONLY these tool names: [" + list + "]. " +
		"Do not invent tool names or aliases. " +
		"If no listed tool is needed, return a final envelope."
}

func requiresWriteTools(prompt string, history []models.Message) bool {
	p := strings.ToLower(prompt)
	if containsWriteKeyword(p) {
		return true
	}

	followUpHints := []string{
		"create it",
		"update it",
		"change it",
		"modify it",
		"in the current directory",
		"add an emoji",
		"add something extra",
		"you didn't write",
	}
	isFollowUpWrite := false
	for _, hint := range followUpHints {
		if strings.Contains(p, hint) {
			isFollowUpWrite = true
			break
		}
	}
	if !isFollowUpWrite {
		return false
	}

	// Interpret ambiguous follow-ups as write intent only when recent history
	// indicates a file-writing task.
	for i := len(history) - 1; i >= 0 && i >= len(history)-8; i-- {
		msg := strings.ToLower(history[i].Content)
		if containsWriteKeyword(msg) {
			return true
		}
		if history[i].Role == models.RoleAssistant && (strings.Contains(msg, "created ") || strings.Contains(msg, "updated ")) {
			return true
		}
	}
	return false
}

func containsWriteKeyword(lowerPrompt string) bool {
	keywords := []string{
		"write file",
		"write_file",
		"create file",
		"create a file",
		"build app",
		"build an app",
		"create app",
		"create an app",
		"generate app",
		"scaffold",
		"modify file",
		"edit file",
		"update file",
		"apply patch",
		"apply_patch",
		"hello world app",
		"hello workd app",
	}
	for _, k := range keywords {
		if strings.Contains(lowerPrompt, k) {
			return true
		}
	}
	if implementWriteIntentPattern.MatchString(lowerPrompt) {
		return true
	}
	return false
}

var implementWriteIntentPattern = regexp.MustCompile(`\bimplement\s+(?:a|an|the)?\s*(feature|endpoint|function|module|component|api)\b`)

func promptRequestsFullReplacement(prompt string) bool {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	if lower == "" {
		return false
	}

	explicitReplace := []string{
		"overwrite",
		"replace the file",
		"replace file",
		"rewrite the file",
		"rewrite whole file",
		"rewrite the whole file",
		"rewrite entire file",
		"rewrite the entire file",
		"recreate the file",
		"full replacement",
		"from scratch",
		"start over",
		"regenerate file",
		"reset file",
	}
	for _, k := range explicitReplace {
		if strings.Contains(lower, k) {
			return true
		}
	}
	if strings.Contains(lower, "rewrite") && strings.Contains(lower, "file") &&
		(strings.Contains(lower, "whole") || strings.Contains(lower, "entire") || strings.Contains(lower, "completely")) {
		return true
	}

	incrementalMarkers := []string{
		" add ",
		"modify",
		"update",
		"change",
		"append",
		"after ",
		"also ",
		"function",
		"keep ",
	}
	for _, k := range incrementalMarkers {
		if strings.Contains(lower, k) {
			return false
		}
	}

	createFileMarkers := []string{
		"create file",
		"create a file",
		"new file",
		"scaffold",
		"generate file",
	}
	for _, k := range createFileMarkers {
		if strings.Contains(lower, k) {
			return true
		}
	}

	if _, ok := inferPathFromPrompt(lower); ok {
		if strings.Contains(lower, "create ") || strings.Contains(lower, "build ") || strings.Contains(lower, "generate ") || strings.Contains(lower, "write ") {
			return true
		}
	}
	return false
}

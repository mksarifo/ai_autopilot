package runtime

import (
	"regexp"
	"strings"

	"autopilot/internal/agents"
)

var delegatePromptNoisePattern = regexp.MustCompile(`[^a-z0-9._/-]+`)

var delegatePromptStopWords = map[string]struct{}{
	"a": {}, "an": {}, "the": {}, "please": {}, "to": {}, "for": {}, "in": {}, "on": {}, "of": {}, "and": {},
	"with": {}, "using": {}, "via": {}, "agent": {}, "delegate": {}, "delegation": {}, "task": {}, "now": {},
}

func delegatePairKey(fromAgent, toAgent string) string {
	return strings.ToLower(strings.TrimSpace(fromAgent) + "->" + strings.TrimSpace(toAgent))
}

func delegatePromptKey(prompt string) string {
	normalized := strings.ToLower(strings.TrimSpace(prompt))
	if normalized == "" {
		return ""
	}
	normalized = delegatePromptNoisePattern.ReplaceAllString(normalized, " ")
	fields := strings.Fields(normalized)
	if len(fields) == 0 {
		return ""
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if len(f) <= 1 {
			continue
		}
		if _, stop := delegatePromptStopWords[f]; stop {
			continue
		}
		out = append(out, f)
		if len(out) >= 64 {
			break
		}
	}
	if len(out) == 0 {
		out = fields
	}
	return strings.Join(out, " ")
}

func (r *Runtime) inferDelegateAgentID(delegatePrompt, parentPrompt string) string {
	text := strings.ToLower(strings.TrimSpace(delegatePrompt + " " + parentPrompt))
	if text == "" {
		return r.pickAvailableDelegateAgent(agents.AgentEditor, agents.AgentPlanner, agents.AgentRunner)
	}
	if strings.Contains(text, "editor agent") || strings.Contains(text, "to editor") {
		if id := r.pickAvailableDelegateAgent(agents.AgentEditor); id != "" {
			return id
		}
	}
	if strings.Contains(text, "runner agent") || strings.Contains(text, "to runner") {
		if id := r.pickAvailableDelegateAgent(agents.AgentRunner); id != "" {
			return id
		}
	}
	if strings.Contains(text, "planner agent") || strings.Contains(text, "to planner") {
		if id := r.pickAvailableDelegateAgent(agents.AgentPlanner); id != "" {
			return id
		}
	}

	runHints := []string{"run ", "execute", "command", "shell", "terminal", "go test", "npm test", "pytest", "benchmark"}
	for _, h := range runHints {
		if strings.Contains(text, h) {
			if id := r.pickAvailableDelegateAgent(agents.AgentRunner, agents.AgentEditor, agents.AgentPlanner); id != "" {
				return id
			}
		}
	}
	planHints := []string{"plan", "outline", "analy", "reason", "design", "strategy", "summarize"}
	for _, h := range planHints {
		if strings.Contains(text, h) {
			if id := r.pickAvailableDelegateAgent(agents.AgentPlanner, agents.AgentEditor, agents.AgentRunner); id != "" {
				return id
			}
		}
	}
	if containsWriteKeyword(text) || strings.Contains(text, "file") || strings.Contains(text, "patch") || strings.Contains(text, "code") {
		if id := r.pickAvailableDelegateAgent(agents.AgentEditor, agents.AgentPlanner, agents.AgentRunner); id != "" {
			return id
		}
	}
	return r.pickAvailableDelegateAgent(agents.AgentEditor, agents.AgentPlanner, agents.AgentRunner)
}

func (r *Runtime) pickAvailableDelegateAgent(preferred ...string) string {
	for _, id := range preferred {
		if _, ok := r.agents[id]; ok {
			return id
		}
	}
	for id := range r.agents {
		if id != agents.AgentOrchestrator {
			return id
		}
	}
	return ""
}

func (r *Runtime) routeAgentForPrompt(requestedAgentID, prompt string) (string, string) {
	requestedAgentID = strings.TrimSpace(requestedAgentID)
	if requestedAgentID == "" {
		requestedAgentID = agents.AgentOrchestrator
	}
	if requestedAgentID != agents.AgentOrchestrator {
		return requestedAgentID, ""
	}

	text := strings.ToLower(strings.TrimSpace(prompt))
	if text == "" {
		return requestedAgentID, ""
	}

	if hasRunnerIntent(text) {
		if _, ok := r.agents[agents.AgentRunner]; ok {
			return agents.AgentRunner, "runner intent"
		}
	}
	if hasPlannerIntent(text) {
		if _, ok := r.agents[agents.AgentPlanner]; ok {
			return agents.AgentPlanner, "planner intent"
		}
	}
	if containsWriteKeyword(text) ||
		strings.Contains(text, "file") ||
		strings.Contains(text, "patch") ||
		strings.Contains(text, "refactor") ||
		strings.Contains(text, "implement") ||
		strings.Contains(text, "create project") {
		if _, ok := r.agents[agents.AgentEditor]; ok {
			return agents.AgentEditor, "editor intent"
		}
	}

	return requestedAgentID, ""
}

func hasRunnerIntent(text string) bool {
	hints := []string{
		"run ", "execute ", "command ", "shell", "terminal", "benchmark",
		"go test", "npm test", "pnpm test", "pytest", "cargo test", "make test",
	}
	for _, h := range hints {
		if strings.Contains(text, h) {
			return true
		}
	}
	return false
}

func hasPlannerIntent(text string) bool {
	hints := []string{
		"plan ", "planning", "design ", "strategy", "analyze", "analysis",
		"think through", "break down", "approach",
	}
	for _, h := range hints {
		if strings.Contains(text, h) {
			return true
		}
	}
	return false
}

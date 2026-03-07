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
		return r.pickAvailableDelegateAgent(
			agents.AgentEditor,
			agents.AgentArchitect,
			agents.AgentTester,
			agents.AgentReviewer,
			agents.AgentSecurityAnalyst,
		)
	}
	if strings.Contains(text, "editor agent") || strings.Contains(text, "to editor") {
		if id := r.pickAvailableDelegateAgent(agents.AgentEditor); id != "" {
			return id
		}
	}
	if strings.Contains(text, "architect agent") || strings.Contains(text, "to architect") {
		if id := r.pickAvailableDelegateAgent(agents.AgentArchitect); id != "" {
			return id
		}
	}
	if strings.Contains(text, "reviewer agent") || strings.Contains(text, "to reviewer") {
		if id := r.pickAvailableDelegateAgent(agents.AgentReviewer); id != "" {
			return id
		}
	}
	if strings.Contains(text, "security analyst") || strings.Contains(text, "security_analyst") || strings.Contains(text, "to security") {
		if id := r.pickAvailableDelegateAgent(agents.AgentSecurityAnalyst); id != "" {
			return id
		}
	}
	if strings.Contains(text, "tester agent") || strings.Contains(text, "to tester") {
		if id := r.pickAvailableDelegateAgent(agents.AgentTester); id != "" {
			return id
		}
	}

	runHints := []string{"run ", "execute", "command", "shell", "terminal", "go test", "npm test", "pytest", "benchmark"}
	for _, h := range runHints {
		if strings.Contains(text, h) {
			if id := r.pickAvailableDelegateAgent(agents.AgentTester, agents.AgentEditor, agents.AgentArchitect); id != "" {
				return id
			}
		}
	}
	designHints := []string{"design", "architecture", "api", "interface", "schema", "contract"}
	for _, h := range designHints {
		if strings.Contains(text, h) {
			if id := r.pickAvailableDelegateAgent(agents.AgentArchitect, agents.AgentReviewer, agents.AgentEditor); id != "" {
				return id
			}
		}
	}
	reviewHints := []string{"review", "quality", "best practice", "smell", "maintainability"}
	for _, h := range reviewHints {
		if strings.Contains(text, h) {
			if id := r.pickAvailableDelegateAgent(agents.AgentReviewer, agents.AgentArchitect, agents.AgentEditor); id != "" {
				return id
			}
		}
	}
	securityHints := []string{"security", "threat", "vulnerability", "auth", "permission", "secret", "xss", "csrf", "injection"}
	for _, h := range securityHints {
		if strings.Contains(text, h) {
			if id := r.pickAvailableDelegateAgent(agents.AgentSecurityAnalyst, agents.AgentReviewer, agents.AgentArchitect); id != "" {
				return id
			}
		}
	}
	planHints := []string{"plan", "outline", "analy", "reason", "strategy", "summarize"}
	for _, h := range planHints {
		if strings.Contains(text, h) {
			if id := r.pickAvailableDelegateAgent(agents.AgentArchitect, agents.AgentReviewer, agents.AgentEditor); id != "" {
				return id
			}
		}
	}
	if containsWriteKeyword(text) || strings.Contains(text, "file") || strings.Contains(text, "patch") || strings.Contains(text, "code") {
		if id := r.pickAvailableDelegateAgent(agents.AgentEditor, agents.AgentArchitect, agents.AgentTester); id != "" {
			return id
		}
	}
	return r.pickAvailableDelegateAgent(
		agents.AgentEditor,
		agents.AgentArchitect,
		agents.AgentTester,
		agents.AgentReviewer,
		agents.AgentSecurityAnalyst,
	)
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

	if hasTesterIntent(text) {
		if _, ok := r.agents[agents.AgentTester]; ok {
			return agents.AgentTester, "tester intent"
		}
	}
	if hasArchitectIntent(text) {
		if _, ok := r.agents[agents.AgentArchitect]; ok {
			return agents.AgentArchitect, "architect intent"
		}
	}
	if hasReviewerIntent(text) {
		if _, ok := r.agents[agents.AgentReviewer]; ok {
			return agents.AgentReviewer, "reviewer intent"
		}
	}
	if hasSecurityIntent(text) {
		if _, ok := r.agents[agents.AgentSecurityAnalyst]; ok {
			return agents.AgentSecurityAnalyst, "security intent"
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

func hasTesterIntent(text string) bool {
	hints := []string{
		"run ", "execute ", "command ", "shell", "terminal", "benchmark",
		"go test", "npm test", "pnpm test", "pytest", "cargo test", "make test", "coverage",
	}
	for _, h := range hints {
		if strings.Contains(text, h) {
			return true
		}
	}
	return false
}

func hasArchitectIntent(text string) bool {
	hints := []string{
		"plan ", "planning", "design ", "architecture", "api", "strategy", "analyze", "analysis",
		"think through", "break down", "approach",
	}
	for _, h := range hints {
		if strings.Contains(text, h) {
			return true
		}
	}
	return false
}

func hasReviewerIntent(text string) bool {
	hints := []string{"review", "code review", "quality", "best practice", "smell", "maintainability"}
	for _, h := range hints {
		if strings.Contains(text, h) {
			return true
		}
	}
	return false
}

func hasSecurityIntent(text string) bool {
	hints := []string{"security", "threat model", "vulnerability", "auth", "permission", "secret", "injection"}
	for _, h := range hints {
		if strings.Contains(text, h) {
			return true
		}
	}
	return false
}

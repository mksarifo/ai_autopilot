package specflow

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

func validateRequirementsDocument(content string) error {
	lower := strings.ToLower(content)
	for _, h := range []string{"# requirements document", "## introduction", "## requirements"} {
		if !strings.Contains(lower, h) {
			return fmt.Errorf("requirements missing heading: %s", h)
		}
	}
	if !strings.Contains(lower, "**user story:**") {
		return fmt.Errorf("requirements missing user story entries")
	}
	if !strings.Contains(lower, "shall") {
		return fmt.Errorf("requirements missing EARS-style SHALL criteria")
	}
	requirementCount := len(regexp.MustCompile(`(?m)^###\s+Requirement\s+\d+\s*$`).FindAllStringIndex(content, -1))
	if requirementCount < 5 {
		return fmt.Errorf("requirements must include at least 5 requirement sections")
	}
	storyCount := len(regexp.MustCompile(`(?mi)^\*\*User Story:\*\*`).FindAllStringIndex(content, -1))
	if storyCount < requirementCount {
		return fmt.Errorf("requirements must include one user story per requirement section")
	}
	shallCount := strings.Count(lower, " shall ")
	if shallCount < requirementCount*2 {
		return fmt.Errorf("requirements must include at least two SHALL criteria per requirement section")
	}
	return nil
}

func validateDesignDocument(content string) error {
	lower := strings.ToLower(content)
	required := []string{
		"## overview",
		"## architecture",
		"## components and interfaces",
		"## data models",
		"## error handling",
		"## testing strategy",
	}
	for _, h := range required {
		if !strings.Contains(lower, h) {
			return fmt.Errorf("design missing section: %s", h)
		}
	}
	if len(strings.TrimSpace(content)) < 1200 {
		return fmt.Errorf("design is too short; provide a more exhaustive design (>=1200 chars)")
	}
	for _, h := range required {
		bodyLen := sectionBodyLength(content, h)
		if bodyLen < 120 {
			return fmt.Errorf("design section %s is too brief; expand implementation details", h)
		}
	}
	return nil
}

func sectionBodyLength(content string, sectionHeadingLower string) int {
	lower := strings.ToLower(content)
	start := strings.Index(lower, sectionHeadingLower)
	if start < 0 {
		return 0
	}
	sectionStart := start + len(sectionHeadingLower)
	next := strings.Index(lower[sectionStart:], "\n## ")
	sectionEnd := len(content)
	if next >= 0 {
		sectionEnd = sectionStart + next
	}
	body := strings.TrimSpace(content[sectionStart:sectionEnd])
	return len(body)
}

func ensureFileExists(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir file dir: %w", err)
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat file: %w", err)
	}
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		return fmt.Errorf("create file: %w", err)
	}
	return nil
}

var workspacePathPattern = regexp.MustCompile(`[^a-zA-Z0-9_./-]+`)

const (
	minClarificationQuestions = 5
	maxClarificationQuestions = 7
)

func buildClarificationPrompt(initialPrompt string, previousSummary string, feedback string) string {
	var b strings.Builder
	b.WriteString("Clarify the feature request by asking focused clarification questions first. ")
	b.WriteString("Return only a final envelope after clarification.\n")
	b.WriteString("Do not call any tool. Do not delegate. Emit type=final only.\n\n")
	b.WriteString("Original request:\n")
	b.WriteString(strings.TrimSpace(initialPrompt))
	b.WriteString("\n")
	if strings.TrimSpace(previousSummary) != "" {
		b.WriteString("\nCurrent clarification draft:\n")
		b.WriteString(strings.TrimSpace(previousSummary))
		b.WriteString("\n")
	}
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\nUser feedback for revision:\n")
		b.WriteString(strings.TrimSpace(feedback))
		b.WriteString("\n")
	}
	b.WriteString("\nOutput format (exact headings):\n")
	b.WriteString("1) Feature summary\n")
	b.WriteString("2) Clarifying questions\n")
	b.WriteString("3) Assumptions if unanswered\n")
	b.WriteString("4) Draft acceptance criteria\n")
	b.WriteString("\nRequirements:\n")
	b.WriteString("- Ask 5-7 concrete questions that reduce implementation ambiguity.\n")
	b.WriteString("- Questions must be based on the actual request context and constraints.\n")
	b.WriteString("- Questions must be answerable by the user in short form.\n")
	b.WriteString("- Keep all content specific to the requested feature.\n")
	return b.String()
}

func synthesizeClarification(initialPrompt, previousSummary, feedback string) string {
	initialPrompt = strings.TrimSpace(initialPrompt)
	previousSummary = strings.TrimSpace(previousSummary)
	feedback = strings.TrimSpace(feedback)

	summary := initialPrompt
	if summary == "" {
		summary = "Implement the requested feature."
	}

	var b strings.Builder
	b.WriteString("Feature summary:\n")
	b.WriteString("- ")
	b.WriteString(summary)
	b.WriteString("\n\nClarifying questions:\n")
	for _, q := range buildFallbackClarificationQuestions(summary, feedback) {
		b.WriteString("- ")
		b.WriteString(q)
		b.WriteString("\n")
	}
	b.WriteString("\nAssumptions if unanswered:\n")
	b.WriteString("- Work should be scoped to the current workspace.\n")
	b.WriteString("- Existing project conventions and safety rules should be preserved.\n")
	if previousSummary != "" {
		b.WriteString("- Previous clarification context should be treated as baseline unless superseded by new feedback.\n")
	}
	b.WriteString("\nDraft acceptance criteria:\n")
	b.WriteString("- WHEN a core user action is triggered THEN the app SHALL respond within the documented UX flow.\n")
	b.WriteString("- IF invalid input is provided THEN the app SHALL show validation feedback without crashing.\n")
	b.WriteString("- WHEN state changes THEN the app SHALL persist data according to chosen storage strategy.\n")
	b.WriteString("\nOpen points:\n")
	if feedback != "" {
		b.WriteString("- Confirm this feedback is correctly interpreted in the next draft: ")
		b.WriteString(feedback)
		b.WriteString("\n")
	}
	b.WriteString("- Confirm exact scope boundaries (MVP vs extended behavior).\n")
	b.WriteString("- Confirm acceptance criteria and completion signals for implementation.\n")
	return b.String()
}

func buildFallbackClarificationQuestions(summary, feedback string) []string {
	ctx := strings.ToLower(strings.TrimSpace(summary + " " + feedback))
	focus := deriveFeatureFocus(summary)
	questions := make([]string, 0, maxClarificationQuestions+2)

	add := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		questions = append(questions, q)
	}

	scopeProvided := containsAnyToken(ctx, "mvp", "scope", "phase 1", "phase one", "v1", "must-have", "must have")
	if !scopeProvided {
		add(fmt.Sprintf("For %s, what is strictly in scope for v1 and what must be deferred?", focus))
	}

	stackMentions := selectMentionedTerms(ctx, []string{
		"electron", "react", "vue", "svelte", "vite", "next.js", "nextjs", "nuxt",
		"flask", "django", "fastapi", "go", "python", "typescript", "javascript",
	})
	if len(stackMentions) == 0 {
		add("Which language/framework stack should be used for v1?")
	} else {
		add(fmt.Sprintf("Confirm the intended stack for v1: %s?", joinNaturalList(stackMentions)))
	}

	switch {
	case containsAnyToken(ctx, "electron", "desktop", "windows", "macos", "linux"):
		platformMentions := selectMentionedTerms(ctx, []string{"macos", "windows", "linux"})
		if len(platformMentions) > 0 {
			add(fmt.Sprintf("Which desktop targets are required in v1 (%s)?", joinNaturalList(platformMentions)))
		} else {
			add("Which desktop targets are required in v1 (macOS, Windows, Linux)?")
		}
		add("Should v1 include packaged installers, or only local development run scripts?")
	case containsAnyToken(ctx, "web", "browser", "react", "vue", "vite", "nextjs", "next.js", "svelte"):
		add("What browser support matrix is required (latest Chrome/Firefox/Safari/Edge only, or broader)?")
	case containsAnyToken(ctx, "cli", "command-line", "terminal"):
		add("Which operating systems and shells must the CLI support?")
	default:
		add("What is the primary runtime target for v1 (web app, desktop app, CLI, or backend service)?")
	}

	if containsAnyToken(ctx, "todo", "task", "kanban", "checklist") {
		add("Which task fields and behaviors are required in v1 (status model, due date, priority, tags, reminders)?")
	} else {
		add("What are the core data entities and minimum fields required in v1?")
	}

	switch {
	case containsAnyToken(ctx, "supabase"):
		add("For Supabase, which schema/tables and auth mode are required in v1?")
	case containsAnyToken(ctx, "firebase"):
		add("For Firebase, which collections, security rules, and auth flow are required in v1?")
	case containsAnyToken(ctx, "postgres", "mysql", "mongodb", "database", "backend", "api"):
		add("Which backend/data contracts are fixed for v1, and which are still negotiable?")
	default:
		add("How should data be persisted in v1 (local-only, file/sqlite, or remote backend)?")
	}

	authMentioned := containsAnyToken(ctx, "auth", "login", "oauth", "sso", "account", "permission", "role", "rbac", "user")
	if authMentioned {
		add("What authentication/authorization behavior is required in v1 (roles, session model, access boundaries)?")
	} else {
		add("Is v1 single-user/no-auth, or must login/permissions be included?")
	}

	if containsAnyToken(ctx, "offline", "sync", "synchronization", "real-time", "realtime", "collaboration") {
		add("What sync behavior is required (offline-first, conflict handling, real-time updates, freshness guarantees)?")
	}

	constraintMentioned := containsAnyToken(ctx, "performance", "latency", "security", "accessibility", "a11y", "compliance", "privacy")
	if constraintMentioned {
		add("Which non-functional constraints are strict for v1 (performance, security, accessibility, compliance)?")
	} else {
		add("Do you have non-negotiable constraints for v1 (security, performance, accessibility, compliance)?")
	}

	add("What are the concrete done criteria for v1 (must-pass user flows, tests, and quality gates)?")

	questions = dedupeQuestions(questions)
	if len(questions) > maxClarificationQuestions {
		questions = questions[:maxClarificationQuestions]
	}

	fallbackTail := []string{
		"Are there any non-negotiable constraints (security, performance, accessibility, compliance)?",
		"Do you have preferred project conventions (language, libraries, folder structure, test level)?",
		"What external integrations or services are required in v1?",
	}
	for _, q := range fallbackTail {
		if len(questions) >= minClarificationQuestions {
			break
		}
		questions = append(questions, q)
		questions = dedupeQuestions(questions)
	}
	if len(questions) > maxClarificationQuestions {
		questions = questions[:maxClarificationQuestions]
	}
	return questions
}

func extractClarificationQuestions(clarification, initialPrompt, feedback string) []string {
	lines := strings.Split(strings.ReplaceAll(clarification, "\r\n", "\n"), "\n")
	questions := make([]string, 0, maxClarificationQuestions+2)
	inQuestions := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "clarifying questions") {
			inQuestions = true
			continue
		}
		if !inQuestions {
			continue
		}
		if isLikelySectionHeading(line) && !looksLikeQuestionLine(line) {
			break
		}
		question := normalizeQuestionLine(line)
		if question == "" {
			continue
		}
		questions = append(questions, question)
		if len(questions) >= maxClarificationQuestions {
			break
		}
	}
	questions = dedupeQuestions(questions)
	if len(questions) < minClarificationQuestions {
		fallback := buildFallbackClarificationQuestions(initialPrompt, feedback)
		for _, q := range fallback {
			if len(questions) >= minClarificationQuestions {
				break
			}
			questions = append(questions, q)
			questions = dedupeQuestions(questions)
		}
	}
	if len(questions) > maxClarificationQuestions {
		questions = questions[:maxClarificationQuestions]
	}
	if len(questions) < minClarificationQuestions {
		questions = append(questions, buildFallbackClarificationQuestions(initialPrompt, feedback)...)
		questions = dedupeQuestions(questions)
		if len(questions) > maxClarificationQuestions {
			questions = questions[:maxClarificationQuestions]
		}
	}
	return questions
}

func isLikelySectionHeading(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "#") {
		return true
	}
	if strings.HasSuffix(trimmed, ":") {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, heading := range []string{
		"feature summary",
		"assumptions",
		"draft acceptance criteria",
		"acceptance criteria",
		"open points",
		"captured answers",
	} {
		if strings.Contains(lower, heading) {
			return true
		}
	}
	return false
}

func looksLikeQuestionLine(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
		return true
	}
	if isNumericListPrefix(line) {
		return true
	}
	return strings.HasSuffix(line, "?")
}

func isNumericListPrefix(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	i := strings.IndexFunc(line, func(r rune) bool { return r < '0' || r > '9' })
	if i <= 0 || i >= len(line)-1 {
		return false
	}
	if line[i] != '.' && line[i] != ')' {
		return false
	}
	return line[i+1] == ' '
}

func normalizeQuestionLine(line string) string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "- ")
	line = strings.TrimPrefix(line, "* ")
	line = strings.TrimSpace(line)
	if isNumericListPrefix(line) {
		i := strings.IndexFunc(line, func(r rune) bool { return r < '0' || r > '9' })
		if i > 0 && i < len(line)-1 {
			line = strings.TrimSpace(line[i+1:])
		}
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	if !strings.Contains(line, "?") {
		line = strings.TrimSuffix(line, ".")
		line += "?"
	}
	return line
}

func dedupeQuestions(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, q := range in {
		q = strings.Join(strings.Fields(strings.TrimSpace(q)), " ")
		if q == "" {
			continue
		}
		key := strings.ToLower(q)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, q)
	}
	return out
}

func containsAnyToken(s string, tokens ...string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return false
	}
	for _, token := range tokens {
		token = strings.ToLower(strings.TrimSpace(token))
		if token == "" {
			continue
		}
		if strings.Contains(s, token) {
			return true
		}
	}
	return false
}

func selectMentionedTerms(ctx string, ordered []string) []string {
	ctx = strings.ToLower(strings.TrimSpace(ctx))
	if ctx == "" {
		return nil
	}
	out := make([]string, 0, len(ordered))
	seen := map[string]struct{}{}
	for _, term := range ordered {
		t := strings.ToLower(strings.TrimSpace(term))
		if t == "" || !strings.Contains(ctx, t) {
			continue
		}
		label := strings.ReplaceAll(t, "nextjs", "next.js")
		if _, ok := seen[label]; ok {
			continue
		}
		seen[label] = struct{}{}
		out = append(out, label)
	}
	return out
}

func joinNaturalList(values []string) string {
	if len(values) == 0 {
		return ""
	}
	if len(values) == 1 {
		return values[0]
	}
	if len(values) == 2 {
		return values[0] + " and " + values[1]
	}
	return strings.Join(values[:len(values)-1], ", ") + ", and " + values[len(values)-1]
}

func deriveFeatureFocus(summary string) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(summary)), " ")
	if clean == "" {
		return "this feature"
	}
	lower := strings.ToLower(clean)
	for _, prefix := range []string{
		"create ",
		"build ",
		"implement ",
		"make ",
		"develop ",
		"generate ",
		"design ",
		"add ",
	} {
		if strings.HasPrefix(lower, prefix) {
			clean = strings.TrimSpace(clean[len(prefix):])
			break
		}
	}
	if clean == "" {
		return "this feature"
	}
	if len(clean) > 90 {
		clean = strings.TrimSpace(clean[:90]) + "..."
	}
	return clean
}

func clarificationQuestionPrompt(st State) string {
	total := len(st.ClarificationQuestions)
	idx := st.ClarificationQuestionIdx
	if idx < 0 {
		idx = 0
	}
	if idx >= total {
		return "Clarification questions completed."
	}
	return fmt.Sprintf("Clarification question %d/%d: %s", idx+1, total, st.ClarificationQuestions[idx])
}

func formatClarificationAnswersFeedback(st State, latestAnswer string) string {
	lines := make([]string, 0, len(st.ClarificationQuestions)+2)
	lines = append(lines, "Clarification answers:")
	if len(st.ClarificationQuestions) == 0 {
		lines = append(lines, "- (none)")
	} else {
		for idx, q := range st.ClarificationQuestions {
			answer := strings.TrimSpace(st.ClarificationAnswers[q])
			if answer == "" && idx == st.ClarificationQuestionIdx-1 {
				answer = strings.TrimSpace(latestAnswer)
			}
			if answer == "" {
				answer = "(unanswered)"
			}
			lines = append(lines, fmt.Sprintf("%d. Q: %s", idx+1, q))
			lines = append(lines, fmt.Sprintf("   A: %s", answer))
		}
	}
	return strings.Join(lines, "\n")
}

func mergeClarificationWithAnswers(draft string, st State) string {
	draft = strings.TrimSpace(draft)
	var b strings.Builder
	if draft != "" {
		b.WriteString(draft)
		b.WriteString("\n\n")
	}
	b.WriteString("Captured answers:\n")
	keys := make([]string, 0, len(st.ClarificationAnswers))
	for q := range st.ClarificationAnswers {
		keys = append(keys, q)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		return questionOrder(keys[i], st.ClarificationQuestions) < questionOrder(keys[j], st.ClarificationQuestions)
	})
	if len(keys) == 0 {
		b.WriteString("- (none)\n")
		return b.String()
	}
	for idx, q := range keys {
		a := strings.TrimSpace(st.ClarificationAnswers[q])
		if a == "" {
			a = "(unanswered)"
		}
		b.WriteString(fmt.Sprintf("%d. Q: %s\n", idx+1, q))
		b.WriteString(fmt.Sprintf("   A: %s\n", a))
	}
	return strings.TrimSpace(b.String())
}

func questionOrder(question string, ordered []string) int {
	for idx, q := range ordered {
		if strings.EqualFold(strings.TrimSpace(q), strings.TrimSpace(question)) {
			return idx
		}
	}
	return len(ordered) + 1
}

func sanitizeDocPath(path string) string {
	path = filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	path = workspacePathPattern.ReplaceAllString(path, "")
	return strings.TrimPrefix(path, "./")
}

func buildRequirementsPrompt(docPath string, clarified string, feedback string) string {
	docPath = sanitizeDocPath(docPath)
	specDir := sanitizeDocPath(filepath.Dir(docPath))
	var b strings.Builder
	b.WriteString("Create or update the requirements document for this feature.\n")
	b.WriteString("STRICT path policy:\n")
	b.WriteString("- You may write ONLY this file: ")
	b.WriteString(docPath)
	b.WriteString("\n")
	b.WriteString("- You must NOT create or modify any file under prompts/ (especially prompts/autopilot_spec.txt).\n")
	b.WriteString("- You must NOT write outside ")
	b.WriteString(specDir)
	b.WriteString("/\n")
	b.WriteString("Create or update the requirements document for this feature. ")
	b.WriteString("You MUST use write_file to write exactly this path: ")
	b.WriteString(docPath)
	b.WriteString(" with create_dirs=true and overwrite=true.\n")
	b.WriteString("Use args as a JSON object, not args.json wrapper text. Example:\n")
	b.WriteString(`{"type":"tool_call","id":"call_1","name":"write_file","args":{"path":"` + docPath + `","content":"...","create_dirs":true,"overwrite":true}}` + "\n")
	b.WriteString("Do not ask questions first; produce an initial complete draft now.\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("This is a revision. Apply user feedback and rewrite the whole file.\n")
	}
	b.WriteString("Exhaustiveness requirements:\n")
	b.WriteString("- Include at least 5 requirement sections.\n")
	b.WriteString("- Each requirement must include exactly one user story and at least 2 EARS criteria.\n")
	b.WriteString("- Cover functional behavior, edge cases, validation, failure modes, and non-functional constraints.\n")
	b.WriteString("\nStructure requirements.md exactly like:\n")
	b.WriteString("# Requirements Document\n\n")
	b.WriteString("## Introduction\n\n")
	b.WriteString("Brief feature summary.\n\n")
	b.WriteString("## Requirements\n\n")
	b.WriteString("### Requirement 1\n\n")
	b.WriteString("**User Story:** As a [role], I want [feature], so that [benefit]\n\n")
	b.WriteString("#### Acceptance Criteria\n\n")
	b.WriteString("1. WHEN [event] THEN [system] SHALL [response]\n")
	b.WriteString("2. IF [precondition] THEN [system] SHALL [response]\n\n")
	b.WriteString("Use EARS format for all acceptance criteria and include edge cases.\n")
	b.WriteString("\nFeature clarification:\n")
	b.WriteString(strings.TrimSpace(clarified))
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\n\nUser feedback to incorporate:\n")
		b.WriteString(strings.TrimSpace(feedback))
	}
	b.WriteString("\n\nAfter successful write_file, return final envelope summarizing completion.")
	return b.String()
}

func buildDesignPrompt(requirementsPath, designPath string, feedback string) string {
	requirementsPath = sanitizeDocPath(requirementsPath)
	designPath = sanitizeDocPath(designPath)
	specDir := sanitizeDocPath(filepath.Dir(designPath))
	var b strings.Builder
	b.WriteString("Create or update the design document for this feature.\n")
	b.WriteString("STRICT path policy:\n")
	b.WriteString("- You may write ONLY this file: ")
	b.WriteString(designPath)
	b.WriteString("\n")
	b.WriteString("- You must NOT create or modify any file under prompts/ (especially prompts/autopilot_spec.txt).\n")
	b.WriteString("- You must NOT write outside ")
	b.WriteString(specDir)
	b.WriteString("/\n")
	b.WriteString("Create or update the design document for this feature. ")
	b.WriteString("First read requirements from ")
	b.WriteString(requirementsPath)
	b.WriteString(" using read_file. Then write design to ")
	b.WriteString(designPath)
	b.WriteString(" using write_file with create_dirs=true and overwrite=true.\n")
	b.WriteString("Use args as a JSON object, not args.json wrapper text. Example:\n")
	b.WriteString(`{"type":"tool_call","id":"call_1","name":"write_file","args":{"path":"` + designPath + `","content":"...","create_dirs":true,"overwrite":true}}` + "\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("This is a revision; incorporate user feedback into the design.\n")
	}
	b.WriteString("Design document MUST include these sections exactly:\n")
	b.WriteString("## Overview\n## Architecture\n## Components and Interfaces\n## Data Models\n## Error Handling\n## Testing Strategy\n")
	b.WriteString("Exhaustiveness requirements:\n")
	b.WriteString("- Provide concrete component boundaries, interfaces, and data contracts.\n")
	b.WriteString("- For each section, include implementation-level details, tradeoffs, and failure handling.\n")
	b.WriteString("- Include test strategy by layer (unit/integration/e2e) with key scenarios.\n")
	b.WriteString("- Keep the document detailed (target >=1200 chars).\n")
	b.WriteString("Use repository-local research via project_tree/rg_search/read_file where needed and include rationale for decisions.\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\nUser feedback to incorporate:\n")
		b.WriteString(strings.TrimSpace(feedback))
		b.WriteString("\n")
	}
	b.WriteString("After successful write_file, return final envelope summarizing completion.")
	return b.String()
}

func buildTasksPrompt(requirementsPath, designPath, tasksPath string, feedback string) string {
	requirementsPath = sanitizeDocPath(requirementsPath)
	designPath = sanitizeDocPath(designPath)
	tasksPath = sanitizeDocPath(tasksPath)
	specDir := sanitizeDocPath(filepath.Dir(tasksPath))
	var b strings.Builder
	b.WriteString("Create or update the implementation tasks document for this feature.\n")
	b.WriteString("STRICT path policy:\n")
	b.WriteString("- You may write ONLY this file: ")
	b.WriteString(tasksPath)
	b.WriteString("\n")
	b.WriteString("- You must NOT create or modify any file under prompts/ (especially prompts/autopilot_spec.txt).\n")
	b.WriteString("- You must NOT write outside ")
	b.WriteString(specDir)
	b.WriteString("/\n")
	b.WriteString("Create or update the implementation tasks document for this feature. ")
	b.WriteString("Read requirements from ")
	b.WriteString(requirementsPath)
	b.WriteString(" and design from ")
	b.WriteString(designPath)
	b.WriteString(". Write tasks to ")
	b.WriteString(tasksPath)
	b.WriteString(" using write_file with create_dirs=true and overwrite=true.\n")
	b.WriteString("Use args as a JSON object, not args.json wrapper text. Example:\n")
	b.WriteString(`{"type":"tool_call","id":"call_1","name":"write_file","args":{"path":"` + tasksPath + `","content":"...","create_dirs":true,"overwrite":true}}` + "\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("This is a revision; incorporate user feedback into tasks.\n")
	}
	b.WriteString("Tasks rules:\n")
	b.WriteString("- Numbered checkbox list with max 2 hierarchy levels\n")
	b.WriteString("- Only coding tasks (write/modify/test code)\n")
	b.WriteString("- Each task must include requirements references\n")
	b.WriteString("- Each task must include implementation detail bullets\n")
	b.WriteString("- Provide an exhaustive breakdown (at least 10 tasks)\n")
	b.WriteString("- Mark independent tasks with [parallel:<group>] (or [p:<group>]) so runtime can execute them concurrently\n")
	b.WriteString("- Use format:\n")
	b.WriteString("  - [ ] 1. Task title [parallel:foundation]\n")
	b.WriteString("  - [ ] 1.1 Subtask title [parallel:foundation]\n")
	b.WriteString("    - Implementation detail bullet\n")
	b.WriteString("    - _Requirements: 1.1, 2.3_\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\nUser feedback to incorporate:\n")
		b.WriteString(strings.TrimSpace(feedback))
		b.WriteString("\n")
	}
	b.WriteString("After successful write_file, return final envelope summarizing completion.")
	return b.String()
}

func buildTaskExecutionPrompt(requirementsPath, designPath, tasksPath string, task taskItem, attempt int, lastErr error) string {
	requirementsPath = sanitizeDocPath(requirementsPath)
	designPath = sanitizeDocPath(designPath)
	tasksPath = sanitizeDocPath(tasksPath)
	var b strings.Builder
	b.WriteString("Implement exactly one task from the approved implementation plan.\n")
	b.WriteString("Task to execute: ")
	b.WriteString(task.Number)
	b.WriteString(". ")
	b.WriteString(strings.TrimSpace(task.Title))
	b.WriteString("\n")
	if strings.TrimSpace(task.ParallelGroup) != "" {
		b.WriteString("Parallel group: ")
		b.WriteString(task.ParallelGroup)
		b.WriteString("\n")
	}
	if strings.TrimSpace(task.Requirements) != "" {
		b.WriteString("Task requirement refs: ")
		b.WriteString(task.Requirements)
		b.WriteString("\n")
	}
	b.WriteString("Read and follow these docs first:\n")
	b.WriteString("- ")
	b.WriteString(requirementsPath)
	b.WriteString("\n- ")
	b.WriteString(designPath)
	b.WriteString("\n- ")
	b.WriteString(tasksPath)
	b.WriteString("\n")
	if attempt > 1 {
		b.WriteString(fmt.Sprintf("Retry attempt: %d.\n", attempt))
		if lastErr != nil {
			b.WriteString("Previous attempt failed with:\n")
			b.WriteString(strings.TrimSpace(lastErr.Error()))
			b.WriteString("\n")
		}
	}
	b.WriteString("Execution rules:\n")
	b.WriteString("- Implement code changes for this task only.\n")
	b.WriteString("- Do not edit tasks.md status markers.\n")
	b.WriteString("- Never write to .autopilot/specs/ documents during task execution.\n")
	b.WriteString("- Avoid repeating the same failing tool call.\n")
	b.WriteString("- If write_file reports existing file conflict, use apply_patch or overwrite=true explicitly.\n")
	b.WriteString("- After successful writes/tests, return final immediately.\n")
	b.WriteString("- Keep the run concise (target <=8 tool calls).\n")
	b.WriteString("Use tools as needed; after completing the task return final envelope summarizing completed code changes and tests.")
	return b.String()
}

package specflow

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	requirementsSectionHeaderPattern     = regexp.MustCompile(`(?m)^###\s+Requirement\s*\d+(?:\s*:\s*.+)?\s*$`)
	requirementsUserStoryPattern         = regexp.MustCompile(`(?mi)^\*\*User Story:\*\*`)
	requirementsAcceptanceHeadingPattern = regexp.MustCompile(`(?mi)^####\s+Acceptance Criteria\s*$`)
	requirementWhenPattern               = regexp.MustCompile(`(?mi)^\s*\d+\.\s*when\b`)
	requirementIfPattern                 = regexp.MustCompile(`(?mi)^\s*\d+\.\s*if\b`)
	alignmentTokenPattern                = regexp.MustCompile(`[a-z0-9][a-z0-9+.#/_-]{2,}`)
)

func validateRequirementsDocument(content string) error {
	trimmed := strings.TrimSpace(content)
	if len(trimmed) < 2200 {
		return fmt.Errorf("requirements are too short; provide a more exhaustive specification (>=2200 chars)")
	}
	lower := strings.ToLower(content)
	for _, h := range []string{"# requirements document", "## introduction", "## requirements"} {
		if !strings.Contains(lower, h) {
			return fmt.Errorf("requirements missing heading: %s", h)
		}
	}
	sections := splitRequirementSections(content)
	if len(sections) < 7 {
		return fmt.Errorf("requirements must include at least 7 requirement sections")
	}
	for idx, section := range sections {
		reqNo := idx + 1
		storyCount := len(requirementsUserStoryPattern.FindAllStringIndex(section, -1))
		if storyCount != 1 {
			return fmt.Errorf("requirement %d must include exactly one user story", reqNo)
		}
		if !requirementsAcceptanceHeadingPattern.MatchString(section) {
			return fmt.Errorf("requirement %d is missing '#### Acceptance Criteria' heading", reqNo)
		}
		sectionLower := strings.ToLower(section)
		shallCount := strings.Count(sectionLower, " shall ")
		if shallCount < 3 {
			return fmt.Errorf("requirement %d must include at least 3 EARS SHALL criteria", reqNo)
		}
		if !requirementWhenPattern.MatchString(section) {
			return fmt.Errorf("requirement %d must include at least one WHEN ... SHALL criterion", reqNo)
		}
		if !requirementIfPattern.MatchString(section) {
			return fmt.Errorf("requirement %d must include at least one IF ... SHALL criterion", reqNo)
		}
	}
	return nil
}

func validateRequirementsClarificationAlignment(content string, answers map[string]string) error {
	if len(answers) == 0 {
		return nil
	}
	lower := strings.ToLower(content)
	for question, rawAnswer := range answers {
		answer := strings.TrimSpace(rawAnswer)
		if answer == "" || strings.EqualFold(answer, "(unanswered)") {
			continue
		}
		answerLower := strings.ToLower(answer)
		// Skip purely boolean confirmations that are too ambiguous to match.
		if answerLower == "yes" || answerLower == "no" || answerLower == "n/a" {
			continue
		}
		tokens := extractAlignmentTokens(answerLower)
		if len(tokens) == 0 {
			if len(answerLower) < 5 || !strings.Contains(lower, answerLower) {
				return fmt.Errorf("requirements do not reflect clarification answer for %q: %q", strings.TrimSpace(question), answer)
			}
			continue
		}
		matched := false
		for _, token := range tokens {
			if strings.Contains(lower, token) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("requirements do not reflect clarification answer for %q: %q", strings.TrimSpace(question), answer)
		}
	}
	return nil
}

func validateFeedbackIncorporation(content, previousContent, feedback string) error {
	feedback = strings.TrimSpace(feedback)
	if feedback == "" {
		return nil
	}
	nextNorm := normalizeComparableContent(content)
	prevNorm := normalizeComparableContent(previousContent)
	if prevNorm != "" && nextNorm == prevNorm {
		return fmt.Errorf("document was not updated after review feedback")
	}
	tokens := extractFeedbackTokens(strings.ToLower(feedback))
	if len(tokens) == 0 {
		return nil
	}
	lower := strings.ToLower(content)
	for _, token := range tokens {
		if strings.Contains(lower, token) {
			return nil
		}
	}
	return fmt.Errorf("document does not appear to reflect review feedback")
}

func normalizeComparableContent(content string) string {
	content = strings.ToLower(strings.TrimSpace(content))
	if content == "" {
		return ""
	}
	return strings.Join(strings.Fields(content), " ")
}

func extractFeedbackTokens(feedbackLower string) []string {
	stop := map[string]struct{}{
		"the": {}, "and": {}, "for": {}, "with": {}, "that": {}, "this": {}, "from": {}, "into": {}, "using": {},
		"must": {}, "should": {}, "have": {}, "has": {}, "will": {}, "need": {}, "needs": {}, "only": {}, "mode": {},
		"please": {}, "review": {}, "feedback": {}, "document": {}, "requirements": {}, "design": {}, "tasks": {},
		"update": {}, "revise": {}, "rewrite": {}, "change": {}, "changes": {}, "file": {}, "section": {}, "sections": {},
		"more": {}, "less": {}, "very": {}, "much": {}, "make": {}, "ensure": {},
	}
	raw := alignmentTokenPattern.FindAllString(feedbackLower, -1)
	out := make([]string, 0, len(raw))
	seen := map[string]struct{}{}
	for _, token := range raw {
		token = strings.TrimSpace(strings.ToLower(token))
		if len(token) < 4 {
			continue
		}
		if _, banned := stop[token]; banned {
			continue
		}
		if _, ok := seen[token]; ok {
			continue
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	return out
}

func extractAlignmentTokens(answerLower string) []string {
	stop := map[string]struct{}{
		"the": {}, "and": {}, "for": {}, "with": {}, "that": {}, "this": {}, "from": {}, "into": {}, "using": {},
		"must": {}, "should": {}, "have": {}, "has": {}, "will": {}, "need": {}, "needs": {}, "only": {}, "mode": {},
		"user": {}, "users": {}, "task": {}, "tasks": {}, "app": {}, "application": {}, "feature": {}, "project": {},
		"local": {}, "storage": {},
	}
	raw := alignmentTokenPattern.FindAllString(answerLower, -1)
	out := make([]string, 0, len(raw))
	seen := map[string]struct{}{}
	for _, token := range raw {
		token = strings.TrimSpace(strings.ToLower(token))
		if len(token) < 4 {
			continue
		}
		if _, banned := stop[token]; banned {
			continue
		}
		if _, ok := seen[token]; ok {
			continue
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	return out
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
	if len(strings.TrimSpace(content)) < 2600 {
		return fmt.Errorf("design is too short; provide a more exhaustive design (>=2600 chars)")
	}
	for _, h := range required {
		bodyLen := sectionBodyLength(content, h)
		if bodyLen < 260 {
			return fmt.Errorf("design section %s is too brief; expand implementation details", h)
		}
	}
	overviewBody := strings.ToLower(sectionBody(content, "## overview"))
	if !containsAnyToken(overviewBody, "goal", "non-goal", "assumption", "constraint") {
		return fmt.Errorf("design overview must include goals, non-goals, assumptions, and constraints")
	}
	architectureBody := strings.ToLower(sectionBody(content, "## architecture"))
	if !containsAnyToken(architectureBody, "boundary", "topology", "sequence", "flow") {
		return fmt.Errorf("design architecture must describe boundaries/topology/flows")
	}
	componentsBody := sectionBody(content, "## components and interfaces")
	if strings.Count(strings.ToLower(componentsBody), "interface") < 2 {
		return fmt.Errorf("design components and interfaces section must detail explicit interfaces")
	}
	if len(regexp.MustCompile(`(?m)^###\s+`).FindAllStringIndex(componentsBody, -1)) < 3 {
		return fmt.Errorf("design components and interfaces must include at least 3 component subsections")
	}
	dataModelsBody := strings.ToLower(sectionBody(content, "## data models"))
	if !containsAnyToken(dataModelsBody, "field", "schema", "type", "constraint") {
		return fmt.Errorf("design data models must include fields, types, and constraints")
	}
	errorBody := strings.ToLower(sectionBody(content, "## error handling"))
	errorSignals := 0
	for _, token := range []string{"retry", "timeout", "fallback", "validation", "failure", "backoff"} {
		if strings.Contains(errorBody, token) {
			errorSignals++
		}
	}
	if errorSignals < 3 {
		return fmt.Errorf("design error handling must cover retry/timeout/fallback/validation failure policies")
	}
	testingBody := strings.ToLower(sectionBody(content, "## testing strategy"))
	for _, token := range []string{"unit", "integration", "e2e"} {
		if !strings.Contains(testingBody, token) {
			return fmt.Errorf("design testing strategy must include %s testing coverage", token)
		}
	}
	return nil
}

func sectionBodyLength(content string, sectionHeadingLower string) int {
	return len(sectionBody(content, sectionHeadingLower))
}

func sectionBody(content string, sectionHeadingLower string) string {
	lower := strings.ToLower(content)
	start := strings.Index(lower, sectionHeadingLower)
	if start < 0 {
		return ""
	}
	sectionStart := start + len(sectionHeadingLower)
	next := strings.Index(lower[sectionStart:], "\n## ")
	sectionEnd := len(content)
	if next >= 0 {
		sectionEnd = sectionStart + next
	}
	return strings.TrimSpace(content[sectionStart:sectionEnd])
}

func splitRequirementSections(content string) []string {
	indexes := requirementsSectionHeaderPattern.FindAllStringIndex(content, -1)
	if len(indexes) == 0 {
		return nil
	}
	out := make([]string, 0, len(indexes))
	for i := range indexes {
		start := indexes[i][0]
		end := len(content)
		if i+1 < len(indexes) {
			end = indexes[i+1][0]
		}
		section := strings.TrimSpace(content[start:end])
		if section != "" {
			out = append(out, section)
		}
	}
	return out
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
	b.WriteString("Enhance the feature request into an implementation-ready brief for the orchestrator. ")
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
	b.WriteString("1) Enhanced feature brief\n")
	b.WriteString("2) Scope and boundaries\n")
	b.WriteString("3) Technical assumptions and defaults\n")
	b.WriteString("4) Acceptance drivers and quality gates\n")
	b.WriteString("5) Risks and open decisions\n")
	b.WriteString("\nRequirements:\n")
	b.WriteString("- Do NOT ask the user questions.\n")
	b.WriteString("- Infer sensible defaults and make assumptions explicit.\n")
	b.WriteString("- Incorporate prior clarification draft and user feedback when provided.\n")
	b.WriteString("- Keep all content specific to the requested feature.\n")
	b.WriteString("- Write the brief so the orchestrator can directly produce exhaustive requirements.\n")
	return b.String()
}

func buildFeatureNamePrompt(initialPrompt string) string {
	var b strings.Builder
	b.WriteString("Generate a short, accurate, repository-safe feature name slug for the orchestrator.\n")
	b.WriteString("Return only the slug in a final response. Do not call any tool. Do not delegate.\n\n")
	b.WriteString("User request:\n")
	b.WriteString(strings.TrimSpace(initialPrompt))
	b.WriteString("\n\nRules:\n")
	b.WriteString("- Use lowercase ASCII words separated by single hyphens.\n")
	b.WriteString("- Keep it short and specific, ideally 2 to 5 words.\n")
	b.WriteString("- Prefer the most distinguishing domain or stack terms.\n")
	b.WriteString("- Avoid generic filler such as feature, app, build, create, implement, or project unless essential.\n")
	b.WriteString("- Do not include explanations, quotes, markdown, or punctuation beyond hyphens.\n")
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
	b.WriteString("Enhanced feature brief:\n")
	b.WriteString("- ")
	b.WriteString(summary)
	b.WriteString("\n\nScope and boundaries:\n")
	b.WriteString("- Define explicit v1 scope boundaries around the requested feature.\n")
	b.WriteString("- Defer optional enhancements unless explicitly required.\n")
	b.WriteString("\nTechnical assumptions and defaults:\n")
	b.WriteString("- Work should be scoped to the current workspace.\n")
	b.WriteString("- Existing project conventions and safety rules should be preserved.\n")
	b.WriteString("- Use conservative defaults for architecture, storage, and testing when unspecified.\n")
	if previousSummary != "" {
		b.WriteString("- Previous clarification context should be treated as baseline unless superseded by new feedback.\n")
	}
	b.WriteString("\nAcceptance drivers and quality gates:\n")
	b.WriteString("- WHEN a core user action is triggered THEN the app SHALL respond within the documented UX flow.\n")
	b.WriteString("- IF invalid input is provided THEN the app SHALL show validation feedback without crashing.\n")
	b.WriteString("- WHEN state changes THEN the app SHALL persist data according to chosen storage strategy.\n")
	b.WriteString("- WHEN implementation is complete THEN automated tests SHALL cover the critical user flows.\n")
	b.WriteString("\nRisks and open decisions:\n")
	if feedback != "" {
		b.WriteString("- Confirm this feedback is correctly interpreted in the next draft: ")
		b.WriteString(feedback)
		b.WriteString("\n")
	}
	b.WriteString("- Document unresolved choices and default assumptions to minimize planning ambiguity.\n")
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

func appendDocGenerationProtocol(b *strings.Builder, docPath string) {
	b.WriteString("Execution protocol (MANDATORY):\n")
	b.WriteString("- Return only JSON envelopes (no plain text, no markdown code fences).\n")
	b.WriteString("- One envelope per assistant reply; this workflow is multi-turn (tool_call turn, then final turn).\n")
	b.WriteString("- Optional first step: one read_file call to inspect existing content/context.\n")
	b.WriteString("- Required step: one write_file call for ")
	b.WriteString(docPath)
	b.WriteString(" with FULL document content in args.content.\n")
	b.WriteString("- Do not emit final before write_file succeeds.\n")
	b.WriteString("- After successful write_file, emit exactly one final envelope.\n")
	b.WriteString("- Never output meta/protocol chatter like \"Invalid input\", \"Understood\", or \"Protocol violation\".\n")
}

func buildRequirementsPrompt(docPath string, clarified string, clarificationQuestions []string, clarificationAnswers map[string]string, feedback string) string {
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
	appendDocGenerationProtocol(&b, docPath)
	b.WriteString("Do not ask questions first; produce an initial complete draft now.\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("This is a revision. First read the existing requirements file with read_file, then rewrite the whole file.\n")
		b.WriteString("You MUST materially update the document to address every feedback point; unchanged rewrites are invalid.\n")
	}
	b.WriteString("Exhaustiveness requirements:\n")
	b.WriteString("- Include at least 7 requirement sections.\n")
	b.WriteString("- Each requirement must include exactly one user story.\n")
	b.WriteString("- Each requirement must include 3-5 EARS criteria with SHALL, including at least one WHEN and one IF criterion.\n")
	b.WriteString("- Cover functional behavior, edge cases, validation, failure modes, non-functional constraints, and observability.\n")
	b.WriteString("- Make acceptance criteria testable and implementation-directive (avoid broad language).\n")
	b.WriteString("- Target document length: >=2200 characters.\n")
	b.WriteString("\nStructure requirements.md exactly like:\n")
	b.WriteString("# Requirements Document\n\n")
	b.WriteString("## Introduction\n\n")
	b.WriteString("Feature summary and explicit scope boundaries.\n\n")
	b.WriteString("## Requirements\n\n")
	b.WriteString("### Requirement 1: <short title>\n\n")
	b.WriteString("**User Story:** As a [role], I want [feature], so that [benefit]\n\n")
	b.WriteString("#### Acceptance Criteria\n\n")
	b.WriteString("1. WHEN [event] THEN [system] SHALL [response]\n")
	b.WriteString("2. IF [precondition] THEN [system] SHALL [response]\n\n")
	b.WriteString("3. WHEN [error condition] THEN [system] SHALL [recovery/diagnostic behavior]\n\n")
	b.WriteString("Use EARS format for all acceptance criteria and include edge cases, failure modes, and non-functional constraints.\n")
	b.WriteString("\nEnhanced clarification context to incorporate:\n")
	b.WriteString(formatClarificationDecisionLog(clarified, clarificationQuestions, clarificationAnswers))
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\n\nUser feedback to incorporate:\n")
		b.WriteString(strings.TrimSpace(feedback))
	}
	b.WriteString("\n\nAfter successful write_file, return final envelope summarizing completion.")
	return b.String()
}

func formatClarificationDecisionLog(clarified string, questions []string, answers map[string]string) string {
	var b strings.Builder
	clarified = strings.TrimSpace(clarified)
	if clarified == "" {
		b.WriteString("- Clarified summary: (none provided)\n")
	} else {
		b.WriteString("- Clarified summary:\n")
		for _, line := range strings.Split(clarified, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			b.WriteString("  - ")
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	ordered := make([]string, 0, len(questions))
	seen := map[string]struct{}{}
	for _, q := range questions {
		q = strings.TrimSpace(q)
		if q == "" {
			continue
		}
		key := strings.ToLower(q)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		ordered = append(ordered, q)
	}
	for q := range answers {
		q = strings.TrimSpace(q)
		if q == "" {
			continue
		}
		key := strings.ToLower(q)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		ordered = append(ordered, q)
	}
	if len(ordered) == 0 {
		b.WriteString("- Clarification Q/A log: (none captured)\n")
		return strings.TrimRight(b.String(), "\n")
	}
	b.WriteString("- Clarification Q/A log:\n")
	for idx, q := range ordered {
		ans := strings.TrimSpace(answers[q])
		if ans == "" {
			ans = "(unanswered)"
		}
		b.WriteString(fmt.Sprintf("  - Q%d: %s\n", idx+1, q))
		b.WriteString(fmt.Sprintf("    - A%d: %s\n", idx+1, ans))
	}
	return strings.TrimRight(b.String(), "\n")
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
	appendDocGenerationProtocol(&b, designPath)
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("This is a revision; incorporate user feedback into the design.\n")
		b.WriteString("First read the existing design file with read_file, then rewrite it with concrete feedback-driven updates.\n")
		b.WriteString("You MUST materially update the document to address every feedback point; unchanged rewrites are invalid.\n")
	}
	b.WriteString("Design document MUST include these sections exactly:\n")
	b.WriteString("## Overview\n## Architecture\n## Components and Interfaces\n## Data Models\n## Error Handling\n## Testing Strategy\n")
	b.WriteString("Exhaustiveness requirements:\n")
	b.WriteString("- For each section, include implementation-level details, tradeoffs, and failure handling.\n")
	b.WriteString("- Overview must include goals, non-goals, assumptions, and constraints.\n")
	b.WriteString("- Architecture must define runtime topology, module boundaries, and critical request/data flows.\n")
	b.WriteString("- Components and Interfaces must include at least 3 component subsections (### headings) with concrete interfaces.\n")
	b.WriteString("- Data Models must define fields, types, constraints, and persistence mapping.\n")
	b.WriteString("- Error Handling must include retry/timeout/fallback/validation strategy.\n")
	b.WriteString("- Testing Strategy must cover unit, integration, and e2e with key scenarios and pass/fail gates.\n")
	b.WriteString("- Keep the document highly detailed (target >=2600 chars).\n")
	b.WriteString("Use repository-local research via project_tree/rg_search/read_file where needed and include rationale for decisions.\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\nUser feedback to incorporate:\n")
		b.WriteString(strings.TrimSpace(feedback))
		b.WriteString("\n")
	}
	b.WriteString("After successful write_file, return final envelope summarizing completion.")
	return b.String()
}

func buildTasksPrompt(requirementsPath, designPath, tasksPath string, feedback string, requireBootstrap bool, bootstrapSummary string) string {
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
	appendDocGenerationProtocol(&b, tasksPath)
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("This is a revision; incorporate user feedback into tasks.\n")
		b.WriteString("First read the existing tasks file with read_file, then rewrite it with concrete feedback-driven updates.\n")
		b.WriteString("You MUST materially update the document to address every feedback point; unchanged rewrites are invalid.\n")
	}
	b.WriteString("Tasks rules:\n")
	b.WriteString("- Document must start with: # Implementation Plan\n")
	b.WriteString("- Numbered checkbox list with max 2 hierarchy levels\n")
	b.WriteString("- Only coding tasks (write/modify/test code)\n")
	if strings.TrimSpace(bootstrapSummary) != "" {
		b.WriteString("- Workspace bootstrap assessment: ")
		b.WriteString(strings.TrimSpace(bootstrapSummary))
		b.WriteString("\n")
	}
	if requireBootstrap {
		b.WriteString("- Workspace appears uninitialized: include explicit setup/scaffolding tasks first.\n")
		b.WriteString("- The first top-level task MUST initialize/scaffold the project and baseline structure.\n")
		b.WriteString("- Include dependency installation/setup tasks (tooling/scripts/config) before feature tasks.\n")
	}
	b.WriteString("- Each task must include requirements references\n")
	b.WriteString("- Each task must include implementation detail bullets\n")
	b.WriteString("- Provide an exhaustive breakdown (at least 12 tasks)\n")
	b.WriteString("- Include both top-level tasks and subtasks (e.g., 1 and 1.1)\n")
	b.WriteString("- Include at least 6 real subtask checkbox lines numbered like 1.1, 1.2, 2.1.\n")
	b.WriteString("- Mark independent tasks with [parallel:<group>] (or [p:<group>]) so runtime can execute them concurrently\n")
	b.WriteString("- Keep the plan coding-only; deployment configuration/build scripts are allowed, but do not include marketing, user training, UAT, or manual user-testing tasks.\n")
	b.WriteString("- Use format:\n")
	b.WriteString("  - [ ] 1. Task title [parallel:foundation]\n")
	b.WriteString("  - [ ] 1.1 Subtask title [parallel:foundation]\n")
	b.WriteString("    - Implementation detail bullet\n")
	b.WriteString("    - _Requirements: 1, 2_\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\nUser feedback to incorporate:\n")
		b.WriteString(strings.TrimSpace(feedback))
		b.WriteString("\n")
	}
	b.WriteString("After successful write_file, return final envelope summarizing completion.")
	return b.String()
}

func buildTaskExecutionPrompt(requirementsPath, requirementsContent, designPath, designContent, tasksPath string, task taskItem, attempt int, lastErr error) string {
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
	b.WriteString("\nAuthoritative requirements reference (current ")
	b.WriteString(requirementsPath)
	b.WriteString("):\n")
	b.WriteString("<<<REQUIREMENTS\n")
	b.WriteString(strings.TrimSpace(requirementsContent))
	b.WriteString("\nREQUIREMENTS>>>\n")
	b.WriteString("\nAuthoritative design reference (current ")
	b.WriteString(designPath)
	b.WriteString("):\n")
	b.WriteString("<<<DESIGN\n")
	b.WriteString(strings.TrimSpace(designContent))
	b.WriteString("\nDESIGN>>>\n")
	if attempt > 1 {
		b.WriteString(fmt.Sprintf("Retry attempt: %d.\n", attempt))
		if lastErr != nil {
			b.WriteString("Previous attempt failed with:\n")
			b.WriteString(strings.TrimSpace(lastErr.Error()))
			b.WriteString("\n")
		}
	}
	b.WriteString("Execution rules:\n")
	b.WriteString("- Treat the embedded requirements and design references above as mandatory implementation constraints.\n")
	b.WriteString("- Allowed tool names are exactly: read_file, project_tree, rg_search, write_file, apply_patch.\n")
	b.WriteString("- Tool call envelopes must use exact tool names only; never include prose in tool name or args keys.\n")
	b.WriteString("- Implement code changes for this task only.\n")
	b.WriteString("- Do not edit tasks.md status markers.\n")
	b.WriteString("- Never write to .autopilot/specs/ documents during task execution.\n")
	b.WriteString("- If using rg_search, always provide a non-empty literal pattern.\n")
	b.WriteString("- Avoid repeating the same failing tool call.\n")
	b.WriteString("- Prefer write_file with overwrite=true for full-file updates.\n")
	b.WriteString("- Use apply_patch only with a valid unified diff that includes file headers and hunks.\n")
	b.WriteString("- If write_file reports existing file conflict, use overwrite=true or switch to a valid apply_patch diff.\n")
	b.WriteString("- After successful writes/tests, return final immediately.\n")
	b.WriteString("- Keep the run concise (target <=8 tool calls).\n")
	b.WriteString("Use tools as needed; after completing the task return final envelope summarizing completed code changes and tests.")
	return b.String()
}

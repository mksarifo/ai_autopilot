package specflow

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
	return nil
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

func buildClarificationPrompt(initialPrompt string, previousSummary string, feedback string) string {
	var b strings.Builder
	b.WriteString("Clarify the feature request into a concise summary with assumptions and open points. ")
	b.WriteString("Return only a final envelope after clarification.\n\n")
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
	b.WriteString("\nOutput format:\n")
	b.WriteString("1) Feature summary\n2) Assumptions\n3) Open points\n")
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
	b.WriteString("\n\nAssumptions:\n")
	b.WriteString("- Work should be scoped to the current workspace.\n")
	b.WriteString("- Existing project conventions and safety rules should be preserved.\n")
	if previousSummary != "" {
		b.WriteString("- Previous clarification context should be treated as baseline unless superseded by new feedback.\n")
	}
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

func sanitizeDocPath(path string) string {
	path = filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	path = workspacePathPattern.ReplaceAllString(path, "")
	return strings.TrimPrefix(path, "./")
}

func buildRequirementsPrompt(docPath string, clarified string, feedback string) string {
	docPath = sanitizeDocPath(docPath)
	var b strings.Builder
	b.WriteString("Follow the Requirements phase structure from prompts/autopilot_spec.txt.\n")
	b.WriteString("Create or update the requirements document for this feature. ")
	b.WriteString("You MUST use write_file to write exactly this path: ")
	b.WriteString(docPath)
	b.WriteString(" with create_dirs=true and overwrite=true.\n")
	b.WriteString("Do not ask questions first; produce an initial complete draft now.\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("This is a revision. Apply user feedback and rewrite the whole file.\n")
	}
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
	var b strings.Builder
	b.WriteString("Follow the Design phase structure from prompts/autopilot_spec.txt.\n")
	b.WriteString("Create or update the design document for this feature. ")
	b.WriteString("First read requirements from ")
	b.WriteString(requirementsPath)
	b.WriteString(" using read_file. Then write design to ")
	b.WriteString(designPath)
	b.WriteString(" using write_file with create_dirs=true and overwrite=true.\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("This is a revision; incorporate user feedback into the design.\n")
	}
	b.WriteString("Design document MUST include these sections exactly:\n")
	b.WriteString("## Overview\n## Architecture\n## Components and Interfaces\n## Data Models\n## Error Handling\n## Testing Strategy\n")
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
	var b strings.Builder
	b.WriteString("Follow the Tasks phase structure from prompts/autopilot_spec.txt.\n")
	b.WriteString("Create or update the implementation tasks document for this feature. ")
	b.WriteString("Read requirements from ")
	b.WriteString(requirementsPath)
	b.WriteString(" and design from ")
	b.WriteString(designPath)
	b.WriteString(". Write tasks to ")
	b.WriteString(tasksPath)
	b.WriteString(" using write_file with create_dirs=true and overwrite=true.\n")
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("This is a revision; incorporate user feedback into tasks.\n")
	}
	b.WriteString("Tasks rules:\n")
	b.WriteString("- Numbered checkbox list with max 2 hierarchy levels\n")
	b.WriteString("- Only coding tasks (write/modify/test code)\n")
	b.WriteString("- Each task must include requirements references\n")
	b.WriteString("- Use format:\n")
	b.WriteString("  - [ ] 1. Task title\n")
	b.WriteString("  - [ ] 1.1 Subtask title\n")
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

func buildTaskExecutionPrompt(requirementsPath, designPath, tasksPath string, task taskItem) string {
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
	b.WriteString("Implement code changes for this task only. Do not edit tasks.md status markers.\n")
	b.WriteString("Use tools as needed; after completing the task return final envelope summarizing completed code changes and tests.")
	return b.String()
}

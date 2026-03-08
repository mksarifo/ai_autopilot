package specflow

import (
	"fmt"
	"strings"
)

func buildMissionDirective(featureName, objective string, st State) string {
	featureName = strings.TrimSpace(featureName)
	objective = strings.TrimSpace(objective)
	if objective == "" {
		objective = strings.TrimSpace(st.InitialPrompt)
	}
	var b strings.Builder
	b.WriteString("Mission control contract:\n")
	if featureName != "" {
		b.WriteString("- Feature: ")
		b.WriteString(featureName)
		b.WriteString("\n")
	}
	if objective != "" {
		b.WriteString("- Objective: ")
		b.WriteString(objective)
		b.WriteString("\n")
	}
	b.WriteString("- You own bounded assumptions, concrete execution progress, and explicit completion criteria.\n")
	b.WriteString("- Escalate only for blocked sensitive operations, repeated failure, or high-impact ambiguity.\n")
	b.WriteString("- Do not finish early; completion requires code changes plus verification evidence.\n")
	return b.String()
}

func buildAutonomousTaskExecutionPrompt(requirementsPath, requirementsContent, designPath, designContent, tasksPath string, task TaskNode, reopenReason string) string {
	var item taskItem
	item.Number = task.Number
	item.Title = task.Title
	item.Requirements = "_Requirements: " + strings.Join(task.Requirements, ", ")
	item.ParallelGroup = task.ParallelGroup
	prompt := buildTaskExecutionPrompt(requirementsPath, requirementsContent, designPath, designContent, tasksPath, item, task.Retries+1, nil)
	if strings.TrimSpace(reopenReason) == "" {
		return prompt
	}
	var b strings.Builder
	b.WriteString(prompt)
	b.WriteString("\n\nRepair instructions:\n")
	b.WriteString("- This task was reopened after verification/review.\n")
	b.WriteString("- Address every issue below before returning final.\n")
	b.WriteString(strings.TrimSpace(reopenReason))
	b.WriteString("\n- Preserve any already-correct work and make the smallest sufficient fix.\n")
	return b.String()
}

func buildTesterVerificationPrompt(featureName string, task TaskNode, editorSummary string) string {
	var b strings.Builder
	b.WriteString(buildMissionDirective(featureName, "review task "+task.Number, State{}))
	b.WriteString("\nVerify the implementation for one task.\n")
	b.WriteString("Task ID: ")
	b.WriteString(task.Number)
	b.WriteString("\n")
	if strings.TrimSpace(editorSummary) != "" {
		b.WriteString("Editor summary:\n")
		b.WriteString(strings.TrimSpace(editorSummary))
		b.WriteString("\n")
	}
	if len(task.Verification) > 0 {
		b.WriteString("Required verification steps:\n")
		for _, step := range task.Verification {
			b.WriteString("- ")
			b.WriteString(step.Name)
			if len(step.Command) > 0 {
				b.WriteString(": ")
				b.WriteString(strings.Join(step.Command, " "))
			}
			if strings.TrimSpace(step.Dir) != "" {
				b.WriteString(" (dir=")
				b.WriteString(step.Dir)
				b.WriteString(")")
			}
			b.WriteString("\n")
		}
		b.WriteString("Use run_cmd only for the listed commands. Do not use read_file or project_tree for exploratory inspection.\n")
	} else {
		b.WriteString("No explicit command verification steps were derived for the current workspace. Do not use any tools in this case.\n")
		b.WriteString("Base your decision on the editor summary and report concrete verification gaps if evidence is missing.\n")
	}
	b.WriteString("Return only a final envelope with this exact structure:\n")
	b.WriteString("Decision: pass|fail\n")
	b.WriteString("Summary: <short summary>\n")
	b.WriteString("Findings:\n")
	b.WriteString("- <finding or 'none'>\n")
	return b.String()
}

func buildReviewerPrompt(agentID, featureName string, task TaskNode, editorSummary, testerSummary string) string {
	roleLabel := "quality"
	if agentID == "security_analyst" {
		roleLabel = "security"
	}
	var b strings.Builder
	b.WriteString(buildMissionDirective(featureName, "review task "+task.Number, State{}))
	b.WriteString("\nReview the implementation for one task.\n")
	b.WriteString("Task ID: ")
	b.WriteString(task.Number)
	b.WriteString("\n")
	if editorSummary != "" {
		b.WriteString("Implementation summary:\n")
		b.WriteString(strings.TrimSpace(editorSummary))
		b.WriteString("\n")
	}
	if testerSummary != "" {
		b.WriteString("Verification summary:\n")
		b.WriteString(strings.TrimSpace(testerSummary))
		b.WriteString("\n")
	}
	if agentID == "security_analyst" {
		b.WriteString("Focus on threat modeling, input handling, authn/authz, secret handling, data exposure, and privilege boundaries.\n")
	} else {
		b.WriteString("Focus on correctness, maintainability, test adequacy, code quality, and best practices.\n")
	}
	b.WriteString("You are read-only. Do not request file writes or shell commands.\n")
	b.WriteString("Return only a final envelope with this exact structure:\n")
	b.WriteString("Decision: approve|reopen\n")
	b.WriteString("Summary: <short summary>\n")
	b.WriteString("Findings:\n")
	b.WriteString("- <finding or 'none'>\n")
	b.WriteString("Use reopen only for concrete defects, not optional polish.\n")
	b.WriteString("Severity label each finding inline as [high], [medium], or [low] when applicable.\n")
	b.WriteString("Review type: ")
	b.WriteString(roleLabel)
	b.WriteString("\n")
	return b.String()
}

func buildTaskGraphStatusSummary(graph TaskGraph) string {
	if len(graph.Tasks) == 0 {
		return "no tasks"
	}
	counts := map[TaskNodeStatus]int{}
	for _, task := range graph.Tasks {
		counts[task.Status]++
	}
	parts := make([]string, 0, len(counts))
	for _, status := range []TaskNodeStatus{TaskNodePending, TaskNodeInProgress, TaskNodeVerifying, TaskNodeRepairing, TaskNodeBlocked, TaskNodeDone} {
		if counts[status] == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=%d", status, counts[status]))
	}
	return strings.Join(parts, ", ")
}

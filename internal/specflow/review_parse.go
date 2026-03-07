package specflow

import "strings"

type reviewDecision struct {
	Decision string
	Summary  string
	Findings []ReviewFinding
	Raw      string
}

func parseReviewDecision(role, raw string) reviewDecision {
	out := reviewDecision{Raw: strings.TrimSpace(raw)}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	inFindings := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "decision:"):
			out.Decision = strings.TrimSpace(labelValue(line))
		case strings.HasPrefix(lower, "summary:"):
			out.Summary = strings.TrimSpace(labelValue(line))
		case lower == "findings:":
			inFindings = true
		case inFindings && strings.HasPrefix(line, "-"):
			summary := strings.TrimSpace(strings.TrimPrefix(line, "-"))
			if summary == "" || strings.EqualFold(summary, "none") {
				continue
			}
			severity := ""
			if strings.HasPrefix(summary, "[") {
				if end := strings.Index(summary, "]"); end > 1 {
					severity = strings.ToLower(strings.Trim(summary[1:end], " "))
					summary = strings.TrimSpace(summary[end+1:])
				}
			}
			out.Findings = append(out.Findings, ReviewFinding{
				Role:     role,
				Severity: severity,
				Summary:  summary,
			})
		}
	}
	out.Decision = strings.ToLower(strings.TrimSpace(out.Decision))
	return out
}

func labelValue(line string) string {
	if idx := strings.Index(line, ":"); idx >= 0 {
		return strings.TrimSpace(line[idx+1:])
	}
	return strings.TrimSpace(line)
}

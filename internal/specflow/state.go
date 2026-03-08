package specflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"autopilot/internal/tools"
)

var slugTokenPattern = regexp.MustCompile(`[a-z0-9]+`)

func normalizeWorkspace(workspace string) string {
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return "."
	}
	return filepath.ToSlash(filepath.Clean(workspace))
}

func resolveWorkspaceRoot(repoRoot, workspace string) (string, string, error) {
	workspace = normalizeWorkspace(workspace)
	root, err := tools.ResolvePath(repoRoot, workspace)
	if err != nil {
		return "", "", fmt.Errorf("resolve workspace %q: %w", workspace, err)
	}
	return root, workspace, nil
}

func specsBaseDir(workspaceRoot string) string {
	return filepath.Join(workspaceRoot, ".autopilot", "specs")
}

func featureDir(workspaceRoot, featureName string) string {
	return filepath.Join(specsBaseDir(workspaceRoot), featureName)
}

func workflowPath(workspaceRoot, featureName string) string {
	return filepath.Join(featureDir(workspaceRoot, featureName), "workflow.json")
}

func requirementsPath(workspaceRoot, featureName string) string {
	return filepath.Join(featureDir(workspaceRoot, featureName), "requirements.md")
}

func designPath(workspaceRoot, featureName string) string {
	return filepath.Join(featureDir(workspaceRoot, featureName), "design.md")
}

func tasksPath(workspaceRoot, featureName string) string {
	return filepath.Join(featureDir(workspaceRoot, featureName), "tasks.md")
}

func writeStateAtomic(path string, state State) error {
	state.ensureDefaults()
	state.UpdatedAt = time.Now().UTC()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir for workflow state: %w", err)
	}
	payload, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workflow state: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o644); err != nil {
		return fmt.Errorf("write workflow temp state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("commit workflow state: %w", err)
	}
	return nil
}

func readState(path string) (State, error) {
	var st State
	raw, err := os.ReadFile(path)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, fmt.Errorf("decode workflow state: %w", err)
	}
	st.ensureDefaults()
	return st, nil
}

func discoverFeatureState(workspaceRoot string, preferred string) (State, string, error) {
	base := specsBaseDir(workspaceRoot)
	if strings.TrimSpace(preferred) != "" {
		path := workflowPath(workspaceRoot, preferred)
		st, err := readState(path)
		if err != nil {
			return State{}, "", err
		}
		return st, path, nil
	}

	entries, err := os.ReadDir(base)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{Version: workflowVersion, Workspace: ".", Phase: PhaseIdle, TaskAttempts: map[string]int{}}, "", nil
		}
		return State{}, "", fmt.Errorf("read specs dir: %w", err)
	}

	type candidate struct {
		path string
		st   State
	}
	cands := make([]candidate, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		path := workflowPath(workspaceRoot, ent.Name())
		st, err := readState(path)
		if err != nil {
			continue
		}
		cands = append(cands, candidate{path: path, st: st})
	}
	if len(cands) == 0 {
		return State{Version: workflowVersion, Workspace: ".", Phase: PhaseIdle, TaskAttempts: map[string]int{}}, "", nil
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].st.Active != cands[j].st.Active {
			return cands[i].st.Active
		}
		return cands[i].st.UpdatedAt.After(cands[j].st.UpdatedAt)
	})
	return cands[0].st, cands[0].path, nil
}

func slugifyFeatureName(prompt string) string {
	s := normalizeFeatureIntent(prompt)
	if s == "" {
		return "feature"
	}

	tokens := slugTokenPattern.FindAllString(strings.ToLower(s), -1)
	if len(tokens) == 0 {
		return "feature"
	}
	stopWords := map[string]struct{}{
		"a": {}, "an": {}, "the": {}, "and": {}, "or": {}, "to": {}, "for": {}, "of": {}, "in": {}, "on": {}, "at": {}, "by": {},
		"with": {}, "using": {}, "use": {}, "that": {}, "which": {}, "from": {}, "into": {}, "as": {}, "is": {}, "are": {},
		"app": {}, "application": {}, "project": {}, "system": {}, "tool": {}, "tools": {},
		"create": {}, "build": {}, "implement": {}, "add": {}, "make": {}, "develop": {}, "design": {}, "generate": {},
		"setup": {}, "set": {}, "up": {}, "scaffold": {},
	}
	normalizeToken := func(token string) string {
		switch token {
		case "nextjs":
			return "next"
		case "vuejs":
			return "vue"
		case "javascript":
			return "js"
		case "typescript":
			return "ts"
		default:
			return token
		}
	}

	outTokens := make([]string, 0, 6)
	seen := map[string]struct{}{}
	for _, token := range tokens {
		token = normalizeToken(strings.TrimSpace(token))
		if token == "" {
			continue
		}
		if _, skip := stopWords[token]; skip {
			continue
		}
		if _, dup := seen[token]; dup {
			continue
		}
		seen[token] = struct{}{}
		outTokens = append(outTokens, token)
		if len(outTokens) >= 6 {
			break
		}
	}
	if len(outTokens) == 0 {
		return "feature"
	}

	const maxSlugLen = 40
	out := strings.Join(outTokens, "-")
	if len(out) > maxSlugLen {
		trimmed := make([]string, 0, len(outTokens))
		for _, token := range outTokens {
			next := token
			if len(trimmed) > 0 {
				next = strings.Join(append(append([]string{}, trimmed...), token), "-")
			}
			if len(next) > maxSlugLen {
				break
			}
			trimmed = append(trimmed, token)
		}
		if len(trimmed) > 0 {
			out = strings.Join(trimmed, "-")
		} else {
			out = out[:maxSlugLen]
		}
	}
	out = strings.Trim(out, "-")
	if out == "" {
		return "feature"
	}
	return out
}

func normalizeFeatureIntent(input string) string {
	s := strings.ToLower(strings.TrimSpace(input))
	if s == "" {
		return ""
	}

	trimPrefixes := []string{
		"please ",
		"can you ",
		"could you ",
		"would you ",
		"i want to ",
		"i need to ",
		"lets ",
		"let's ",
	}
	for _, p := range trimPrefixes {
		if strings.HasPrefix(s, p) {
			s = strings.TrimSpace(strings.TrimPrefix(s, p))
			break
		}
	}

	actionPrefixes := []string{
		"create ",
		"build ",
		"implement ",
		"add ",
		"make ",
		"develop ",
		"design ",
		"generate ",
		"setup ",
		"set up ",
		"scaffold ",
	}
	for _, p := range actionPrefixes {
		if strings.HasPrefix(s, p) {
			s = strings.TrimSpace(strings.TrimPrefix(s, p))
			break
		}
	}

	for _, article := range []string{"a ", "an ", "the "} {
		if strings.HasPrefix(s, article) {
			s = strings.TrimSpace(strings.TrimPrefix(s, article))
			break
		}
	}
	return s
}

func allocateFeatureName(workspaceRoot, baseName string) (string, error) {
	if strings.TrimSpace(baseName) == "" {
		baseName = "feature"
	}
	baseName = slugifyFeatureName(baseName)
	candidate := baseName
	for i := 0; i < 1000; i++ {
		_, err := os.Stat(featureDir(workspaceRoot, candidate))
		if err == nil {
			candidate = fmt.Sprintf("%s-%d", baseName, i+2)
			continue
		}
		if errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
		return "", fmt.Errorf("stat feature dir: %w", err)
	}
	return "", fmt.Errorf("failed to allocate feature name")
}

func sanitizeFeatureName(input string) (string, error) {
	v := slugifyFeatureName(input)
	if v == "" || v == "feature" && strings.TrimSpace(input) == "" {
		return "", fmt.Errorf("feature name must not be empty")
	}
	return v, nil
}

func featureNameCandidateFromModel(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(strings.Trim(line, "`\"'* "))
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		for _, prefix := range []string{"feature name", "name", "slug"} {
			if strings.HasPrefix(lower, prefix) {
				line = strings.TrimSpace(line[len(prefix):])
				line = strings.TrimLeft(line, ":- ")
				lower = strings.ToLower(line)
				break
			}
		}
		if idx := strings.Index(line, ":"); idx >= 0 && idx <= 24 {
			line = strings.TrimSpace(line[idx+1:])
		}
		if line == "" {
			continue
		}
		if sanitized, err := sanitizeFeatureName(line); err == nil {
			return sanitized
		}
	}
	return ""
}

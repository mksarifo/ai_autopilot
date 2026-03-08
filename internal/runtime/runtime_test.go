package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"autopilot/internal/agents"
	"autopilot/internal/models"
	"autopilot/internal/tools"
)

type scriptedClient struct {
	mu        sync.Mutex
	responses []string
	reqs      []models.Request
}

func (c *scriptedClient) Provider() string { return "fake" }

func (c *scriptedClient) Stream(_ context.Context, req models.Request) (<-chan models.StreamEvent, error) {
	c.mu.Lock()
	idx := len(c.reqs)
	c.reqs = append(c.reqs, req)
	resp := ""
	if idx < len(c.responses) {
		resp = c.responses[idx]
	}
	c.mu.Unlock()

	ch := make(chan models.StreamEvent, 2)
	if resp != "" {
		ch <- models.StreamEvent{Kind: models.StreamEventKindContent, Content: resp}
	}
	ch <- models.StreamEvent{Kind: models.StreamEventKindDone}
	close(ch)
	return ch, nil
}

func (c *scriptedClient) Requests() []models.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]models.Request, len(c.reqs))
	copy(out, c.reqs)
	return out
}

type scriptedProviderClient struct {
	mu        sync.Mutex
	provider  string
	responses []string
	reqs      []models.Request
}

func (c *scriptedProviderClient) Provider() string { return c.provider }

func (c *scriptedProviderClient) Stream(_ context.Context, req models.Request) (<-chan models.StreamEvent, error) {
	c.mu.Lock()
	idx := len(c.reqs)
	c.reqs = append(c.reqs, req)
	resp := ""
	if idx < len(c.responses) {
		resp = c.responses[idx]
	}
	c.mu.Unlock()

	ch := make(chan models.StreamEvent, 2)
	if resp != "" {
		ch <- models.StreamEvent{Kind: models.StreamEventKindContent, Content: resp}
	}
	ch <- models.StreamEvent{Kind: models.StreamEventKindDone}
	close(ch)
	return ch, nil
}

func (c *scriptedProviderClient) Requests() []models.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]models.Request, len(c.reqs))
	copy(out, c.reqs)
	return out
}

type timeoutThenValidClient struct {
	mu   sync.Mutex
	reqs []models.Request
}

func (c *timeoutThenValidClient) Provider() string { return "fake" }

func (c *timeoutThenValidClient) Stream(ctx context.Context, req models.Request) (<-chan models.StreamEvent, error) {
	c.mu.Lock()
	attempt := len(c.reqs)
	c.reqs = append(c.reqs, req)
	c.mu.Unlock()

	ch := make(chan models.StreamEvent, 2)
	if attempt == 0 {
		go func() {
			defer close(ch)
			// Intentionally emit partial JSON then wait for deadline cancellation.
			ch <- models.StreamEvent{Kind: models.StreamEventKindContent, Content: `{"type":"tool_call","id":"call_1","name":"read_file","args":{"path":"README.md"`}
			<-ctx.Done()
		}()
		return ch, nil
	}

	ch <- models.StreamEvent{Kind: models.StreamEventKindContent, Content: `{"type":"final","content":"ok after timeout retry"}`}
	ch <- models.StreamEvent{Kind: models.StreamEventKindDone}
	close(ch)
	return ch, nil
}

type dummyTool struct{}

func (d dummyTool) Name() string { return "dummy_tool" }

func (d dummyTool) Call(_ context.Context, _ string, _ json.RawMessage) (any, error) {
	return map[string]any{"ok": true}, nil
}

type flakyApplyPatchTool struct {
	targetRel string
	content   string
}

func (t flakyApplyPatchTool) Name() string { return "apply_patch" }

func (t flakyApplyPatchTool) Call(_ context.Context, repoRoot string, raw json.RawMessage) (any, error) {
	var args tools.ApplyPatchArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if !args.Apply || args.DryRun {
		return map[string]any{"validated": true}, nil
	}
	if strings.TrimSpace(args.Diff) == "@@" {
		return nil, errors.New("parse diff: hunk without file header")
	}
	if err := os.WriteFile(filepath.Join(repoRoot, t.targetRel), []byte(t.content), 0o644); err != nil {
		return nil, err
	}
	return map[string]any{"applied": true}, nil
}

func TestParseEnvelopeStrict(t *testing.T) {
	if _, err := parseEnvelope([]byte(`{"type":"final","content":"ok"}`)); err != nil {
		t.Fatalf("expected valid final envelope, got error: %v", err)
	}
	if _, err := parseEnvelope([]byte(`{"type":"final","content":"ok","id":"","name":"","args":{}}`)); err != nil {
		t.Fatalf("expected provider-compat final envelope, got error: %v", err)
	}
	if _, err := parseEnvelope([]byte(`{"type":"tool_call","id":"1","name":"x","args":{"json":"{}"},"content":""}`)); err != nil {
		t.Fatalf("expected provider-compat tool_call envelope, got error: %v", err)
	}
	if _, err := parseEnvelope([]byte(`{"type":"final","content":"ok"} trailing`)); err == nil {
		t.Fatalf("expected error for trailing text")
	}
	if _, err := parseEnvelope([]byte(`{"type":"tool_call","id":"1","name":"x","args":[]}`)); err == nil {
		t.Fatalf("expected error for non-object args")
	}
}

func TestParseEnvelope_FinalContentFallbackFromTextField(t *testing.T) {
	env, err := parseEnvelope([]byte(`{"type":"final","content":"","text":"done via text field"}`))
	if err != nil {
		t.Fatalf("expected fallback text field to be accepted, got error: %v", err)
	}
	if env.Final == nil || env.Final.Content != "done via text field" {
		t.Fatalf("unexpected final envelope: %#v", env)
	}
}

func TestParseEnvelope_FinalContentFallbackFromArgsJSON(t *testing.T) {
	env, err := parseEnvelope([]byte(`{"type":"final","content":"","args":{"json":"done via args json"}}`))
	if err != nil {
		t.Fatalf("expected fallback args.json to be accepted, got error: %v", err)
	}
	if env.Final == nil || env.Final.Content != "done via args json" {
		t.Fatalf("unexpected final envelope: %#v", env)
	}
}

func TestParseEnvelope_AllowsEmptyFinalContentForRuntimeRecovery(t *testing.T) {
	env, err := parseEnvelope([]byte(`{"type":"final","content":""}`))
	if err != nil {
		t.Fatalf("expected empty final content to parse for runtime recovery, got error: %v", err)
	}
	if env.Final == nil {
		t.Fatalf("expected final envelope")
	}
	if env.Final.Content != "" {
		t.Fatalf("expected empty content, got %q", env.Final.Content)
	}
}

func TestParseEnvelopeWithRecovery_FromMarkdownFence(t *testing.T) {
	raw := []byte("```json\n{\"type\":\"final\",\"content\":\"ok\"}\n```\n")
	env, recovered, err := parseEnvelopeWithRecovery(raw)
	if err != nil {
		t.Fatalf("parseEnvelopeWithRecovery: %v", err)
	}
	if !recovered {
		t.Fatalf("expected recovered=true for fenced JSON envelope")
	}
	if env == nil || env.Final == nil || env.Final.Content != "ok" {
		t.Fatalf("unexpected recovered envelope: %#v", env)
	}
}

func TestParseEnvelopeWithRecovery_FromNoisyOutput(t *testing.T) {
	raw := []byte("Sure, here you go:\n{\"type\":\"tool_call\",\"id\":\"call_1\",\"name\":\"read_file\",\"args\":{\"path\":\"README.md\"}}\nThanks!")
	env, recovered, err := parseEnvelopeWithRecovery(raw)
	if err != nil {
		t.Fatalf("parseEnvelopeWithRecovery: %v", err)
	}
	if !recovered {
		t.Fatalf("expected recovered=true for noisy JSON envelope")
	}
	if env == nil || env.ToolCall == nil || env.ToolCall.Name != "read_file" {
		t.Fatalf("unexpected recovered envelope: %#v", env)
	}
}

func TestRuntimeErrorCodeOf(t *testing.T) {
	err := wrapf(ErrorCodeToolExecution, "test_op", errors.New("boom"), "tool failed")
	code, ok := ErrorCodeOf(err)
	if !ok {
		t.Fatalf("expected runtime error code")
	}
	if code != ErrorCodeToolExecution {
		t.Fatalf("unexpected code: %s", code)
	}
}

func TestNormalizeToolCallArgs_RecoversMalformedJSONWrapper(t *testing.T) {
	raw := json.RawMessage(`{"json":"{\"path\":\"a.txt\",\"content\":\"ok\"}} trailing"}`)
	got, err := normalizeToolCallArgs(raw)
	if err != nil {
		t.Fatalf("normalizeToolCallArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	if obj["path"] != "a.txt" || obj["content"] != "ok" {
		t.Fatalf("unexpected normalized args: %#v", obj)
	}
}

func TestNormalizeToolCallArgs_SalvagesBrokenDelegateJSONWrapper(t *testing.T) {
	raw := json.RawMessage(`{"json":"{\"agent_id\":\"editor\",\"prompt\":\"Create index.html\" extra}"}`)
	got, err := normalizeToolCallArgs(raw)
	if err != nil {
		t.Fatalf("normalizeToolCallArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	if obj["agent_id"] != "editor" {
		t.Fatalf("unexpected agent_id: %#v", obj["agent_id"])
	}
	if obj["prompt"] != "Create index.html" {
		t.Fatalf("unexpected prompt: %#v", obj["prompt"])
	}
}

func TestNormalizeToolCallArgs_SalvagesBrokenApplyPatchJSONWrapper(t *testing.T) {
	raw := json.RawMessage(`{"json":"{\"diff\":\"--- a/file.txt\\n+++ b/file.txt\\n@@ -1,1 +1,1 @@\\n-old\\n+new\" extra}"}`)
	got, err := normalizeToolCallArgs(raw)
	if err != nil {
		t.Fatalf("normalizeToolCallArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	diff, _ := obj["diff"].(string)
	if !strings.Contains(diff, "+++ b/file.txt") {
		t.Fatalf("unexpected normalized diff: %#v", obj["diff"])
	}
}

func TestNormalizeToolCallArgs_DoesNotSalvagePathOnlyPayload(t *testing.T) {
	raw := json.RawMessage(`{"json":"path: .autopilot/specs/demo/requirements.md"}`)
	if _, err := normalizeToolCallArgs(raw); err == nil {
		t.Fatalf("expected error for path-only salvage payload")
	}
}

func TestNormalizeToolCallArgsForTool_WriteFileRawMarkdownFallback(t *testing.T) {
	raw := json.RawMessage(`{"json":"# Requirements Document\n\n## Introduction\n..."}`)
	got, err := normalizeToolCallArgsForTool("write_file", raw)
	if err != nil {
		t.Fatalf("normalizeToolCallArgsForTool: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	content, _ := obj["content"].(string)
	if !strings.Contains(content, "# Requirements Document") {
		t.Fatalf("unexpected content fallback: %#v", obj["content"])
	}
}

func TestNormalizeToolCallArgsForTool_ReadFileEmptyJSONWrapperFallback(t *testing.T) {
	raw := json.RawMessage(`{"json":""}`)
	got, err := normalizeToolCallArgsForTool("read_file", raw)
	if err != nil {
		t.Fatalf("normalizeToolCallArgsForTool: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	if len(obj) != 0 {
		t.Fatalf("expected empty args object fallback, got %#v", obj)
	}

	canonical, err := canonicalizeToolArgs("read_file", got, "Please read autopilot/specs/demo/requirements.md first", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var canonicalObj map[string]any
	if err := json.Unmarshal(canonical, &canonicalObj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	if canonicalObj["path"] != ".autopilot/specs/demo/requirements.md" {
		t.Fatalf("expected inferred autopilot path, got %#v", canonicalObj["path"])
	}
}

func TestNormalizeToolCallArgsForTool_ReadFileWrappedProseInfersPath(t *testing.T) {
	raw := json.RawMessage(`{"json":"Read README.md first."}`)
	got, err := normalizeToolCallArgsForTool("read_file", raw)
	if err != nil {
		t.Fatalf("normalizeToolCallArgsForTool: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	if obj["path"] != "README.md" {
		t.Fatalf("expected inferred README.md path, got %#v", obj["path"])
	}
}

func TestNormalizeToolCallArgsForTool_ProjectTreeWrappedProseFallsBackToDefaultArgs(t *testing.T) {
	raw := json.RawMessage(`{"json":"Repository tree from root"}`)
	got, err := normalizeToolCallArgsForTool("project_tree", raw)
	if err != nil {
		t.Fatalf("normalizeToolCallArgsForTool: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal normalized: %v", err)
	}
	if len(obj) != 0 {
		t.Fatalf("expected empty args object fallback, got %#v", obj)
	}
}

func TestEnforceWriteScope_BlocksPathOutsidePrefix(t *testing.T) {
	args := json.RawMessage(`{"path":"prompts/autopilot_spec.txt","content":"x"}`)
	err := enforceWriteScope("write_file", args, []string{".autopilot/specs/demo"})
	if err == nil {
		t.Fatalf("expected write scope error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "outside allowed write scope") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAlignToolArgsToWriteScope_WriteFileAutopilotAlias(t *testing.T) {
	raw := json.RawMessage(`{"path":"autopilot/specs/demo/requirements.md","content":"# Requirements Document"}`)
	got, changed, err := alignToolArgsToWriteScope("write_file", raw, []string{".autopilot/specs/demo"})
	if err != nil {
		t.Fatalf("alignToolArgsToWriteScope: %v", err)
	}
	if !changed {
		t.Fatalf("expected path alignment change")
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal aligned args: %v", err)
	}
	if obj["path"] != ".autopilot/specs/demo/requirements.md" {
		t.Fatalf("unexpected aligned path: %#v", obj["path"])
	}
	if obj["overwrite"] != true {
		t.Fatalf("expected overwrite=true in aligned args, got %#v", obj["overwrite"])
	}
	if obj["create_dirs"] != true {
		t.Fatalf("expected create_dirs=true in aligned args, got %#v", obj["create_dirs"])
	}
	if err := enforceWriteScope("write_file", got, []string{".autopilot/specs/demo"}); err != nil {
		t.Fatalf("aligned args should pass scope enforcement: %v", err)
	}
}

func TestCanonicalizeWriteFileArgs_AcceptsSynonyms(t *testing.T) {
	raw := json.RawMessage(`{"file_path":"sandbox/maintenance.html","text":"<h1>x</h1>","force":"true","mkdir":"1"}`)
	got, err := canonicalizeToolArgs("write_file", raw, "", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	if obj["path"] != "sandbox/maintenance.html" {
		t.Fatalf("unexpected path: %#v", obj["path"])
	}
	if obj["content"] != "<h1>x</h1>" {
		t.Fatalf("unexpected content: %#v", obj["content"])
	}
	if obj["overwrite"] != true {
		t.Fatalf("unexpected overwrite: %#v", obj["overwrite"])
	}
	if obj["create_dirs"] != true {
		t.Fatalf("unexpected create_dirs: %#v", obj["create_dirs"])
	}
}

func TestCanonicalizeRunCmdArgs_AcceptsStringAliases(t *testing.T) {
	raw := json.RawMessage(`{"cmd":"npm test","cwd":"apps/web","timeout":"12"}`)
	got, err := canonicalizeToolArgs("run_cmd", raw, "", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	command, ok := obj["command"].([]any)
	if !ok || len(command) != 2 || command[0] != "npm" || command[1] != "test" {
		t.Fatalf("unexpected command: %#v", obj["command"])
	}
	if obj["dir"] != "apps/web" {
		t.Fatalf("unexpected dir: %#v", obj["dir"])
	}
	if obj["timeout_seconds"] != float64(12) {
		t.Fatalf("unexpected timeout_seconds: %#v", obj["timeout_seconds"])
	}
}

func TestCanonicalizeWriteFileArgs_IgnoresNameAlias(t *testing.T) {
	raw := json.RawMessage(`{"name":"todo-list-app","content":"hello"}`)
	got, err := canonicalizeToolArgs("write_file", raw, "", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	if _, ok := obj["path"]; ok {
		t.Fatalf("expected name alias to be ignored, got path=%#v", obj["path"])
	}
}

func TestCanonicalizeReadFileArgs_AcceptsSynonyms(t *testing.T) {
	raw := json.RawMessage(`{"file_path":"sandbox/main.go","offset":10,"limit":20}`)
	got, err := canonicalizeToolArgs("read_file", raw, "", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	if obj["path"] != "sandbox/main.go" {
		t.Fatalf("unexpected path: %#v", obj["path"])
	}
}

func TestCanonicalizeWriteFileArgs_InfersPathFromPrompt(t *testing.T) {
	raw := json.RawMessage(`{"content":"<html>ok</html>"}`)
	got, err := canonicalizeToolArgs("write_file", raw, "Create sandbox/maintenance.html with this content.", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	if obj["path"] != "sandbox/maintenance.html" {
		t.Fatalf("expected inferred path, got: %#v", obj["path"])
	}
	if obj["content"] != "<html>ok</html>" {
		t.Fatalf("unexpected content: %#v", obj["content"])
	}
}

func TestCanonicalizeWriteFileArgs_DoesNotPrefixWorkspace(t *testing.T) {
	raw := json.RawMessage(`{"path":"index.html","content":"<html>ok</html>"}`)
	got, err := canonicalizeToolArgs("write_file", raw, "Move this into web folder", "web")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	if obj["path"] != "index.html" {
		t.Fatalf("expected original relative path, got: %#v", obj["path"])
	}
}

func TestCanonicalizeApplyPatchArgs_AcceptsAliases(t *testing.T) {
	raw := json.RawMessage(`{"patch":"--- a/hello.go\n+++ b/hello.go\n@@ -1,1 +1,1 @@\n-old\n+new\n","preview":"true"}`)
	got, err := canonicalizeToolArgs("apply_patch", raw, "", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	diff, _ := obj["diff"].(string)
	if !strings.Contains(diff, "+++ b/hello.go") {
		t.Fatalf("expected canonical diff from patch alias, got: %#v", obj["diff"])
	}
	if obj["dry_run"] != true {
		t.Fatalf("expected preview alias to map to dry_run=true, got: %#v", obj["dry_run"])
	}
}

func TestCanonicalizeApplyPatchArgs_DefaultsApplyTrue(t *testing.T) {
	raw := json.RawMessage(`{"patch":"--- a/hello.go\n+++ b/hello.go\n@@ -1,1 +1,1 @@\n-old\n+new\n"}`)
	got, err := canonicalizeToolArgs("apply_patch", raw, "", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	if obj["apply"] != true {
		t.Fatalf("expected apply default true when not explicitly set, got: %#v", obj["apply"])
	}
}

func TestCanonicalizeApplyPatchArgs_JoinsLineArray(t *testing.T) {
	raw := json.RawMessage(`{"changes":["--- a/hello.go","+++ b/hello.go","@@ -1,1 +1,1 @@","-old","+new"]}`)
	got, err := canonicalizeToolArgs("apply_patch", raw, "", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	diff, _ := obj["diff"].(string)
	if !strings.Contains(diff, "@@ -1,1 +1,1 @@") {
		t.Fatalf("expected joined diff lines, got: %#v", obj["diff"])
	}
}

func TestCanonicalizeApplyPatchArgs_DropsInvalidAbsolutePathAlias(t *testing.T) {
	raw := json.RawMessage(`{"path":"/name","patch":"--- a/file.txt\n+++ b/file.txt\n@@ -1,1 +1,1 @@\n-old\n+new\n"}`)
	got, err := canonicalizeToolArgs("apply_patch", raw, "", "")
	if err != nil {
		t.Fatalf("canonicalizeToolArgs: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatalf("unmarshal canonical args: %v", err)
	}
	if _, ok := obj["path"]; ok {
		t.Fatalf("expected invalid absolute path alias to be dropped, got: %#v", obj["path"])
	}
}

func TestSynthesizeApplyPatchDiffFromArgs(t *testing.T) {
	repoRoot := t.TempDir()
	targetPath := filepath.Join(repoRoot, "hello.go")
	if err := os.WriteFile(targetPath, []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	raw := json.RawMessage(`{"path":"hello.go","content":"package main\n\nfunc main(){}\n"}`)
	diff, path, ok, err := synthesizeApplyPatchDiffFromArgs(raw, repoRoot)
	if err != nil {
		t.Fatalf("synthesizeApplyPatchDiffFromArgs: %v", err)
	}
	if !ok {
		t.Fatalf("expected synthesized diff")
	}
	if path != "hello.go" {
		t.Fatalf("unexpected synthesized path: %q", path)
	}
	if !strings.Contains(diff, "+++ b/hello.go") {
		t.Fatalf("unexpected synthesized diff: %q", diff)
	}

	tool := tools.NewApplyPatchTool(0)
	args := tools.ApplyPatchArgs{Diff: diff, Apply: false}
	rawArgs, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal apply args: %v", err)
	}
	if _, err := tool.Call(context.Background(), repoRoot, rawArgs); err != nil {
		t.Fatalf("synthesized diff should validate, got: %v", err)
	}
}

func TestSynthesizeApplyPatchDiffFromLastWriteAttempt(t *testing.T) {
	repoRoot := t.TempDir()
	targetPath := filepath.Join(repoRoot, "hello.go")
	if err := os.WriteFile(targetPath, []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	state := &sessionState{
		LastWriteAttempt: map[string]writeAttempt{
			agents.AgentEditor: {
				Path:    "hello.go",
				Content: "package main\n\nfunc main() {}\n",
			},
		},
	}
	diff, path, ok, err := synthesizeApplyPatchDiffFromLastWriteAttempt(state, agents.AgentEditor, repoRoot)
	if err != nil {
		t.Fatalf("synthesizeApplyPatchDiffFromLastWriteAttempt: %v", err)
	}
	if !ok {
		t.Fatalf("expected synthesized diff")
	}
	if path != "hello.go" {
		t.Fatalf("unexpected path: %q", path)
	}
	if !strings.Contains(diff, "+++ b/hello.go") {
		t.Fatalf("unexpected diff: %q", diff)
	}
}

func TestExecuteApplyPatchWithConfirmation_UsesLastWriteAttemptFallback(t *testing.T) {
	repoRoot := t.TempDir()
	targetPath := filepath.Join(repoRoot, "hello.go")
	if err := os.WriteFile(targetPath, []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	rt := New(models.NewRouter(), tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"apply_patch"},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, repoRoot, Options{
		DefaultAgentID:      agents.AgentEditor,
		PatchConfirmTimeout: 2 * time.Second,
	})

	tool := tools.NewApplyPatchTool(0)
	args := json.RawMessage(`{"apply":true}`)
	call := &ToolCallEnvelope{
		ID:   "patch_1",
		Name: "apply_patch",
		Args: &args,
	}
	decisions := make(chan PatchDecision, 1)
	decisions <- PatchDecision{ID: "patch_1", Approve: true}

	p := loopParams{
		AgentID:        agents.AgentEditor,
		WorkspaceRoot:  repoRoot,
		PatchDecisions: decisions,
		State: &sessionState{
			LastWriteAttempt: map[string]writeAttempt{
				agents.AgentEditor: {
					Path:    "hello.go",
					Content: "package main\n\nfunc main() {}\n",
				},
			},
		},
	}
	events := make(chan Event, 8)
	defer close(events)

	result, writeSucceeded, err := rt.executeApplyPatchWithConfirmation(context.Background(), p, tool, call, events)
	if err != nil {
		t.Fatalf("executeApplyPatchWithConfirmation: %v", err)
	}
	if !writeSucceeded {
		t.Fatalf("expected writeSucceeded=true")
	}
	resMap, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result type %T", result)
	}
	if approved, ok := resMap["approved"].(bool); !ok || !approved {
		t.Fatalf("expected approved=true result, got %#v", resMap["approved"])
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if !strings.Contains(string(got), "func main() {}") {
		t.Fatalf("expected patched content, got:\n%s", string(got))
	}
}

func TestExecuteApplyPatchWithConfirmation_RecoversMalformedDiffFromArgs(t *testing.T) {
	repoRoot := t.TempDir()
	targetPath := filepath.Join(repoRoot, "hello.go")
	if err := os.WriteFile(targetPath, []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	rt := New(models.NewRouter(), tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"apply_patch"},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, repoRoot, Options{
		DefaultAgentID:      agents.AgentEditor,
		PatchConfirmTimeout: 2 * time.Second,
	})

	tool := tools.NewApplyPatchTool(0)
	args := json.RawMessage(`{"diff":"@@\n","path":"hello.go","content":"package main\n\nfunc main() {}\n","apply":true}`)
	call := &ToolCallEnvelope{
		ID:   "patch_2",
		Name: "apply_patch",
		Args: &args,
	}
	decisions := make(chan PatchDecision, 1)
	decisions <- PatchDecision{ID: "patch_2", Approve: true}

	p := loopParams{
		AgentID:        agents.AgentEditor,
		WorkspaceRoot:  repoRoot,
		PatchDecisions: decisions,
		State:          &sessionState{},
	}
	events := make(chan Event, 8)
	defer close(events)

	result, writeSucceeded, err := rt.executeApplyPatchWithConfirmation(context.Background(), p, tool, call, events)
	if err != nil {
		t.Fatalf("executeApplyPatchWithConfirmation: %v", err)
	}
	if !writeSucceeded {
		t.Fatalf("expected writeSucceeded=true")
	}
	resMap, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result type %T", result)
	}
	if approved, ok := resMap["approved"].(bool); !ok || !approved {
		t.Fatalf("expected approved=true result, got %#v", resMap["approved"])
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if !strings.Contains(string(got), "func main() {}") {
		t.Fatalf("expected recovered patch content, got:\n%s", string(got))
	}
}

func TestExecuteApplyPatchWithConfirmation_RecoversMalformedDiffOnApply(t *testing.T) {
	repoRoot := t.TempDir()
	targetPath := filepath.Join(repoRoot, "hello.go")
	if err := os.WriteFile(targetPath, []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	rt := New(models.NewRouter(), tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"apply_patch"},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, repoRoot, Options{
		DefaultAgentID:      agents.AgentEditor,
		PatchConfirmTimeout: 2 * time.Second,
	})

	tool := flakyApplyPatchTool{
		targetRel: "hello.go",
		content:   "package main\n\nfunc main() {}\n",
	}
	args := json.RawMessage(`{"diff":"@@\n","path":"hello.go","content":"package main\n\nfunc main() {}\n","apply":true}`)
	call := &ToolCallEnvelope{
		ID:   "patch_apply_recover",
		Name: "apply_patch",
		Args: &args,
	}
	decisions := make(chan PatchDecision, 1)
	decisions <- PatchDecision{ID: "patch_apply_recover", Approve: true}

	p := loopParams{
		AgentID:        agents.AgentEditor,
		WorkspaceRoot:  repoRoot,
		PatchDecisions: decisions,
		State:          &sessionState{},
	}
	events := make(chan Event, 8)
	defer close(events)

	result, writeSucceeded, err := rt.executeApplyPatchWithConfirmation(context.Background(), p, tool, call, events)
	if err != nil {
		t.Fatalf("executeApplyPatchWithConfirmation: %v", err)
	}
	if !writeSucceeded {
		t.Fatalf("expected writeSucceeded=true")
	}
	resMap, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result type %T", result)
	}
	if approved, ok := resMap["approved"].(bool); !ok || !approved {
		t.Fatalf("expected approved=true result, got %#v", resMap["approved"])
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if !strings.Contains(string(got), "func main() {}") {
		t.Fatalf("expected recovered patch content after apply failure, got:\n%s", string(got))
	}
}

func TestExecuteRegisteredTool_RunCmdConfirmationRejected(t *testing.T) {
	repoRoot := t.TempDir()
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewRunCmdTool(5*time.Second, [][]string{{"go", "version"}}, 20)); err != nil {
		t.Fatalf("register run_cmd: %v", err)
	}

	rt := New(models.NewRouter(), reg, map[string]agents.Spec{
		agents.AgentTester: {
			ID:           agents.AgentTester,
			SystemPrompt: "test",
			AllowedTools: []string{"run_cmd"},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, repoRoot, Options{
		DefaultAgentID:     agents.AgentTester,
		SensitiveTools:     []string{"run_cmd"},
		ToolConfirmTimeout: 2 * time.Second,
	})

	args := json.RawMessage(`{"command":["go","version"]}`)
	call := &ToolCallEnvelope{ID: "run_1", Name: "run_cmd", Args: &args}
	approvals := make(chan ToolApproval, 1)
	approvals <- ToolApproval{ID: "run_1", Tool: "run_cmd", Approve: false}

	events := make(chan Event, 8)
	result, writeSucceeded, err := rt.executeRegisteredTool(context.Background(), loopParams{
		AgentID:       agents.AgentTester,
		WorkspaceRoot: repoRoot,
		ToolApprovals: approvals,
	}, call, events)
	if err != nil {
		t.Fatalf("executeRegisteredTool: %v", err)
	}
	if writeSucceeded {
		t.Fatalf("run_cmd should not mark write success")
	}
	payload, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result type: %T", result)
	}
	if payload["approved"] != false {
		t.Fatalf("expected approved=false, got %#v", payload["approved"])
	}
}

func TestExecuteWriteFileWithConflictRecovery_RetriesWithCreateDirs(t *testing.T) {
	repoRoot := t.TempDir()
	reg := tools.NewRegistry()
	writeTool := tools.NewWriteFileTool(0)
	if err := reg.Register(writeTool); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := New(models.NewRouter(), reg, map[string]agents.Spec{
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"write_file"},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, repoRoot, Options{
		DefaultAgentID: agents.AgentEditor,
	})

	args := json.RawMessage(`{"path":"nested/dir/file.txt","content":"hello"}`)
	call := &ToolCallEnvelope{ID: "write_1", Name: "write_file", Args: &args}
	events := make(chan Event, 8)
	defer close(events)

	result, writeSucceeded, err := rt.executeWriteFileWithConflictRecovery(context.Background(), loopParams{
		AgentID:       agents.AgentEditor,
		WorkspaceRoot: repoRoot,
		State:         &sessionState{},
	}, writeTool, call, events)
	if err != nil {
		t.Fatalf("executeWriteFileWithConflictRecovery: %v", err)
	}
	if !writeSucceeded {
		t.Fatalf("expected writeSucceeded=true")
	}
	resMap, ok := result.(tools.WriteFileResult)
	if !ok {
		t.Fatalf("unexpected result type %T", result)
	}
	if resMap.Path != "nested/dir/file.txt" {
		t.Fatalf("unexpected path: %#v", resMap.Path)
	}
	got, err := os.ReadFile(filepath.Join(repoRoot, "nested", "dir", "file.txt"))
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("unexpected file content: %q", string(got))
	}
}

func TestExecuteRegisteredTool_RunCmdConfirmationApproved(t *testing.T) {
	repoRoot := t.TempDir()
	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewRunCmdTool(5*time.Second, [][]string{{"go", "version"}}, 20)); err != nil {
		t.Fatalf("register run_cmd: %v", err)
	}

	rt := New(models.NewRouter(), reg, map[string]agents.Spec{
		agents.AgentTester: {
			ID:           agents.AgentTester,
			SystemPrompt: "test",
			AllowedTools: []string{"run_cmd"},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, repoRoot, Options{
		DefaultAgentID:     agents.AgentTester,
		SensitiveTools:     []string{"run_cmd"},
		ToolConfirmTimeout: 2 * time.Second,
	})

	args := json.RawMessage(`{"command":["go","version"]}`)
	call := &ToolCallEnvelope{ID: "run_2", Name: "run_cmd", Args: &args}
	approvals := make(chan ToolApproval, 1)
	approvals <- ToolApproval{ID: "run_2", Tool: "run_cmd", Approve: true}

	events := make(chan Event, 8)
	result, writeSucceeded, err := rt.executeRegisteredTool(context.Background(), loopParams{
		AgentID:       agents.AgentTester,
		WorkspaceRoot: repoRoot,
		ToolApprovals: approvals,
	}, call, events)
	if err != nil {
		t.Fatalf("executeRegisteredTool: %v", err)
	}
	if writeSucceeded {
		t.Fatalf("run_cmd should not mark write success")
	}
	cmdResult, ok := result.(tools.RunCmdResult)
	if !ok {
		t.Fatalf("unexpected result type: %T", result)
	}
	if cmdResult.ExitCode != 0 {
		t.Fatalf("expected exit_code=0, got %d (stderr=%v)", cmdResult.ExitCode, cmdResult.StderrLines)
	}
}

func TestShouldAbortOnRepeatedToolError_ConsecutiveOnly(t *testing.T) {
	state := &sessionState{ToolErrorCounts: make(map[string]int)}

	if shouldAbortOnRepeatedToolError(state, "apply_patch", errors.New("diff must not be empty"), 4) {
		t.Fatalf("did not expect abort on first error")
	}
	if shouldAbortOnRepeatedToolError(state, "write_file", errors.New("file exists"), 4) {
		t.Fatalf("did not expect abort after switching error key")
	}
	for i := 0; i < 3; i++ {
		if shouldAbortOnRepeatedToolError(state, "apply_patch", errors.New("diff must not be empty"), 4) {
			t.Fatalf("did not expect abort before threshold at i=%d", i)
		}
	}
	if !shouldAbortOnRepeatedToolError(state, "apply_patch", errors.New("diff must not be empty"), 4) {
		t.Fatalf("expected abort at threshold for consecutive identical errors")
	}
}

func TestRequiresWriteTools_FollowUpFromHistory(t *testing.T) {
	history := []models.Message{
		{Role: models.RoleUser, Content: "Create a hello world app in go using write_file via editor agent."},
		{Role: models.RoleAssistant, Content: "Created hello.go with a Hello, World! application."},
	}
	if !requiresWriteTools("Create it in the current directory", history) {
		t.Fatalf("expected follow-up write intent to be detected")
	}
}

func TestRequiresWriteTools_FollowUpWithoutWriteHistory(t *testing.T) {
	history := []models.Message{
		{Role: models.RoleUser, Content: "What is the weather today?"},
		{Role: models.RoleAssistant, Content: "It looks sunny."},
	}
	if requiresWriteTools("Create it in the current directory", history) {
		t.Fatalf("did not expect write intent for unrelated history")
	}
}

func TestRequiresWriteTools_ImplementationAmbiguityFalsePositiveAvoided(t *testing.T) {
	if requiresWriteTools("Please reduce implementation ambiguity in clarification output", nil) {
		t.Fatalf("did not expect write intent for non-write implementation wording")
	}
}

func TestRequiresWriteTools_ImplementFeatureIsWriteIntent(t *testing.T) {
	if !requiresWriteTools("implement feature X with tests", nil) {
		t.Fatalf("expected write intent for implement feature")
	}
}

func TestRequiresWriteTools_ImplementAPIEndpointIsWriteIntent(t *testing.T) {
	if !requiresWriteTools("implement API endpoint for health checks", nil) {
		t.Fatalf("expected write intent for implement API endpoint")
	}
}

func TestRequiresWriteTools_WriteFileKeywordIsWriteIntent(t *testing.T) {
	if !requiresWriteTools(`Use write_file with {"path":"a.txt","content":"ok"}`, nil) {
		t.Fatalf("expected write intent for write_file keyword")
	}
}

func TestRequiresWriteTools_ApplyPatchKeywordIsWriteIntent(t *testing.T) {
	if !requiresWriteTools("apply_patch to update auth store", nil) {
		t.Fatalf("expected write intent for apply_patch keyword")
	}
}

func TestRequiresWriteTools_ImplementationPlanNotWriteIntent(t *testing.T) {
	if requiresWriteTools("draft an implementation plan only", nil) {
		t.Fatalf("did not expect write intent for implementation plan wording")
	}
}

func TestNormalizeToolName_ExtractsLeadingTokenFromNoisyName(t *testing.T) {
	got := normalizeToolName(`project_tree} can't call project_tree? Need tool_call format`)
	if got != "project_tree" {
		t.Fatalf("expected normalized noisy tool name to project_tree, got %q", got)
	}
}

func TestInferPathFromPrompt_DoesNotTreatTaskNumberAsPath(t *testing.T) {
	if path, ok := inferPathFromPrompt("Task to execute: 2.2. Implement auth flow."); ok {
		t.Fatalf("did not expect task number to be inferred as path, got %q", path)
	}
}

func TestInferStandalonePathPayload_DoesNotTreatTaskNumberAsPath(t *testing.T) {
	if path := inferStandalonePathPayload("2.2"); path != "" {
		t.Fatalf("did not expect standalone task number to be inferred as path, got %q", path)
	}
}

func TestResolveEffectiveModelChain_DefaultFallback(t *testing.T) {
	rt := New(models.NewRouter(), tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "x",
			AllowedTools: []string{"dummy_tool"},
		},
	}, ".", Options{
		DefaultAgentID:    agents.AgentOrchestrator,
		DefaultModelChain: []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
	})

	chain, err := rt.ResolveEffectiveModelChain(agents.AgentOrchestrator)
	if err != nil {
		t.Fatalf("ResolveEffectiveModelChain: %v", err)
	}
	if len(chain) != 1 || chain[0].Provider != "fake" || chain[0].Model != "m1" {
		t.Fatalf("unexpected chain: %+v", chain)
	}
}

func TestRuntimeToolLoop_AppendsToolResult(t *testing.T) {
	client := &scriptedClient{responses: []string{
		`{"type":"tool_call","id":"call_1","name":"dummy_tool","args":{}}`,
		`{"type":"final","content":"done"}`,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(dummyTool{}); err != nil {
		t.Fatalf("register dummy tool: %v", err)
	}

	rt := New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "return JSON envelopes",
			AllowedTools: []string{"dummy_tool"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{
		DefaultAgentID:      agents.AgentOrchestrator,
		ProviderStrikeLimit: 10,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "run"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}

	reqs := client.Requests()
	if len(reqs) < 2 {
		t.Fatalf("expected at least 2 model requests, got %d", len(reqs))
	}
	foundToolResult := false
	for _, msg := range reqs[1].Messages {
		if strings.Contains(msg.Content, `"type":"tool_result"`) {
			foundToolResult = true
			break
		}
	}
	if !foundToolResult {
		t.Fatalf("expected second request to include tool_result message")
	}
}

func TestRuntime_DelegateAgentArgsJSONWrapper(t *testing.T) {
	delegateArgsJSON := `{"agent_id":"architect","prompt":"provide a short architecture plan"}`
	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"json": delegateArgsJSON,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "architect complete",
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "orchestrator complete",
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentArchitect: {
			ID:           agents.AgentArchitect,
			SystemPrompt: "architect",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "do something"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
}

func TestRunSession_DisableDelegationBlocksDelegateTool(t *testing.T) {
	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "do work",
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "clarified directly without delegation",
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput:         "clarify request",
		DisableDelegation: true,
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var (
		sawEditorSwitch bool
		sawDisabledHint bool
		sawError        bool
	)
	for ev := range events {
		switch ev.Type {
		case EventTypeError:
			if ev.Err == nil || !strings.Contains(strings.ToLower(ev.Err.Error()), "delegate_agent is disabled for this workflow") {
				t.Fatalf("unexpected runtime error: %v", ev.Err)
			}
			sawError = true
		case EventTypeAgentSwitch:
			if strings.Contains(strings.ToLower(ev.Message), "editor") {
				sawEditorSwitch = true
			}
		case EventTypeStatus:
			if strings.Contains(ev.Message, "delegate_agent is disabled for this workflow") {
				sawDisabledHint = true
			}
		}
	}
	if !sawError {
		t.Fatalf("expected runtime error for disabled delegation")
	}
	if sawEditorSwitch {
		t.Fatalf("expected no delegation switch to editor when delegation is disabled")
	}
	if !sawDisabledHint {
		t.Fatalf("expected disabled delegation status hint")
	}
}

func TestRunSession_DisableToolsBlocksAnyToolCall(t *testing.T) {
	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "dummy_tool",
			"args": map[string]any{},
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(dummyTool{}); err != nil {
		t.Fatalf("register dummy tool: %v", err)
	}

	rt := New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"dummy_tool"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput:      "clarify request",
		DisableTools:   true,
		AutoReflect:    false,
		AutoRoute:      false,
		History:        nil,
		PatchDecisions: nil,
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var (
		sawDone        bool
		sawError       bool
		sawDisableHint bool
	)
	for ev := range events {
		switch ev.Type {
		case EventTypeDone:
			sawDone = true
		case EventTypeError:
			sawError = true
			if ev.Err == nil || !strings.Contains(strings.ToLower(ev.Err.Error()), "tools are disabled for this workflow") {
				t.Fatalf("unexpected runtime error: %v", ev.Err)
			}
		case EventTypeStatus:
			if strings.Contains(strings.ToLower(ev.Message), "tools are disabled for this workflow") {
				sawDisableHint = true
			}
		}
	}
	if sawDone {
		t.Fatalf("did not expect done event")
	}
	if !sawError {
		t.Fatalf("expected runtime error for disabled tools")
	}
	if !sawDisableHint {
		t.Fatalf("expected disabled tools status hint")
	}
}

func TestRunSession_DisableToolsAllowsFinalWithoutWriteEnforcement(t *testing.T) {
	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "Clarification complete.",
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"read_file", "project_tree"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput:    "clarify request and reduce implementation ambiguity",
		DisableTools: true,
		AutoReflect:  false,
		AutoRoute:    false,
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var (
		sawDone              bool
		sawError             bool
		sawWriteIntentNudge  bool
		sawWriteRequiredFail bool
	)
	for ev := range events {
		switch ev.Type {
		case EventTypeDone:
			sawDone = true
		case EventTypeError:
			sawError = true
			if ev.Err != nil && strings.Contains(strings.ToLower(ev.Err.Error()), "without successful write operations") {
				sawWriteRequiredFail = true
			}
		case EventTypeStatus:
			if strings.Contains(strings.ToLower(ev.Message), "write intent detected") {
				sawWriteIntentNudge = true
			}
			if strings.Contains(strings.ToLower(ev.Message), "without successful write operations") {
				sawWriteRequiredFail = true
			}
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if sawError {
		t.Fatalf("did not expect runtime error")
	}
	if sawWriteIntentNudge {
		t.Fatalf("did not expect write_intent_nudge when tools are disabled")
	}
	if sawWriteRequiredFail {
		t.Fatalf("did not expect write-required failure when tools are disabled")
	}
}

func TestRunSession_NormalizesMisclassifiedFinalToolCall(t *testing.T) {
	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "final",
			"args": map[string]any{
				"content": "clarification summary",
			},
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"project_tree", "read_file", "delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput: "clarify request",
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var (
		sawDone             bool
		doneContent         string
		sawRuntimeError     bool
		sawNormalizedStatus bool
	)
	for ev := range events {
		switch ev.Type {
		case EventTypeDone:
			sawDone = true
			doneContent = ev.Content
		case EventTypeError:
			sawRuntimeError = true
		case EventTypeStatus:
			if strings.Contains(strings.ToLower(ev.Message), "normalized tool_call(name=final)") {
				sawNormalizedStatus = true
			}
		}
	}
	if sawRuntimeError {
		t.Fatalf("did not expect runtime error")
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if doneContent != "clarification summary" {
		t.Fatalf("unexpected done content: %q", doneContent)
	}
	if !sawNormalizedStatus {
		t.Fatalf("expected normalization status event")
	}
}

func TestRunSession_UsesHistoryMessages(t *testing.T) {
	client := &scriptedClient{responses: []string{
		`{"type":"final","content":"ok"}`,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "system prompt",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	history := []models.Message{
		{Role: models.RoleUser, Content: "prev question"},
		{Role: models.RoleAssistant, Content: "prev answer"},
	}
	events, err := rt.RunSession(ctx, SessionParams{
		UserInput: "next question",
		History:   history,
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}
	for range events {
	}

	reqs := client.Requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	msgs := reqs[0].Messages
	if len(msgs) != 5 {
		t.Fatalf("expected 5 messages (system + tool guardrail + history + user), got %d", len(msgs))
	}
	if msgs[0].Role != models.RoleSystem || msgs[0].Content != "system prompt" {
		t.Fatalf("unexpected system message: %+v", msgs[0])
	}
	if msgs[1].Role != models.RoleSystem || !strings.Contains(msgs[1].Content, "Tool guardrails") {
		t.Fatalf("unexpected tool guardrail message: %+v", msgs[1])
	}
	if msgs[2].Role != models.RoleUser || msgs[2].Content != "prev question" {
		t.Fatalf("unexpected history user message: %+v", msgs[2])
	}
	if msgs[3].Role != models.RoleAssistant || msgs[3].Content != "prev answer" {
		t.Fatalf("unexpected history assistant message: %+v", msgs[3])
	}
	if msgs[4].Role != models.RoleUser || msgs[4].Content != "next question" {
		t.Fatalf("unexpected current user message: %+v", msgs[4])
	}
}

func TestRunSession_AutoRouteToEditorByPrompt(t *testing.T) {
	client := &scriptedClient{responses: []string{
		`{"type":"final","content":"edited"}`,
	}}
	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrator prompt",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "editor prompt",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput:   "Create a new file hello.txt with hello world",
		AgentID:     agents.AgentOrchestrator,
		AutoRoute:   true,
		AutoReflect: false,
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawEditorSwitch bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeAgentSwitch && strings.Contains(ev.Message, "agent=editor") {
			sawEditorSwitch = true
		}
	}
	if !sawEditorSwitch {
		t.Fatalf("expected agent switch to editor from auto routing")
	}

	reqs := client.Requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	if len(reqs[0].Messages) == 0 || reqs[0].Messages[0].Content != "editor prompt" {
		t.Fatalf("expected editor system prompt after routing, got %#v", reqs[0].Messages)
	}
}

func TestRunSession_AutoReflectAddsSelfCheckStep(t *testing.T) {
	client := &scriptedClient{responses: []string{
		`{"type":"final","content":"first draft"}`,
		`{"type":"final","content":"final after self-check"}`,
	}}
	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "system prompt",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput:     "summarize repository",
		AutoReflect:   true,
		AutoRoute:     false,
		Workspace:     ".",
		History:       nil,
		ToolApprovals: nil,
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var doneContent string
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			doneContent = ev.Content
		}
	}
	if doneContent != "final after self-check" {
		t.Fatalf("expected reflected final content, got %q", doneContent)
	}

	reqs := client.Requests()
	if len(reqs) < 2 {
		t.Fatalf("expected at least 2 model requests for self-check, got %d", len(reqs))
	}
	foundSelfCheckPrompt := false
	for _, msg := range reqs[1].Messages {
		if msg.Role == models.RoleUser && strings.Contains(msg.Content, "Self-check your previous response") {
			foundSelfCheckPrompt = true
			break
		}
	}
	if !foundSelfCheckPrompt {
		t.Fatalf("expected second request to include self-check instruction")
	}
}

func TestRunSession_HistorySanitizesUnsupportedRoles(t *testing.T) {
	client := &scriptedClient{responses: []string{
		`{"type":"final","content":"ok"}`,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "system prompt",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	history := []models.Message{
		{Role: models.RoleSystem, Content: "must be dropped"},
		{Role: models.RoleUser, Content: "kept"},
		{Role: models.RoleAssistant, Content: "also kept"},
		{Role: models.RoleAssistant, Content: "   "},
	}
	events, err := rt.RunSession(ctx, SessionParams{
		UserInput: "next",
		History:   history,
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}
	for range events {
	}

	reqs := client.Requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	msgs := reqs[0].Messages
	if len(msgs) != 5 {
		t.Fatalf("expected 5 messages (system + tool guardrail + 2 sanitized history + user), got %d", len(msgs))
	}
	if msgs[1].Role != models.RoleSystem || !strings.Contains(msgs[1].Content, "Tool guardrails") {
		t.Fatalf("unexpected tool guardrail message: %+v", msgs[1])
	}
	if msgs[2].Content != "kept" || msgs[3].Content != "also kept" {
		t.Fatalf("unexpected sanitized history content: %+v", msgs)
	}
}

func TestRuntime_InvalidEnvelopeTriggersRetryThenSucceeds(t *testing.T) {
	client := &scriptedClient{responses: []string{
		"this is plain model output",
		`{"type":"final","content":"done after retry"}`,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	rt := New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "strict JSON",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{
		DefaultAgentID:      agents.AgentOrchestrator,
		ProviderStrikeLimit: 2,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "hi"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawToken bool
	var sawDone bool
	var sawError bool
	var sawStatus bool
	var doneContent string
	for ev := range events {
		if ev.Type == EventTypeToken && strings.Contains(ev.Token, "plain model output") {
			sawToken = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "invalid envelope") {
			sawStatus = true
		}
		if ev.Type == EventTypeDone {
			sawDone = true
			doneContent = ev.Content
		}
		if ev.Type == EventTypeError {
			sawError = true
		}
	}

	if !sawToken {
		t.Fatalf("expected token event with model output")
	}
	if !sawStatus {
		t.Fatalf("expected status warning for non-envelope output")
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if sawError {
		t.Fatalf("did not expect error event")
	}
	if doneContent != "done after retry" {
		t.Fatalf("unexpected done content: %q", doneContent)
	}
	reqs := client.Requests()
	if len(reqs) != 2 {
		t.Fatalf("expected two model attempts, got %d", len(reqs))
	}
	if got := reqs[1].Messages[len(reqs[1].Messages)-1].Content; !strings.Contains(got, "Protocol violation") {
		t.Fatalf("expected protocol-repair instruction in second request")
	}
}

func TestRuntime_SingleTargetStrikeFallbackAvoidsRoutingDeadEnd(t *testing.T) {
	client := &scriptedClient{responses: []string{
		"invalid envelope content",
		`{"type":"final","content":"ok after strike fallback"}`,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "strict JSON",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{
		DefaultAgentID:      agents.AgentOrchestrator,
		ProviderStrikeLimit: 1,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "hi"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawError bool
	var sawFallbackStatus bool
	for ev := range events {
		if ev.Type == EventTypeError {
			sawError = true
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "last resort") {
			sawFallbackStatus = true
		}
	}
	if sawError {
		t.Fatalf("did not expect error event")
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawFallbackStatus {
		t.Fatalf("expected strike fallback status event")
	}
}

func TestRuntime_TimeoutDuringStreamingIsNotClassifiedAsProtocolError(t *testing.T) {
	client := &timeoutThenValidClient{}
	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "strict JSON",
			AllowedTools: []string{"read_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  20 * time.Millisecond,
		},
	}, ".", Options{
		DefaultAgentID:      agents.AgentOrchestrator,
		ProviderStrikeLimit: 2,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "summarize repo"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawError bool
	var sawTimeoutRetryStatus bool
	var sawProtocolRetryStatus bool
	for ev := range events {
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeError {
			sawError = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(strings.ToLower(ev.Message), "timed out mid-output") {
			sawTimeoutRetryStatus = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(strings.ToLower(ev.Message), "invalid envelope; requesting strict json retry") {
			sawProtocolRetryStatus = true
		}
	}
	if sawError {
		t.Fatalf("did not expect runtime error")
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawTimeoutRetryStatus {
		t.Fatalf("expected timeout-mid-output retry status")
	}
	if sawProtocolRetryStatus {
		t.Fatalf("did not expect protocol-repair status for deadline-truncated stream")
	}
}

func TestRuntime_ProtocolViolationSwitchesModelTarget(t *testing.T) {
	badClient := &scriptedProviderClient{
		provider:  "bad",
		responses: []string{"plain text not envelope"},
	}
	goodClient := &scriptedProviderClient{
		provider:  "good",
		responses: []string{`{"type":"final","content":"ok"}`},
	}

	router := models.NewRouter()
	router.AddClient(badClient)
	router.AddClient(goodClient)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "strict JSON",
			AllowedTools: []string{},
			ModelChain: []agents.ModelTarget{
				{Provider: "bad", Model: "m1"},
				{Provider: "good", Model: "m2"},
			},
			MaxSteps:    3,
			StepTimeout: 5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "hi"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawSkipStatus bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "skipping model target") {
			sawSkipStatus = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawSkipStatus {
		t.Fatalf("expected model target skip status event")
	}

	if len(badClient.Requests()) != 1 {
		t.Fatalf("expected bad provider to be used once, got %d", len(badClient.Requests()))
	}
	if len(goodClient.Requests()) != 1 {
		t.Fatalf("expected good provider to be used once, got %d", len(goodClient.Requests()))
	}
}

func TestRuntime_EmitsModelEvent(t *testing.T) {
	client := &scriptedProviderClient{
		provider:  "openai",
		responses: []string{`{"type":"final","content":"ok"}`},
	}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "strict JSON",
			AllowedTools: []string{},
			ModelChain: []agents.ModelTarget{
				{Provider: "openai", Model: "gpt-4.1-mini"},
			},
			MaxSteps:    2,
			StepTimeout: 5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "hello"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawModel bool
	var sawDone bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeModel {
			sawModel = true
			if ev.ModelProvider != "openai" || ev.ModelName != "gpt-4.1-mini" {
				t.Fatalf("unexpected model event: %+v", ev)
			}
			if ev.Step != 1 {
				t.Fatalf("unexpected model step: %d", ev.Step)
			}
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
	}
	if !sawModel {
		t.Fatalf("expected model event")
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
}

func TestRuntime_ModelRequestIncludesReliabilityFields(t *testing.T) {
	client := &scriptedProviderClient{
		provider:  "openai",
		responses: []string{`{"type":"final","content":"ok"}`},
	}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "strict JSON",
			AllowedTools: []string{},
			ModelChain: []agents.ModelTarget{
				{Provider: "openai", Model: "gpt-4.1-mini"},
			},
			MaxSteps:    2,
			StepTimeout: 5 * time.Second,
		},
	}, ".", Options{
		DefaultAgentID:      agents.AgentOrchestrator,
		FirstTokenTimeout:   321 * time.Millisecond,
		ProviderStrikeLimit: 1,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "hello"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
	}

	reqs := client.Requests()
	if len(reqs) == 0 {
		t.Fatalf("expected at least one model request")
	}
	if reqs[0].FirstTokenTimeout != 321*time.Millisecond {
		t.Fatalf("unexpected FirstTokenTimeout: %s", reqs[0].FirstTokenTimeout)
	}
	if reqs[0].ResponseFormat == nil {
		t.Fatalf("expected ResponseFormat to be set")
	}
	if reqs[0].ResponseFormat.Type != "json_schema" {
		t.Fatalf("unexpected ResponseFormat.Type: %q", reqs[0].ResponseFormat.Type)
	}
}

func TestRuntime_FallbackWhenModelReturnsNoContent(t *testing.T) {
	emptyClient := &scriptedProviderClient{
		provider:  "empty",
		responses: []string{""},
	}
	goodClient := &scriptedProviderClient{
		provider:  "good",
		responses: []string{`{"type":"final","content":"ok"}`},
	}

	router := models.NewRouter()
	router.AddClient(emptyClient)
	router.AddClient(goodClient)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "strict JSON",
			AllowedTools: []string{},
			ModelChain: []agents.ModelTarget{
				{Provider: "empty", Model: "m1"},
				{Provider: "good", Model: "m2"},
			},
			MaxSteps:    3,
			StepTimeout: 5 * time.Second,
		},
	}, ".", Options{DefaultAgentID: agents.AgentOrchestrator})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "hello"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawModel bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeModel {
			sawModel = true
			if ev.ModelProvider != "good" || ev.ModelName != "m2" {
				t.Fatalf("expected model event for selected fallback target, got %+v", ev)
			}
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
	}

	if !sawModel {
		t.Fatalf("expected model selection event")
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if len(emptyClient.Requests()) != 1 {
		t.Fatalf("expected empty provider to be used once, got %d", len(emptyClient.Requests()))
	}
	if len(goodClient.Requests()) != 1 {
		t.Fatalf("expected good provider to be used once, got %d", len(goodClient.Requests()))
	}
}

func TestRuntime_MultiAgentApplyPatchHelloWorldFlow(t *testing.T) {
	repoRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoRoot, "hello"), 0o755); err != nil {
		t.Fatalf("mkdir hello: %v", err)
	}
	initial := "package main\n\nfunc main() {\n    println(\"placeholder\")\n}\n"
	targetPath := filepath.Join(repoRoot, "hello", "main.go")
	if err := os.WriteFile(targetPath, []byte(initial), 0o644); err != nil {
		t.Fatalf("write initial file: %v", err)
	}

	diff := `--- a/hello/main.go
+++ b/hello/main.go
@@ -1,5 +1,7 @@
 package main
+
+import "fmt"
 
 func main() {
-    println("placeholder")
+    fmt.Println("Hello, world!")
 }
`

	orchestratorCall := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "del_1",
		"name": "delegate_agent",
		"args": map[string]any{
			"agent_id": "editor",
			"prompt":   "Update hello/main.go into a hello world app using apply_patch.",
		},
	})
	editorApplyPatch := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "patch_1",
		"name": "apply_patch",
		"args": map[string]any{
			"diff":  diff,
			"apply": true,
		},
	})
	editorFinal := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "hello/main.go updated",
	})
	orchestratorFinal := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "Build complete",
	})

	client := &scriptedClient{responses: []string{
		orchestratorCall,  // orchestrator step 1
		editorApplyPatch,  // editor step 1
		editorFinal,       // editor step 2
		orchestratorFinal, // orchestrator step 2
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewApplyPatchTool(0)); err != nil {
		t.Fatalf("register apply_patch: %v", err)
	}

	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"apply_patch"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, reg, specs, repoRoot, Options{
		DefaultAgentID:     agents.AgentOrchestrator,
		MaxDelegateDepth:   2,
		DefaultMaxSteps:    4,
		DefaultStepTimeout: 5 * time.Second,
	})

	decisions := make(chan PatchDecision, 1)
	decisions <- PatchDecision{ID: "patch_1", Approve: true}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput:      "build hello world app",
		PatchDecisions: decisions,
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawPatchPreview bool
	var sawDelegateSwitch bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypePatchPreview && ev.PatchID == "patch_1" {
			sawPatchPreview = true
		}
		if ev.Type == EventTypeAgentSwitch && strings.Contains(ev.Message, "agent=editor") {
			sawDelegateSwitch = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawPatchPreview {
		t.Fatalf("expected patch preview event")
	}
	if !sawDelegateSwitch {
		t.Fatalf("expected delegate switch to editor")
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read patched file: %v", err)
	}
	want := "package main\n\nimport \"fmt\"\n\nfunc main() {\n    fmt.Println(\"Hello, world!\")\n}\n"
	if string(got) != want {
		t.Fatalf("unexpected file content:\n%s", string(got))
	}
}

func TestRuntime_MultiAgentWriteFileHelloWorldFlow(t *testing.T) {
	repoRoot := t.TempDir()
	targetRel := "hello_write/main.go"
	targetPath := filepath.Join(repoRoot, "hello_write", "main.go")
	content := "package main\n\nimport \"fmt\"\n\nfunc main() {\n    fmt.Println(\"Hello, world!\")\n}\n"

	orchestratorCall := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "del_1",
		"name": "delegate_agent",
		"args": map[string]any{
			"agent_id": "editor",
			"prompt":   "Create hello_write/main.go with a hello world program using write_file.",
		},
	})
	editorWrite := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "write_1",
		"name": "write_file",
		"args": map[string]any{
			"path":        targetRel,
			"content":     content,
			"create_dirs": true,
			"overwrite":   true,
		},
	})
	editorFinal := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "file created",
	})
	orchestratorFinal := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "done",
	})

	client := &scriptedClient{responses: []string{
		orchestratorCall,
		editorWrite,
		editorFinal,
		orchestratorFinal,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, reg, specs, repoRoot, Options{
		DefaultAgentID:     agents.AgentOrchestrator,
		MaxDelegateDepth:   2,
		DefaultMaxSteps:    4,
		DefaultStepTimeout: 5 * time.Second,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput: "build hello world app",
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawDelegateSwitch bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeAgentSwitch && strings.Contains(ev.Message, "agent=editor") {
			sawDelegateSwitch = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawDelegateSwitch {
		t.Fatalf("expected delegate switch to editor")
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(got) != content {
		t.Fatalf("unexpected file content:\n%s", string(got))
	}
}

func TestRuntime_OrchestratorDisallowedWriteToolRecoversViaDelegate(t *testing.T) {
	repoRoot := t.TempDir()
	targetRel := "hello_write/main.go"
	targetPath := filepath.Join(repoRoot, "hello_write", "main.go")
	content := "package main\n\nimport \"fmt\"\n\nfunc main() {\n    fmt.Println(\"Hello, world!\")\n}\n"

	// First response is an invalid orchestrator action (write_file is disallowed).
	orchestratorBadWrite := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "call_1",
		"name": "write_file",
		"args": map[string]any{
			"path":        targetRel,
			"content":     content,
			"create_dirs": true,
			"overwrite":   true,
		},
	})
	// Runtime should return a tool_result error and allow the model to recover.
	orchestratorDelegate := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "del_1",
		"name": "delegate_agent",
		"args": map[string]any{
			"agent_id": "editor",
			"prompt":   "Create hello_write/main.go with a hello world program using write_file.",
		},
	})
	editorWrite := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "write_1",
		"name": "write_file",
		"args": map[string]any{
			"path":        targetRel,
			"content":     content,
			"create_dirs": true,
			"overwrite":   true,
		},
	})
	editorFinal := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "file created",
	})
	orchestratorFinal := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "done",
	})

	client := &scriptedClient{responses: []string{
		orchestratorBadWrite,
		orchestratorDelegate,
		editorWrite,
		editorFinal,
		orchestratorFinal,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, reg, specs, repoRoot, Options{
		DefaultAgentID:     agents.AgentOrchestrator,
		MaxDelegateDepth:   2,
		DefaultMaxSteps:    6,
		DefaultStepTimeout: 5 * time.Second,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput: "Build a hello world app. Create hello_write/main.go using write_file via editor agent.",
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawToolFailureStatus bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "tool write_file failed") {
			sawToolFailureStatus = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawToolFailureStatus {
		t.Fatalf("expected tool failure status")
	}

	reqs := client.Requests()
	foundToolErrorResult := false
	for _, req := range reqs {
		for _, msg := range req.Messages {
			if strings.Contains(msg.Content, `"type":"tool_result"`) &&
				strings.Contains(msg.Content, `"name":"write_file"`) &&
				strings.Contains(msg.Content, "not allowed for agent") {
				foundToolErrorResult = true
				break
			}
		}
	}
	if !foundToolErrorResult {
		t.Fatalf("expected tool_result error feedback for disallowed write_file call")
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(got) != content {
		t.Fatalf("unexpected file content:\n%s", string(got))
	}
}

func TestRuntime_RejectsUnavailableToolInRuntime(t *testing.T) {
	unknownToolCall := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "call_1",
		"name": "ghost_tool",
		"args": map[string]any{},
	})
	final := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "done",
	})

	client := &scriptedClient{responses: []string{
		unknownToolCall,
		final,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"ghost_tool"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{
		DefaultAgentID: agents.AgentOrchestrator,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "do it"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawUnavailableStatus bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "not available in runtime") {
			sawUnavailableStatus = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawUnavailableStatus {
		t.Fatalf("expected unavailable-tool status")
	}

	reqs := client.Requests()
	foundToolErrorResult := false
	for _, req := range reqs {
		for _, msg := range req.Messages {
			if strings.Contains(msg.Content, `"type":"tool_result"`) &&
				strings.Contains(msg.Content, `"name":"ghost_tool"`) &&
				strings.Contains(msg.Content, "not available in runtime") {
				foundToolErrorResult = true
				break
			}
		}
	}
	if !foundToolErrorResult {
		t.Fatalf("expected tool_result error feedback for unavailable tool")
	}
}

func TestRuntime_NormalizesToolAliasToRegisteredTool(t *testing.T) {
	repoRoot := t.TempDir()
	targetRel := "alias.txt"
	targetPath := filepath.Join(repoRoot, targetRel)

	aliasWrite := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "call_1",
		"name": "write",
		"args": map[string]any{
			"path":      targetRel,
			"content":   "ok",
			"overwrite": true,
		},
	})
	final := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "done",
	})

	client := &scriptedClient{responses: []string{
		aliasWrite,
		final,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     3,
			StepTimeout:  5 * time.Second,
		},
	}, repoRoot, Options{
		DefaultAgentID: agents.AgentOrchestrator,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "create file"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawNormalizationStatus bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, `normalized tool "write" to "write_file"`) {
			sawNormalizationStatus = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawNormalizationStatus {
		t.Fatalf("expected tool normalization status event")
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(got) != "ok" {
		t.Fatalf("unexpected written content: %q", string(got))
	}
}

func TestRuntime_StopsOnRepeatedDelegateLoop(t *testing.T) {
	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "Try updating the file.",
			},
		}),
		"invalid output",
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_2",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "Try updating the file.",
			},
		}),
		"invalid output",
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_3",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "Try updating the file.",
			},
		}),
		"invalid output",
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_4",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "Try updating the file.",
			},
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	rt := New(router, tools.NewRegistry(), map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     10,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     1,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{
		DefaultAgentID:      agents.AgentOrchestrator,
		ProviderStrikeLimit: 10,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "Please do the task."})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var gotErr error
	for ev := range events {
		if ev.Type == EventTypeError {
			gotErr = ev.Err
		}
	}
	if gotErr == nil {
		t.Fatalf("expected runtime error for delegate loop guard")
	}
	if !strings.Contains(strings.ToLower(gotErr.Error()), "delegate loop detected") {
		t.Fatalf("unexpected error: %v", gotErr)
	}
}

func TestRuntime_AutoRetriesWriteFileWithOverwriteOnRepeatedConflict(t *testing.T) {
	repoRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoRoot, "sandbox"), 0o755); err != nil {
		t.Fatalf("mkdir sandbox: %v", err)
	}
	targetPath := filepath.Join(repoRoot, "sandbox", "index.html")
	if err := os.WriteFile(targetPath, []byte("<h1>old</h1>\n"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	targetRel := "sandbox/index.html"
	newContent := "<html><body><h1>Maintenance</h1></body></html>\n"

	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "Create sandbox/index.html as maintenance page.",
			},
		}),
		// editor attempt 1: write conflict
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "w1",
			"name": "write_file",
			"args": map[string]any{
				"path":      targetRel,
				"content":   newContent,
				"overwrite": false,
			},
		}),
		// editor attempt 2: same conflict -> runtime should auto retry with overwrite=true
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "w2",
			"name": "write_file",
			"args": map[string]any{
				"path":      targetRel,
				"content":   newContent,
				"overwrite": false,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "updated",
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "done",
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, reg, specs, repoRoot, Options{
		DefaultAgentID: agents.AgentOrchestrator,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "Create maintenance page"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawAutoRetryStatus bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "auto-retrying write_file with overwrite=true") {
			sawAutoRetryStatus = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawAutoRetryStatus {
		t.Fatalf("expected auto-retry status event")
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read target file: %v", err)
	}
	if string(got) != newContent {
		t.Fatalf("expected overwritten content, got:\n%s", string(got))
	}
}

func TestPromptRequestsFullReplacement(t *testing.T) {
	tests := []struct {
		prompt string
		want   bool
	}{
		{prompt: "Create sandbox/index.html as maintenance page.", want: true},
		{prompt: "Overwrite hello_world.py with refreshed content.", want: true},
		{prompt: "Rewrite the whole file at .autopilot/specs/demo/design.md using write_file only.", want: true},
		{prompt: "Now add an emoji to the string in hello_world.py", want: false},
		{prompt: "Now create a function and call it after hello_world()", want: false},
	}
	for _, tc := range tests {
		got := promptRequestsFullReplacement(tc.prompt)
		if got != tc.want {
			t.Fatalf("promptRequestsFullReplacement(%q)=%v want %v", tc.prompt, got, tc.want)
		}
	}
}

func TestRuntime_WriteFileIncrementalEditsDoNotAutoOverwrite(t *testing.T) {
	repoRoot := t.TempDir()
	targetRel := "hello_world.py"
	targetPath := filepath.Join(repoRoot, targetRel)
	original := "print('Hello, World! 😊')\n"
	if err := os.WriteFile(targetPath, []byte(original), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := New(models.NewRouter(), reg, map[string]agents.Spec{
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"write_file"},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}, repoRoot, Options{DefaultAgentID: agents.AgentEditor})

	args := json.RawMessage(`{"path":"hello_world.py","content":"print('Hello, World!')\n","overwrite":false}`)
	call := &ToolCallEnvelope{
		ID:   "w1",
		Name: "write_file",
		Args: &args,
	}

	params := loopParams{
		AgentID:       agents.AgentEditor,
		Prompt:        "Now add a function that sums two numbers and call it after hello world",
		WorkspaceRoot: repoRoot,
		State: &sessionState{
			WriteConflicts: make(map[string]int),
		},
	}
	events := make(chan Event, 8)
	defer close(events)

	_, _, err := rt.executeWriteFileWithConflictRecovery(context.Background(), params, mustGetTool(t, reg, "write_file"), call, events)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "overwrite=false") {
		t.Fatalf("expected initial overwrite conflict, got %v", err)
	}
	_, _, err = rt.executeWriteFileWithConflictRecovery(context.Background(), params, mustGetTool(t, reg, "write_file"), call, events)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "use apply_patch for incremental edits") {
		t.Fatalf("expected incremental-edit safeguard error, got %v", err)
	}

	got, readErr := os.ReadFile(targetPath)
	if readErr != nil {
		t.Fatalf("read file: %v", readErr)
	}
	if string(got) != original {
		t.Fatalf("file should remain unchanged, got:\n%s", string(got))
	}
}

func TestRuntime_WriteFileBlocksUnsafeOverwriteForIncrementalEdit(t *testing.T) {
	repoRoot := t.TempDir()
	targetRel := "hello_world.py"
	targetPath := filepath.Join(repoRoot, targetRel)
	original := "print('Hello, World! 😊')\n"
	if err := os.WriteFile(targetPath, []byte(original), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	rt := New(models.NewRouter(), reg, map[string]agents.Spec{
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"write_file"},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}, repoRoot, Options{DefaultAgentID: agents.AgentEditor})

	args := json.RawMessage(`{"path":"hello_world.py","content":"print('Hello, World!')\n","overwrite":true}`)
	call := &ToolCallEnvelope{
		ID:   "w1",
		Name: "write_file",
		Args: &args,
	}

	params := loopParams{
		AgentID:       agents.AgentEditor,
		Prompt:        "Now add an emoji to the string",
		WorkspaceRoot: repoRoot,
		State: &sessionState{
			WriteConflicts: make(map[string]int),
		},
	}
	events := make(chan Event, 8)
	defer close(events)

	_, _, err := rt.executeWriteFileWithConflictRecovery(context.Background(), params, mustGetTool(t, reg, "write_file"), call, events)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unsafe overwrite blocked") {
		t.Fatalf("expected unsafe-overwrite safeguard error, got %v", err)
	}

	got, readErr := os.ReadFile(targetPath)
	if readErr != nil {
		t.Fatalf("read file: %v", readErr)
	}
	if string(got) != original {
		t.Fatalf("file should remain unchanged, got:\n%s", string(got))
	}
}

func TestRuntime_FinalizesImmediatelyAfterSuccessfulDelegation(t *testing.T) {
	repoRoot := t.TempDir()
	targetRel := "sandbox/maintenance.html"
	targetPath := filepath.Join(repoRoot, "sandbox", "maintenance.html")
	targetContent := "<html><body>ok</body></html>\n"

	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "Create sandbox/maintenance.html",
			},
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "w1",
			"name": "write_file",
			"args": map[string]any{
				"path":        targetRel,
				"content":     targetContent,
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "editor done",
		}),
		// Orchestrator incorrectly delegates same task again.
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_2",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "Create sandbox/maintenance.html",
			},
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, reg, specs, repoRoot, Options{
		DefaultAgentID: agents.AgentOrchestrator,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "Create maintenance page"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var editorSwitches int
	var sawDone bool
	var sawFinalizeStatus bool
	var doneContent string
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
			doneContent = ev.Content
		}
		if ev.Type == EventTypeAgentSwitch && strings.Contains(ev.Message, "agent=editor") {
			editorSwitches++
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "delegation succeeded; finalizing orchestrator response") {
			sawFinalizeStatus = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if editorSwitches != 1 {
		t.Fatalf("expected exactly one delegate editor loop, got %d", editorSwitches)
	}
	if !sawFinalizeStatus {
		t.Fatalf("expected immediate delegation finalize status")
	}
	if doneContent != "editor done" {
		t.Fatalf("expected done content from delegate result, got %q", doneContent)
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read target file: %v", err)
	}
	if string(got) != targetContent {
		t.Fatalf("unexpected file content:\n%s", string(got))
	}
}

func TestRuntime_ReusesDelegateResultForSameLoopTarget(t *testing.T) {
	repoRoot := t.TempDir()

	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "reviewer",
				"prompt":   "Inspect sandbox/index.html and summarize issues",
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "reviewer done",
		}),
		// Prompt wording changes slightly; runtime should still hard-block
		// re-delegating to the same target in the same parent loop.
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_2",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "reviewer",
				"prompt":   "Please inspect sandbox/index.html and list issues now",
			},
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	specs := map[string]agents.Spec{
		"controller": {
			ID:           "controller",
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentReviewer: {
			ID:           agents.AgentReviewer,
			SystemPrompt: "review",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, tools.NewRegistry(), specs, repoRoot, Options{
		DefaultAgentID: "controller",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "Inspect sandbox/index.html and summarize issues"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var reviewerSwitches int
	var sawDone bool
	var sawReuseSameLoopTarget bool
	var doneContent string
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
			doneContent = ev.Content
		}
		if ev.Type == EventTypeAgentSwitch && strings.Contains(ev.Message, "agent=reviewer") {
			reviewerSwitches++
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "delegate target reviewer already succeeded in this loop; reusing result") {
			sawReuseSameLoopTarget = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if reviewerSwitches != 1 {
		t.Fatalf("expected exactly one delegate reviewer loop, got %d", reviewerSwitches)
	}
	if !sawReuseSameLoopTarget {
		t.Fatalf("expected same-loop target delegate reuse status")
	}
	if doneContent != "reviewer done" {
		t.Fatalf("expected done content from delegate result, got %q", doneContent)
	}
}

func TestRuntime_OrchestratorFinalizesAfterDelegateSuccess(t *testing.T) {
	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "reviewer",
				"prompt":   "Inspect project and summarize findings",
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "reviewer done",
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentReviewer: {
			ID:           agents.AgentReviewer,
			SystemPrompt: "review",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, tools.NewRegistry(), specs, ".", Options{
		DefaultAgentID: agents.AgentOrchestrator,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "Summarize repo"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}
	var doneContent string
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			doneContent = ev.Content
		}
	}
	if doneContent != "reviewer done" {
		t.Fatalf("expected orchestrator to finalize delegated result, got %q", doneContent)
	}

	reqs := client.Requests()
	if len(reqs) != 2 {
		t.Fatalf("expected exactly 2 model requests (orchestrator + reviewer), got %d", len(reqs))
	}
}

func TestRuntime_DelegateContextIsolation(t *testing.T) {
	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "del_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "Create README summary",
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "editor done",
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)
	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}
	rt := New(router, tools.NewRegistry(), specs, ".", Options{
		DefaultAgentID: agents.AgentOrchestrator,
	})

	history := []models.Message{
		{Role: models.RoleUser, Content: "Parent history user content"},
		{Role: models.RoleAssistant, Content: `Parent tool transcript {"type":"tool_call","name":"write_file"}`},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput: "Delegate this task",
		History:   history,
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
	}

	reqs := client.Requests()
	if len(reqs) < 2 {
		t.Fatalf("expected at least 2 requests, got %d", len(reqs))
	}
	editorMsgs := reqs[1].Messages
	if len(editorMsgs) != 3 {
		t.Fatalf("expected isolated delegate request with 3 messages (system + tool guardrail + user), got %d", len(editorMsgs))
	}
	if strings.Contains(editorMsgs[2].Content, "Write constraints: when calling write_file") {
		t.Fatalf("did not expect write constraints in non-write delegate prompt, got %q", editorMsgs[2].Content)
	}
	for _, msg := range editorMsgs {
		if strings.Contains(msg.Content, "Parent history user content") ||
			strings.Contains(msg.Content, `"type":"tool_call"`) {
			t.Fatalf("delegate context leaked parent history: %q", msg.Content)
		}
	}
}

func TestRuntime_ToolCallBudgetExceeded(t *testing.T) {
	repeatedToolCall := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "t1",
		"name": "dummy_tool",
		"args": map[string]any{},
	})
	client := &scriptedClient{responses: []string{
		repeatedToolCall,
		repeatedToolCall,
		repeatedToolCall,
		repeatedToolCall,
	}}
	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(dummyTool{}); err != nil {
		t.Fatalf("register dummy tool: %v", err)
	}

	rt := New(router, reg, map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"dummy_tool"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     8,
			StepTimeout:  5 * time.Second,
		},
	}, ".", Options{
		DefaultAgentID: agents.AgentOrchestrator,
		MaxToolCalls:   2,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "run dummy repeatedly"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var gotErr error
	for ev := range events {
		if ev.Type == EventTypeError {
			gotErr = ev.Err
		}
	}
	if gotErr == nil {
		t.Fatalf("expected runtime error when tool budget is exceeded")
	}
	if !strings.Contains(strings.ToLower(gotErr.Error()), "tool call budget exceeded") {
		t.Fatalf("unexpected error: %v", gotErr)
	}
}

func TestModelStrikeWeightByFailureType(t *testing.T) {
	if got := modelStrikeWeight("protocol-invalid envelope", 0, 3); got != 1 {
		t.Fatalf("expected protocol-invalid retry weight to be 1, got %d", got)
	}
	if got := modelStrikeWeight("empty response", 0, 3); got != 2 {
		t.Fatalf("expected empty response heavier penalty, got %d", got)
	}
	if got := modelStrikeWeight("first token timeout after 4s", 4, 3); got != 1 {
		t.Fatalf("expected timeout with prior successes to degrade slowly, got %d", got)
	}
}

func TestRuntime_DelegateAgentRecoversMissingAgentID(t *testing.T) {
	repoRoot := t.TempDir()
	targetRel := "sandbox/auto_recovery.txt"
	targetPath := filepath.Join(repoRoot, "sandbox", "auto_recovery.txt")
	targetContent := "recovered\n"

	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"prompt": "Create sandbox/auto_recovery.txt with content recovered",
			},
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "write_file",
			"args": map[string]any{
				"path":        targetRel,
				"content":     targetContent,
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "editor wrote file",
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, reg, specs, repoRoot, Options{
		DefaultAgentID: agents.AgentOrchestrator,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{UserInput: "Create a file in sandbox"})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawRecoveryStatus bool
	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "delegate_agent missing agent_id; inferred editor") {
			sawRecoveryStatus = true
		}
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if !sawRecoveryStatus {
		t.Fatalf("expected delegate missing-agent recovery status")
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read target file: %v", err)
	}
	if string(got) != targetContent {
		t.Fatalf("unexpected file content:\n%s", string(got))
	}
}

func TestRuntime_ScopesWriteFileToConfiguredWorkspace(t *testing.T) {
	repoRoot := t.TempDir()
	targetPath := filepath.Join(repoRoot, "sandbox", "index.html")
	targetContent := "<html>workspace scoped</html>\n"

	client := &scriptedClient{responses: []string{
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "delegate_agent",
			"args": map[string]any{
				"agent_id": "editor",
				"prompt":   "Create index.html in this workspace",
			},
		}),
		mustJSON(t, map[string]any{
			"type": "tool_call",
			"id":   "call_1",
			"name": "write_file",
			"args": map[string]any{
				"path":        "index.html",
				"content":     targetContent,
				"create_dirs": true,
				"overwrite":   true,
			},
		}),
		mustJSON(t, map[string]any{
			"type":    "final",
			"content": "editor wrote file",
		}),
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewWriteFileTool(0)); err != nil {
		t.Fatalf("register write_file: %v", err)
	}

	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     6,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"write_file"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     4,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, reg, specs, repoRoot, Options{
		DefaultAgentID: agents.AgentOrchestrator,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput: "Create a workspace-scoped index page",
		Workspace: "sandbox",
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	for ev := range events {
		if ev.Type == EventTypeError {
			t.Fatalf("unexpected runtime error: %v", ev.Err)
		}
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read target file: %v", err)
	}
	if string(got) != targetContent {
		t.Fatalf("unexpected file content:\n%s", string(got))
	}
}

func TestRuntime_WriteIntentFailsWhenNoSuccessfulWriteOccurs(t *testing.T) {
	repoRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoRoot, "hello_write"), 0o755); err != nil {
		t.Fatalf("mkdir hello_write: %v", err)
	}
	targetPath := filepath.Join(repoRoot, "hello_write", "main.go")
	initial := "package main\n\nfunc main() {\n    println(\"initial\")\n}\n"
	if err := os.WriteFile(targetPath, []byte(initial), 0o644); err != nil {
		t.Fatalf("write initial file: %v", err)
	}

	orchestratorDelegate := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "del_1",
		"name": "delegate_agent",
		"args": map[string]any{
			"agent_id": "editor",
			"prompt":   "Update hello_write/main.go using apply_patch.",
		},
	})
	editorBadPatch := mustJSON(t, map[string]any{
		"type": "tool_call",
		"id":   "patch_1",
		"name": "apply_patch",
		"args": map[string]any{
			"diff":  "",
			"apply": true,
		},
	})
	editorFinal := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "updated",
	})
	orchestratorFinal := mustJSON(t, map[string]any{
		"type":    "final",
		"content": "done",
	})

	client := &scriptedClient{responses: []string{
		orchestratorDelegate,
		editorBadPatch,
		editorFinal,
		orchestratorFinal,
	}}

	router := models.NewRouter()
	router.AddClient(client)

	reg := tools.NewRegistry()
	if err := reg.Register(tools.NewApplyPatchTool(0)); err != nil {
		t.Fatalf("register apply_patch: %v", err)
	}

	specs := map[string]agents.Spec{
		agents.AgentOrchestrator: {
			ID:           agents.AgentOrchestrator,
			SystemPrompt: "orchestrate",
			AllowedTools: []string{"delegate_agent"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
		agents.AgentEditor: {
			ID:           agents.AgentEditor,
			SystemPrompt: "edit",
			AllowedTools: []string{"apply_patch"},
			ModelChain:   []agents.ModelTarget{{Provider: "fake", Model: "m1"}},
			MaxSteps:     2,
			StepTimeout:  5 * time.Second,
		},
	}

	rt := New(router, reg, specs, repoRoot, Options{
		DefaultAgentID:     agents.AgentOrchestrator,
		MaxDelegateDepth:   2,
		DefaultMaxSteps:    4,
		DefaultStepTimeout: 5 * time.Second,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	events, err := rt.RunSession(ctx, SessionParams{
		UserInput: "Create a hello world app in go using write_file via editor agent.",
	})
	if err != nil {
		t.Fatalf("RunSession: %v", err)
	}

	var sawDone bool
	var sawError bool
	var sawWriteFailure bool
	var sawWriteFailureStatus bool
	for ev := range events {
		if ev.Type == EventTypeDone {
			sawDone = true
		}
		if ev.Type == EventTypeError {
			sawError = true
			if strings.Contains(ev.Err.Error(), "without successful write operations") {
				sawWriteFailure = true
			}
		}
		if ev.Type == EventTypeStatus && strings.Contains(ev.Message, "without successful write operations") {
			sawWriteFailureStatus = true
		}
	}
	if sawDone {
		t.Fatalf("did not expect done event")
	}
	if !sawError {
		t.Fatalf("expected runtime error")
	}
	if !sawWriteFailure && !sawWriteFailureStatus {
		t.Fatalf("expected write-failure enforcement signal")
	}

	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if string(got) != initial {
		t.Fatalf("file should remain unchanged, got:\n%s", string(got))
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal JSON: %v", err)
	}
	return string(b)
}

func mustGetTool(t *testing.T, reg *tools.Registry, name string) tools.Tool {
	t.Helper()
	tool, ok := reg.Get(name)
	if !ok {
		t.Fatalf("tool %q not registered", name)
	}
	return tool
}

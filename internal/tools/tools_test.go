package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeCommandExecutor struct {
	last CommandExecution
	res  RunCmdResult
	err  error
}

func (f *fakeCommandExecutor) Execute(ctx context.Context, exec CommandExecution) (RunCmdResult, error) {
	f.last = exec
	return f.res, f.err
}

func TestResolvePath_PreventsEscape(t *testing.T) {
	root := "/repo/root"
	if _, err := ResolvePath(root, "../etc/passwd"); err == nil {
		t.Fatalf("expected escape error")
	}
}

func TestToRepoRelative_RejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(target, []byte("secret"), 0o644); err != nil {
		t.Fatalf("write target: %v", err)
	}
	mustSymlink(t, target, filepath.Join(root, "secret-link.txt"))

	if _, err := ToRepoRelative(root, filepath.Join(root, "secret-link.txt")); err == nil {
		t.Fatalf("expected symlink escape error")
	}
}

func TestParseRipgrepJSONLine_Match(t *testing.T) {
	line := []byte(`{"type":"match","data":{"path":{"text":"internal/tools/file.go"},"lines":{"text":"example line\n"},"line_number":3,"submatches":[{"start":8}]}}`)
	var res RgSearchResult
	if err := parseRipgrepJSONLine(line, &res); err != nil {
		t.Fatalf("parseRipgrepJSONLine: %v", err)
	}
	if len(res.Matches) != 1 {
		t.Fatalf("expected 1 match, got %d", len(res.Matches))
	}
	m := res.Matches[0]
	if m.File != "internal/tools/file.go" || m.Line != 3 || m.Column != 9 {
		t.Fatalf("unexpected match: %+v", m)
	}
	if m.Text != "example line" {
		t.Fatalf("unexpected text: %q", m.Text)
	}
}

func TestReadFileTool_Basic(t *testing.T) {
	dir := t.TempDir()
	content := "line1\nline2\nline3\n"
	if err := os.WriteFile(filepath.Join(dir, "test.txt"), []byte(content), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	tool := NewReadFileTool(10)
	raw, _ := json.Marshal(ReadFileArgs{Path: "test.txt", Offset: 1, Limit: 2})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	resAny, err := tool.Call(ctx, dir, raw)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	res := resAny.(ReadFileResult)
	if len(res.Lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(res.Lines))
	}
	if !res.EOF {
		t.Fatalf("expected EOF=true")
	}
}

func TestReadFileTool_RejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(target, []byte("secret"), 0o644); err != nil {
		t.Fatalf("write target: %v", err)
	}
	mustSymlink(t, target, filepath.Join(root, "secret-link.txt"))

	tool := NewReadFileTool(10)
	raw, _ := json.Marshal(ReadFileArgs{Path: "secret-link.txt"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if _, err := tool.Call(ctx, root, raw); err == nil || !strings.Contains(err.Error(), "escapes repository root") {
		t.Fatalf("expected symlink escape error, got %v", err)
	}
}

func TestRunCmdTool_Allowlist(t *testing.T) {
	tool := NewRunCmdTool(5*time.Second, [][]string{{"echo"}}, 10)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	allowedRaw, _ := json.Marshal(RunCmdArgs{Command: []string{"echo", "hello"}})
	resAny, err := tool.Call(ctx, t.TempDir(), allowedRaw)
	if err != nil {
		t.Fatalf("allowed command failed: %v", err)
	}
	res := resAny.(RunCmdResult)
	if res.ExitCode != 0 {
		t.Fatalf("expected exit code 0, got %d", res.ExitCode)
	}

	disallowedRaw, _ := json.Marshal(RunCmdArgs{Command: []string{"ls"}})
	if _, err := tool.Call(ctx, t.TempDir(), disallowedRaw); err == nil {
		t.Fatalf("expected disallowed command error")
	}
}

func TestRunCmdTool_RejectsSymlinkedDirEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mustSymlink(t, outside, filepath.Join(root, "outside-link"))

	tool := NewRunCmdTool(5*time.Second, [][]string{{"echo"}}, 10)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	raw, _ := json.Marshal(RunCmdArgs{
		Command: []string{"echo", "hello"},
		Dir:     "outside-link",
	})
	if _, err := tool.Call(ctx, root, raw); err == nil || !strings.Contains(err.Error(), "escapes repository root") {
		t.Fatalf("expected symlink escape error, got %v", err)
	}
}

func TestRunCmdTool_UsesCustomCommandExecutor(t *testing.T) {
	exec := &fakeCommandExecutor{
		res: RunCmdResult{
			Command:     []string{"go", "test", "./..."},
			ExitCode:    0,
			StdoutLines: []string{"ok"},
		},
	}
	tool := NewRunCmdToolWithExecutor(5*time.Second, [][]string{{"go", "test"}}, 10, exec)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	raw, _ := json.Marshal(RunCmdArgs{
		Command: []string{"go", "test", "./..."},
		Dir:     ".",
	})
	resAny, err := tool.Call(ctx, t.TempDir(), raw)
	if err != nil {
		t.Fatalf("run_cmd with custom executor: %v", err)
	}
	res := resAny.(RunCmdResult)
	if res.ExitCode != 0 || len(res.StdoutLines) != 1 || res.StdoutLines[0] != "ok" {
		t.Fatalf("unexpected executor result: %+v", res)
	}
	if len(exec.last.Command) != 3 || exec.last.Command[0] != "go" || exec.last.Command[1] != "test" {
		t.Fatalf("unexpected executor command: %+v", exec.last)
	}
	if exec.last.WorkDir == "" {
		t.Fatalf("expected resolved workdir to be set")
	}
}

func TestProjectTreeTool_RespectsGitignore(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored/\n"), 0o644); err != nil {
		t.Fatalf("write .gitignore: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "ignored"), 0o755); err != nil {
		t.Fatalf("mkdir ignored: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignored", "secret.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write ignored file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "visible.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatalf("write visible file: %v", err)
	}

	tool := NewProjectTreeTool(100, 4)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	raw, _ := json.Marshal(ProjectTreeArgs{Path: "."})
	resAny, err := tool.Call(ctx, dir, raw)
	if err != nil {
		t.Fatalf("project_tree failed: %v", err)
	}
	res := resAny.(ProjectTreeResult)

	for _, e := range res.Entries {
		if e.Path == "ignored" || e.Path == "ignored/secret.txt" {
			t.Fatalf("ignored path leaked into result: %s", e.Path)
		}
	}
}

func TestRgSearchTool_PortableSearchRespectsGitignore(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("ignored/\nignored_file.txt\n"), 0o644); err != nil {
		t.Fatalf("write .gitignore: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "ignored"), 0o755); err != nil {
		t.Fatalf("mkdir ignored: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignored", "inside.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatalf("write ignored dir file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignored_file.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatalf("write ignored file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "visible.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatalf("write visible file: %v", err)
	}

	tool := NewRgSearchTool(time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	res, err := tool.portableSearch(ctx, dir, RgSearchArgs{Pattern: "needle", MaxResults: 10})
	if err != nil {
		t.Fatalf("portableSearch: %v", err)
	}
	if len(res.Matches) != 1 {
		t.Fatalf("expected 1 visible match, got %d: %+v", len(res.Matches), res.Matches)
	}
	if res.Matches[0].File != "visible.txt" {
		t.Fatalf("unexpected visible match path: %+v", res.Matches[0])
	}
}

func TestWriteFileTool_CreateAndOverwrite(t *testing.T) {
	dir := t.TempDir()
	tool := NewWriteFileTool(1024)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	createRaw, _ := json.Marshal(WriteFileArgs{
		Path:       "app/main.go",
		Content:    "package main\n\nfunc main() {}\n",
		CreateDirs: true,
		Overwrite:  false,
	})
	resAny, err := tool.Call(ctx, dir, createRaw)
	if err != nil {
		t.Fatalf("write_file create failed: %v", err)
	}
	res := resAny.(WriteFileResult)
	if !res.Created || res.Overwritten || res.Unchanged {
		t.Fatalf("unexpected create result: %+v", res)
	}

	resAny, err = tool.Call(ctx, dir, createRaw)
	if err != nil {
		t.Fatalf("expected idempotent write success, got error: %v", err)
	}
	res = resAny.(WriteFileResult)
	if res.Created || res.Overwritten || !res.Unchanged {
		t.Fatalf("unexpected idempotent result: %+v", res)
	}

	diffContentRaw, _ := json.Marshal(WriteFileArgs{
		Path:      "app/main.go",
		Content:   "package main\n\nfunc main(){println(\"different\")}\n",
		Overwrite: false,
	})
	if _, err := tool.Call(ctx, dir, diffContentRaw); err == nil {
		t.Fatalf("expected overwrite=false error when content differs")
	}

	overwriteRaw, _ := json.Marshal(WriteFileArgs{
		Path:      "app/main.go",
		Content:   "package main\n\nfunc main(){println(\"ok\")}\n",
		Overwrite: true,
	})
	resAny, err = tool.Call(ctx, dir, overwriteRaw)
	if err != nil {
		t.Fatalf("write_file overwrite failed: %v", err)
	}
	res = resAny.(WriteFileResult)
	if res.Created || !res.Overwritten || res.Unchanged {
		t.Fatalf("unexpected overwrite result: %+v", res)
	}
}

func TestWriteFileTool_RejectsMissingParentWhenCreateDirsFalse(t *testing.T) {
	dir := t.TempDir()
	tool := NewWriteFileTool(1024)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	raw, _ := json.Marshal(WriteFileArgs{
		Path:      "nested/deeper/hello.txt",
		Content:   "hello",
		Overwrite: false,
		// create_dirs intentionally omitted/false.
	})
	if _, err := tool.Call(ctx, dir, raw); err == nil || !strings.Contains(err.Error(), "parent directory does not exist; set create_dirs=true") {
		t.Fatalf("expected strict parent-directory error, got %v", err)
	}
}

func TestWriteFileTool_RejectsSymlinkedParentEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mustSymlink(t, outside, filepath.Join(root, "outside-link"))

	tool := NewWriteFileTool(1024)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	raw, _ := json.Marshal(WriteFileArgs{
		Path:      "outside-link/hello.txt",
		Content:   "hello",
		Overwrite: false,
	})
	if _, err := tool.Call(ctx, root, raw); err == nil || !strings.Contains(err.Error(), "escapes repository root") {
		t.Fatalf("expected symlink escape error, got %v", err)
	}
}

func TestWriteFileTool_RejectsEmptyContentOnCreate(t *testing.T) {
	dir := t.TempDir()
	tool := NewWriteFileTool(1024)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	raw, _ := json.Marshal(WriteFileArgs{
		Path:      "src/package.json",
		Content:   "   ",
		Overwrite: false,
	})
	if _, err := tool.Call(ctx, dir, raw); err == nil {
		t.Fatalf("expected empty-content create error")
	}
}

func TestWriteFileTool_RejectsAmbiguousRootFilename(t *testing.T) {
	dir := t.TempDir()
	tool := NewWriteFileTool(1024)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	raw, _ := json.Marshal(WriteFileArgs{
		Path:      "todo-list-app",
		Content:   "hello",
		Overwrite: false,
	})
	if _, err := tool.Call(ctx, dir, raw); err == nil {
		t.Fatalf("expected ambiguous filename error")
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported in test environment: %v", err)
	}
}

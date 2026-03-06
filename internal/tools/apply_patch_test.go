package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseUnifiedDiffAndPreview(t *testing.T) {
	diff := `--- a/test.txt
+++ b/test.txt
@@ -1,2 +1,2 @@
-old
+new
 same
`
	files, err := parseUnifiedDiff(diff)
	if err != nil {
		t.Fatalf("parseUnifiedDiff: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(files))
	}
	if files[0].Path != "test.txt" {
		t.Fatalf("unexpected path: %s", files[0].Path)
	}
	if len(files[0].Hunks) != 1 {
		t.Fatalf("expected 1 hunk, got %d", len(files[0].Hunks))
	}
}

func TestApplyPatchTool_ValidateAndApply(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(path, []byte("old\nsame\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	diff := `--- a/file.txt
+++ b/file.txt
@@ -1,2 +1,2 @@
-old
+new
 same
`
	tool := NewApplyPatchTool(0)

	args := ApplyPatchArgs{
		Diff:  diff,
		Apply: false,
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	resAny, err := tool.Call(ctx, dir, raw)
	if err != nil {
		t.Fatalf("Call (preview): %v", err)
	}
	res, ok := resAny.(ApplyPatchResult)
	if !ok {
		t.Fatalf("unexpected result type %T", resAny)
	}
	if !res.Validated || res.Applied {
		t.Fatalf("expected validated preview only, got %+v", res)
	}

	// Now apply.
	args.Apply = true
	raw, _ = json.Marshal(args)
	if _, err := tool.Call(ctx, dir, raw); err != nil {
		t.Fatalf("Call (apply): %v", err)
	}

	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read patched file: %v", err)
	}
	if string(out) != "new\nsame\n" {
		t.Fatalf("unexpected file content: %q", string(out))
	}
}

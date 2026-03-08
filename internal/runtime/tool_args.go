package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// normalizeToolCallArgs supports schema-constrained providers by accepting:
// args = {"json":"{...}"}
// and unwrapping it to the expected args object { ... }.
func normalizeToolCallArgs(raw json.RawMessage) (json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("decode tool args envelope: %w", err)
	}
	encoded, hasEncoded := obj["json"]
	if !hasEncoded {
		return append(json.RawMessage(nil), raw...), nil
	}

	var payload string
	if err := json.Unmarshal(encoded, &payload); err != nil {
		return nil, fmt.Errorf(`tool_call args field "json" must be a string: %w`, err)
	}
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return nil, errors.New(`tool_call args field "json" must not be empty`)
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(payload), &parsed); err != nil {
		if extracted, ok := extractFirstJSONObject(payload); ok {
			if err2 := json.Unmarshal([]byte(extracted), &parsed); err2 == nil {
				rebuilt, err3 := json.Marshal(parsed)
				if err3 == nil {
					return rebuilt, nil
				}
			}
		}
		if salvaged, ok := salvageArgsFromBrokenPayload(payload); ok {
			rebuilt, err2 := json.Marshal(salvaged)
			if err2 == nil {
				return rebuilt, nil
			}
		}
		// If wrapper payload is malformed but wrapper includes additional explicit
		// keys, fall back to those keys instead of hard-failing immediately.
		if len(obj) > 1 {
			delete(obj, "json")
			rebuiltFallback, err2 := json.Marshal(obj)
			if err2 == nil {
				return rebuiltFallback, nil
			}
		}
		if inferredPath := inferStandalonePathPayload(payload); inferredPath != "" {
			rebuilt, err2 := json.Marshal(map[string]any{"path": inferredPath})
			if err2 == nil {
				return rebuilt, nil
			}
		}
		return nil, fmt.Errorf(`tool_call args field "json" must contain a JSON object: %w`, err)
	}
	rebuilt, err := json.Marshal(parsed)
	if err != nil {
		return nil, fmt.Errorf("re-encode normalized tool args: %w", err)
	}
	return rebuilt, nil
}

func extractFirstJSONObject(s string) (string, bool) {
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return "", false
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start : i+1], true
			}
		}
	}
	return "", false
}

func salvageArgsFromBrokenPayload(payload string) (map[string]any, bool) {
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		return nil, false
	}

	out := map[string]any{}
	if v, ok := extractLooseStringField(trimmed, "agent_id"); ok {
		out["agent_id"] = v
	}
	if v, ok := extractLooseStringField(trimmed, "prompt"); ok {
		out["prompt"] = v
	}
	if v, ok := extractLooseStringField(trimmed, "path"); ok {
		out["path"] = v
	}
	if v, ok := extractLooseStringField(trimmed, "content"); ok {
		out["content"] = v
	}
	if v, ok := extractLooseStringField(trimmed, "diff"); ok {
		out["diff"] = v
	}
	if _, exists := out["diff"]; !exists {
		if v, ok := extractLooseStringField(trimmed, "patch"); ok {
			out["diff"] = v
		}
	}
	if _, exists := out["diff"]; !exists {
		if v, ok := extractLooseStringField(trimmed, "unified_diff"); ok {
			out["diff"] = v
		}
	}
	if v, ok := extractLooseBoolField(trimmed, "apply"); ok {
		out["apply"] = v
	}
	if v, ok := extractLooseBoolField(trimmed, "dry_run"); ok {
		out["dry_run"] = v
	}
	if v, ok := extractLooseBoolField(trimmed, "overwrite"); ok {
		out["overwrite"] = v
	}
	if v, ok := extractLooseBoolField(trimmed, "create_dirs"); ok {
		out["create_dirs"] = v
	}

	if len(out) == 0 {
		return nil, false
	}
	// Avoid salvaging path-only payloads from malformed prose since this
	// tends to create accidental files with ambiguous names.
	if len(out) == 1 {
		if _, onlyPath := out["path"]; onlyPath {
			return nil, false
		}
	}
	if p, ok := out["path"].(string); ok {
		p = normalizeCandidatePath(p)
		if p == "" {
			delete(out, "path")
		} else {
			out["path"] = p
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func extractLooseStringField(payload, key string) (string, bool) {
	lower := strings.ToLower(payload)
	needle := strings.ToLower(key)
	searchFrom := 0
	for {
		rel := strings.Index(lower[searchFrom:], needle)
		if rel < 0 {
			return "", false
		}
		idx := searchFrom + rel
		if !isLooseKeyBoundary(lower, idx, len(needle)) {
			searchFrom = idx + len(needle)
			continue
		}

		segment := payload[idx+len(needle):]
		sep := -1
		for i := 0; i < len(segment) && i < 8; i++ {
			switch segment[i] {
			case ':', '=':
				sep = i
				i = len(segment)
			case ' ', '\t', '\r', '\n', '"', '\'':
				// skip
			default:
				sep = -1
				i = len(segment)
			}
		}
		if sep < 0 {
			searchFrom = idx + len(needle)
			continue
		}
		rest := strings.TrimSpace(segment[sep+1:])
		if rest == "" {
			searchFrom = idx + len(needle)
			continue
		}

		if rest[0] == '"' || rest[0] == '\'' {
			quote := rest[0]
			var b strings.Builder
			escaped := false
			for i := 1; i < len(rest); i++ {
				c := rest[i]
				if escaped {
					switch c {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					case 'r':
						b.WriteByte('\r')
					case '\\':
						b.WriteByte('\\')
					case '"':
						b.WriteByte('"')
					case '\'':
						b.WriteByte('\'')
					default:
						b.WriteByte(c)
					}
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
					continue
				}
				if c == quote {
					value := strings.TrimSpace(b.String())
					if value == "" {
						return "", false
					}
					return value, true
				}
				b.WriteByte(c)
			}
			value := strings.TrimSpace(b.String())
			if value == "" {
				return "", false
			}
			return strings.TrimRight(value, ",}"), true
		}

		end := len(rest)
		if cut := strings.IndexAny(rest, ",}\n\r"); cut >= 0 {
			end = cut
		}
		value := strings.TrimSpace(rest[:end])
		value = strings.Trim(value, `"'`)
		if value == "" {
			searchFrom = idx + len(needle)
			continue
		}
		return value, true
	}
}

func isLooseKeyBoundary(s string, idx, keyLen int) bool {
	if idx < 0 || idx+keyLen > len(s) {
		return false
	}
	if idx > 0 {
		prev := s[idx-1]
		if isWordByte(prev) {
			return false
		}
	}
	if idx+keyLen < len(s) {
		next := s[idx+keyLen]
		if isWordByte(next) {
			return false
		}
	}
	return true
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
}

func extractLooseBoolField(payload, key string) (bool, bool) {
	v, ok := extractLooseStringField(payload, key)
	if !ok {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes", "y":
		return true, true
	case "false", "0", "no", "n":
		return false, true
	default:
		return false, false
	}
}

func canonicalizeToolArgs(toolName string, raw json.RawMessage, promptHint, _ string) (json.RawMessage, error) {
	switch toolName {
	case "read_file":
		return canonicalizeReadFileArgs(raw, promptHint)
	case "write_file":
		return canonicalizeWriteFileArgs(raw, promptHint)
	case "apply_patch":
		return canonicalizeApplyPatchArgs(raw)
	case "run_cmd":
		return canonicalizeRunCmdArgs(raw)
	default:
		return raw, nil
	}
}

func canonicalizeReadFileArgs(raw json.RawMessage, promptHint string) (json.RawMessage, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("decode read_file args: %w", err)
	}

	path := firstStringValue(obj, "path", "file_path", "filepath", "file", "target_path", "target", "filename", "relative_path")
	if path == "" {
		if inferred, ok := inferPathFromPrompt(promptHint); ok {
			path = inferred
		}
	}
	if path != "" {
		if normalized := normalizeCandidatePath(path); normalized != "" {
			obj["path"] = normalizeAutopilotSpecPath(normalized)
		}
	}

	delete(obj, "file_path")
	delete(obj, "filepath")
	delete(obj, "file")
	delete(obj, "target_path")
	delete(obj, "target")
	delete(obj, "filename")
	delete(obj, "relative_path")

	rebuilt, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("encode canonical read_file args: %w", err)
	}
	return rebuilt, nil
}

func canonicalizeWriteFileArgs(raw json.RawMessage, promptHint string) (json.RawMessage, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("decode write_file args: %w", err)
	}

	path := firstStringValue(obj, "path", "file_path", "filepath", "file", "target_path", "target", "filename", "output_path")
	if path == "" {
		if inferred, ok := inferPathFromPrompt(promptHint); ok {
			path = inferred
		}
	}
	content, contentFound := firstRawStringValue(obj, "content", "text", "body", "data")
	overwrite, overwriteFound := firstBoolValue(obj, "overwrite", "force", "replace")
	createDirs, createDirsFound := firstBoolValue(obj, "create_dirs", "mkdir", "make_dirs")

	if path != "" {
		if normalized := normalizeCandidatePath(path); normalized != "" {
			obj["path"] = normalizeAutopilotSpecPath(normalized)
		}
	}
	if contentFound {
		obj["content"] = content
	}
	if overwriteFound {
		obj["overwrite"] = overwrite
	}
	if createDirsFound {
		obj["create_dirs"] = createDirs
	}

	delete(obj, "file_path")
	delete(obj, "filepath")
	delete(obj, "file")
	delete(obj, "target_path")
	delete(obj, "target")
	delete(obj, "filename")
	delete(obj, "output_path")
	delete(obj, "text")
	delete(obj, "body")
	delete(obj, "data")
	delete(obj, "force")
	delete(obj, "replace")
	delete(obj, "mkdir")
	delete(obj, "make_dirs")

	rebuilt, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("encode canonical write_file args: %w", err)
	}
	return rebuilt, nil
}

func canonicalizeApplyPatchArgs(raw json.RawMessage) (json.RawMessage, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("decode apply_patch args: %w", err)
	}

	diff, diffFound := firstStringOrLinesValue(
		obj,
		"diff",
		"patch",
		"unified_diff",
		"udiff",
		"unidiff",
		"changes",
		"diff_text",
	)
	apply, applyFound := firstBoolValue(obj, "apply", "commit", "execute", "write")
	dryRun, dryRunFound := firstBoolValue(obj, "dry_run", "dryrun", "preview", "validate_only")

	path := firstStringValue(obj, "path", "file_path", "filepath", "file", "target_path", "target", "filename")
	content, contentFound := firstRawStringValue(obj, "content", "text", "body", "data", "new_content", "replacement")

	if diffFound {
		obj["diff"] = diff
	}
	if applyFound {
		obj["apply"] = apply
	}
	if !applyFound && !dryRunFound {
		// Default apply_patch to apply mode unless explicitly preview-only.
		// Runtime still gates actual write behind patch confirmation.
		obj["apply"] = true
	}
	if dryRunFound {
		obj["dry_run"] = dryRun
	}
	if path != "" {
		if normalized := normalizeCandidatePath(path); normalized != "" {
			obj["path"] = normalizeAutopilotSpecPath(normalized)
		} else {
			delete(obj, "path")
		}
	}
	if contentFound {
		obj["content"] = content
	}

	delete(obj, "patch")
	delete(obj, "unified_diff")
	delete(obj, "udiff")
	delete(obj, "unidiff")
	delete(obj, "changes")
	delete(obj, "diff_text")
	delete(obj, "commit")
	delete(obj, "execute")
	delete(obj, "write")
	delete(obj, "dryrun")
	delete(obj, "preview")
	delete(obj, "validate_only")
	delete(obj, "file_path")
	delete(obj, "filepath")
	delete(obj, "file")
	delete(obj, "target_path")
	delete(obj, "target")
	delete(obj, "filename")
	delete(obj, "text")
	delete(obj, "body")
	delete(obj, "data")
	delete(obj, "new_content")
	delete(obj, "replacement")

	rebuilt, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("encode canonical apply_patch args: %w", err)
	}
	return rebuilt, nil
}

func canonicalizeRunCmdArgs(raw json.RawMessage) (json.RawMessage, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("decode run_cmd args: %w", err)
	}

	command, commandFound := firstCommandValue(obj, "command", "cmd", "shell_command")
	program := firstStringValue(obj, "program", "executable", "bin")
	if !commandFound && program != "" {
		command = []string{program}
		if extraArgs, ok := firstStringSliceValue(obj, "args", "arguments"); ok {
			command = append(command, extraArgs...)
		}
		commandFound = true
	}
	if commandFound {
		obj["command"] = command
	}

	if dir := firstStringValue(obj, "dir", "cwd", "workdir", "work_dir"); dir != "" {
		obj["dir"] = dir
	}
	if timeout, ok := firstIntValue(obj, "timeout_seconds", "timeout", "seconds"); ok && timeout > 0 {
		obj["timeout_seconds"] = timeout
	}

	delete(obj, "cmd")
	delete(obj, "shell_command")
	delete(obj, "program")
	delete(obj, "executable")
	delete(obj, "bin")
	delete(obj, "args")
	delete(obj, "arguments")
	delete(obj, "cwd")
	delete(obj, "workdir")
	delete(obj, "work_dir")
	delete(obj, "timeout")
	delete(obj, "seconds")

	rebuilt, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("encode canonical run_cmd args: %w", err)
	}
	return rebuilt, nil
}

var (
	quotedPathPattern         = regexp.MustCompile(`["'` + "`" + `]([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*\.[A-Za-z][A-Za-z0-9]{0,11})["'` + "`" + `]`)
	unquotedPathPattern       = regexp.MustCompile(`(?:^|[\s(])([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*\.[A-Za-z][A-Za-z0-9]{0,11})(?:$|[\s),.;:])`)
	standalonePathLikePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*\.[A-Za-z][A-Za-z0-9]{0,11}$`)
)

func inferPathFromPrompt(prompt string) (string, bool) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return "", false
	}
	if m := quotedPathPattern.FindStringSubmatch(prompt); len(m) > 1 {
		if p := normalizeCandidatePath(m[1]); p != "" {
			return p, true
		}
	}
	matches := unquotedPathPattern.FindAllStringSubmatch(prompt, -1)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		if p := normalizeCandidatePath(m[1]); p != "" {
			return p, true
		}
	}
	return "", false
}

func normalizeCandidatePath(path string) string {
	path = strings.TrimSpace(path)
	path = strings.Trim(path, `"'`+"`")
	if path == "" {
		return ""
	}
	if strings.Contains(path, "://") || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "~") {
		return ""
	}
	path = strings.Trim(path, ",.;:)")
	if path == "" || strings.Contains(path, `\`) {
		return ""
	}
	return path
}

func inferStandalonePathPayload(payload string) string {
	candidate := strings.TrimSpace(payload)
	if candidate == "" {
		return ""
	}
	if strings.ContainsAny(candidate, "\n\r\t{}[]:") {
		return ""
	}
	if strings.Contains(candidate, " ") {
		return ""
	}
	if !standalonePathLikePattern.MatchString(candidate) {
		return ""
	}
	return normalizeCandidatePath(candidate)
}

func normalizeAutopilotSpecPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return path
	}
	p := filepath.ToSlash(path)
	p = strings.TrimPrefix(p, "./")
	if p == "autopilot" || strings.HasPrefix(p, "autopilot/") {
		return "." + p
	}
	return path
}

func firstStringValue(obj map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := obj[k]
		if !ok {
			continue
		}
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func firstRawStringValue(obj map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		v, ok := obj[k]
		if !ok {
			continue
		}
		if s, ok := v.(string); ok {
			return s, true
		}
	}
	return "", false
}

func firstStringOrLinesValue(obj map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		v, ok := obj[k]
		if !ok {
			continue
		}
		switch t := v.(type) {
		case string:
			return t, true
		case []any:
			lines := make([]string, 0, len(t))
			allStrings := true
			for _, raw := range t {
				s, ok := raw.(string)
				if !ok {
					allStrings = false
					break
				}
				lines = append(lines, s)
			}
			if allStrings {
				return strings.Join(lines, "\n"), true
			}
		}
	}
	return "", false
}

func firstBoolValue(obj map[string]any, keys ...string) (bool, bool) {
	for _, k := range keys {
		v, ok := obj[k]
		if !ok {
			continue
		}
		switch t := v.(type) {
		case bool:
			return t, true
		case string:
			switch strings.ToLower(strings.TrimSpace(t)) {
			case "true", "1", "yes", "y":
				return true, true
			case "false", "0", "no", "n":
				return false, true
			}
		}
	}
	return false, false
}

func firstStringSliceValue(obj map[string]any, keys ...string) ([]string, bool) {
	for _, k := range keys {
		v, ok := obj[k]
		if !ok {
			continue
		}
		switch t := v.(type) {
		case []any:
			out := make([]string, 0, len(t))
			for _, raw := range t {
				s, ok := raw.(string)
				if !ok {
					out = nil
					break
				}
				s = strings.TrimSpace(s)
				if s == "" {
					continue
				}
				out = append(out, s)
			}
			if len(out) > 0 {
				return out, true
			}
		case []string:
			out := make([]string, 0, len(t))
			for _, s := range t {
				s = strings.TrimSpace(s)
				if s == "" {
					continue
				}
				out = append(out, s)
			}
			if len(out) > 0 {
				return out, true
			}
		case string:
			fields := strings.Fields(strings.TrimSpace(t))
			if len(fields) > 0 {
				return fields, true
			}
		}
	}
	return nil, false
}

func firstCommandValue(obj map[string]any, keys ...string) ([]string, bool) {
	if parts, ok := firstStringSliceValue(obj, keys...); ok {
		return parts, true
	}
	return nil, false
}

func firstIntValue(obj map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		v, ok := obj[k]
		if !ok {
			continue
		}
		switch t := v.(type) {
		case float64:
			if t > 0 {
				return int(t), true
			}
		case int:
			if t > 0 {
				return t, true
			}
		case string:
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			n, err := strconv.Atoi(t)
			if err == nil && n > 0 {
				return n, true
			}
		}
	}
	return 0, false
}

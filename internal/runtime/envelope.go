package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// EnvelopeType distinguishes protocol messages agents can emit.
type EnvelopeType string

const (
	EnvelopeTypeFinal      EnvelopeType = "final"
	EnvelopeTypeToolCall   EnvelopeType = "tool_call"
	EnvelopeTypeToolResult EnvelopeType = "tool_result"
)

// FinalEnvelope represents {"type":"final","content":"..."}.
type FinalEnvelope struct {
	Type    EnvelopeType `json:"type"`
	Content string       `json:"content"`
}

// ToolCallEnvelope represents {"type":"tool_call","id":"...","name":"...","args":{...}}.
type ToolCallEnvelope struct {
	Type EnvelopeType     `json:"type"`
	ID   string           `json:"id"`
	Name string           `json:"name"`
	Args *json.RawMessage `json:"args"`
}

// ToolResultEnvelope represents {"type":"tool_result","id":"...","name":"...","result":{...}}.
type ToolResultEnvelope struct {
	Type   EnvelopeType     `json:"type"`
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Result *json.RawMessage `json:"result"`
}

// ParsedEnvelope is a tagged union over supported envelope shapes.
type ParsedEnvelope struct {
	Raw        json.RawMessage
	Final      *FinalEnvelope
	ToolCall   *ToolCallEnvelope
	ToolResult *ToolResultEnvelope
}

// parseEnvelope validates and parses one strict JSON envelope.
func parseEnvelope(data []byte) (*ParsedEnvelope, error) {
	if err := ensureSingleJSONObject(data); err != nil {
		return nil, fmt.Errorf("invalid JSON envelope: %w", err)
	}

	var probe struct {
		Type EnvelopeType `json:"type"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("invalid JSON envelope: %w", err)
	}
	if probe.Type == "" {
		return nil, errors.New("envelope missing type field")
	}

	parsed := &ParsedEnvelope{Raw: append(json.RawMessage(nil), data...)}

	switch probe.Type {
	case EnvelopeTypeFinal:
		var compat modelEnvelopeCompat
		if err := decodeStrict(data, &compat); err != nil {
			return nil, fmt.Errorf("invalid final envelope: %w", err)
		}
		content := strings.TrimSpace(compat.Content)
		if content == "" {
			content = extractFinalContentFallback(data, compat.Args)
		}
		env := FinalEnvelope{
			Type:    EnvelopeTypeFinal,
			Content: content,
		}
		parsed.Final = &env
	case EnvelopeTypeToolCall:
		var compat modelEnvelopeCompat
		if err := decodeStrict(data, &compat); err != nil {
			return nil, fmt.Errorf("invalid tool_call envelope: %w", err)
		}
		env := ToolCallEnvelope{
			Type: EnvelopeTypeToolCall,
			ID:   compat.ID,
			Name: compat.Name,
			Args: compat.Args,
		}
		if env.ID == "" || env.Name == "" || env.Args == nil {
			return nil, errors.New("tool_call envelope missing required fields")
		}
		if !isJSONObject(*env.Args) {
			return nil, errors.New("tool_call args must be a JSON object")
		}
		parsed.ToolCall = &env
	case EnvelopeTypeToolResult:
		var env ToolResultEnvelope
		if err := decodeStrict(data, &env); err != nil {
			return nil, fmt.Errorf("invalid tool_result envelope: %w", err)
		}
		if env.ID == "" || env.Name == "" || env.Result == nil {
			return nil, errors.New("tool_result envelope missing required fields")
		}
		if !isJSONObject(*env.Result) {
			return nil, errors.New("tool_result result must be a JSON object")
		}
		parsed.ToolResult = &env
	default:
		return nil, fmt.Errorf("unknown envelope type %q", probe.Type)
	}

	return parsed, nil
}

// parseEnvelopeWithRecovery attempts strict parsing first, then falls back to
// extracting a single JSON object envelope from noisy model output (for
// example: markdown fences or extra commentary around the envelope).
func parseEnvelopeWithRecovery(data []byte) (*ParsedEnvelope, bool, error) {
	env, err := parseEnvelope(data)
	if err == nil {
		return env, false, nil
	}
	candidate := extractEnvelopeObject(data)
	if len(candidate) == 0 {
		return nil, false, err
	}
	trimmedOriginal := bytes.TrimSpace(data)
	trimmedCandidate := bytes.TrimSpace(candidate)
	if bytes.Equal(trimmedOriginal, trimmedCandidate) {
		return nil, false, err
	}
	recovered, recoverErr := parseEnvelope(trimmedCandidate)
	if recoverErr != nil {
		return nil, false, err
	}
	return recovered, true, nil
}

// modelEnvelopeCompat allows strict decoding when providers require a single
// flat property set across envelope variants.
type modelEnvelopeCompat struct {
	Type    EnvelopeType     `json:"type"`
	Content string           `json:"content"`
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Args    *json.RawMessage `json:"args"`
}

func decodeStrict(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(out); err != nil {
		return err
	}
	if err := ensureDecoderEOF(dec); err != nil {
		return err
	}
	return nil
}

func ensureSingleJSONObject(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var v any
	if err := dec.Decode(&v); err != nil {
		return err
	}
	if err := ensureDecoderEOF(dec); err != nil {
		return err
	}
	if _, ok := v.(map[string]any); !ok {
		return errors.New("envelope must be a JSON object")
	}
	return nil
}

func ensureDecoderEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("extra JSON content is not allowed")
		}
		return err
	}
	return nil
}

func isJSONObject(raw json.RawMessage) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var v any
	if err := dec.Decode(&v); err != nil {
		return false
	}
	if _, ok := v.(map[string]any); !ok {
		return false
	}
	return ensureDecoderEOF(dec) == nil
}

func extractEnvelopeObject(data []byte) []byte {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil
	}
	for start := 0; start < len(trimmed); start++ {
		if trimmed[start] != '{' {
			continue
		}
		end, ok := findJSONObjectEnd(trimmed, start)
		if !ok {
			continue
		}
		candidate := bytes.TrimSpace(trimmed[start:end])
		if len(candidate) == 0 || !bytes.Contains(candidate, []byte(`"type"`)) {
			continue
		}
		return candidate
	}
	return nil
}

func findJSONObjectEnd(data []byte, start int) (int, bool) {
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(data); i++ {
		ch := data[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch ch {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
			if depth < 0 {
				return 0, false
			}
		}
	}
	return 0, false
}

func extractFinalContentFallback(raw []byte, args *json.RawMessage) string {
	if content := extractFinalContentFromRawEnvelope(raw); content != "" {
		return content
	}
	if args == nil {
		return ""
	}
	return extractFinalContentFromArgs(*args)
}

func extractFinalContentFromRawEnvelope(raw []byte) string {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	if content := firstNonBlankMapString(obj, "content", "text", "message", "final"); content != "" {
		return content
	}
	argsObj, _ := obj["args"].(map[string]any)
	return extractFinalContentFromArgsMap(argsObj)
}

func extractFinalContentFromArgs(raw json.RawMessage) string {
	var argsObj map[string]any
	if err := json.Unmarshal(raw, &argsObj); err != nil {
		return ""
	}
	return extractFinalContentFromArgsMap(argsObj)
}

func extractFinalContentFromArgsMap(argsObj map[string]any) string {
	if len(argsObj) == 0 {
		return ""
	}
	if content := firstNonBlankMapString(argsObj, "content", "text", "message", "final"); content != "" {
		return content
	}
	embedded, _ := argsObj["json"].(string)
	embedded = strings.TrimSpace(embedded)
	if embedded == "" {
		return ""
	}
	if strings.HasPrefix(embedded, "{") {
		var nested map[string]any
		if err := json.Unmarshal([]byte(embedded), &nested); err == nil {
			return firstNonBlankMapString(nested, "content", "text", "message", "final")
		}
	}
	return embedded
}

func firstNonBlankMapString(obj map[string]any, keys ...string) string {
	for _, key := range keys {
		value, _ := obj[key].(string)
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

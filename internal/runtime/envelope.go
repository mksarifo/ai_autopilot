package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
		env := FinalEnvelope{
			Type:    EnvelopeTypeFinal,
			Content: compat.Content,
		}
		if env.Content == "" {
			return nil, errors.New("final envelope must contain content")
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

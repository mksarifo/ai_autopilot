package models

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestOpenAIStream_IncludesResponseFormatWhenProvided(t *testing.T) {
	var captured []byte
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(req.Body)
			captured = append([]byte(nil), b...)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("data: [DONE]\n")),
			}, nil
		}),
	}

	client, err := NewOpenAIClient("sk-test", "https://api.openai.com/v1", "gpt-4.1-mini", httpClient)
	if err != nil {
		t.Fatalf("NewOpenAIClient: %v", err)
	}

	stream, err := client.Stream(context.Background(), Request{
		Messages: []Message{{Role: RoleUser, Content: "hello"}},
		ResponseFormat: &ResponseFormat{
			Type: "json_schema",
			JSONSchema: &JSONSchemaSpec{
				Name:   "agent_envelope",
				Strict: true,
				Schema: map[string]any{"type": "object"},
			},
		},
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	for range stream {
	}

	var payload map[string]any
	if err := json.Unmarshal(captured, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	rf, ok := payload["response_format"].(map[string]any)
	if !ok {
		t.Fatalf("expected response_format in payload: %s", string(captured))
	}
	if rf["type"] != "json_schema" {
		t.Fatalf("unexpected response_format.type: %v", rf["type"])
	}
}

func TestOpenRouterStream_ResponseFormatOmittedWhenAbsent(t *testing.T) {
	var captured []byte
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(req.Body)
			captured = append([]byte(nil), b...)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("data: [DONE]\n")),
			}, nil
		}),
	}

	client, err := NewOpenRouterClient("or-test", "https://openrouter.ai/api/v1", "openai/gpt-4.1-mini", httpClient)
	if err != nil {
		t.Fatalf("NewOpenRouterClient: %v", err)
	}

	stream, err := client.Stream(context.Background(), Request{
		Messages: []Message{{Role: RoleUser, Content: "hello"}},
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	for range stream {
	}

	var payload map[string]any
	if err := json.Unmarshal(captured, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if _, ok := payload["response_format"]; ok {
		t.Fatalf("did not expect response_format when Request.ResponseFormat is nil: %s", string(captured))
	}
}

func TestOpenAICompatibleClient_UsesCustomProviderName(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if got := req.Header.Get("Authorization"); got != "Bearer ws-test" {
				t.Fatalf("unexpected authorization header: %q", got)
			}
			if req.URL.Path != "/v1/chat/completions" {
				t.Fatalf("unexpected path: %s", req.URL.Path)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("data: [DONE]\n")),
			}, nil
		}),
	}

	client, err := NewOpenAICompatibleClient("wavespeed", "ws-test", "https://api.wavespeed.ai/v1", "wavespeed-fast", httpClient)
	if err != nil {
		t.Fatalf("NewOpenAICompatibleClient: %v", err)
	}
	if client.Provider() != "wavespeed" {
		t.Fatalf("unexpected provider name: %q", client.Provider())
	}
	stream, err := client.Stream(context.Background(), Request{
		Messages: []Message{{Role: RoleUser, Content: "hello"}},
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	for range stream {
	}
}

func TestOpenAIStream_FallsBackToResponsesForResponsesOnlyModels(t *testing.T) {
	var seenPaths []string
	var responsesPayload []byte
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			seenPaths = append(seenPaths, req.URL.Path)
			switch req.URL.Path {
			case "/v1/chat/completions":
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body: io.NopCloser(strings.NewReader(`{
  "error": {
    "message": "This model is only supported in v1/responses and not in v1/chat/completions.",
    "type": "invalid_request_error",
    "param": "model",
    "code": null
  }
}`)),
				}, nil
			case "/v1/responses":
				b, _ := io.ReadAll(req.Body)
				responsesPayload = append([]byte(nil), b...)
				sse := strings.Join([]string{
					`event: response.output_text.delta`,
					`data: {"type":"response.output_text.delta","delta":"hello "}`,
					"",
					`data: {"type":"response.output_text.delta","delta":"world"}`,
					`data: {"type":"response.completed"}`,
					"",
				}, "\n")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(sse)),
				}, nil
			default:
				t.Fatalf("unexpected path: %s", req.URL.Path)
				return nil, nil
			}
		}),
	}

	client, err := NewOpenAIClient("sk-test", "https://api.openai.com/v1", "gpt-5-mini", httpClient)
	if err != nil {
		t.Fatalf("NewOpenAIClient: %v", err)
	}
	stream, err := client.Stream(context.Background(), Request{
		Messages: []Message{{Role: RoleUser, Content: "hello"}},
		ResponseFormat: &ResponseFormat{
			Type: "json_schema",
			JSONSchema: &JSONSchemaSpec{
				Name:   "agent_envelope",
				Strict: true,
				Schema: map[string]any{"type": "object"},
			},
		},
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	var got strings.Builder
	for ev := range stream {
		if ev.Kind == StreamEventKindContent {
			got.WriteString(ev.Content)
		}
	}
	if got.String() != "hello world" {
		t.Fatalf("unexpected stream content: %q", got.String())
	}
	wantPaths := []string{"/v1/chat/completions", "/v1/responses"}
	if !reflect.DeepEqual(seenPaths, wantPaths) {
		t.Fatalf("unexpected request path sequence: got=%v want=%v", seenPaths, wantPaths)
	}

	var payload map[string]any
	if err := json.Unmarshal(responsesPayload, &payload); err != nil {
		t.Fatalf("unmarshal responses payload: %v", err)
	}
	text, ok := payload["text"].(map[string]any)
	if !ok {
		t.Fatalf("expected text block in responses payload: %s", string(responsesPayload))
	}
	format, ok := text["format"].(map[string]any)
	if !ok {
		t.Fatalf("expected text.format in responses payload: %s", string(responsesPayload))
	}
	if format["type"] != "json_schema" {
		t.Fatalf("unexpected text.format.type: %v", format["type"])
	}
}

func TestOpenAIResponsesFallback_UsesOutputTextForAssistantHistory(t *testing.T) {
	var responsesPayload []byte
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/v1/chat/completions":
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body: io.NopCloser(strings.NewReader(`{
  "error": {
    "message": "This model is only supported in v1/responses and not in v1/chat/completions.",
    "type": "invalid_request_error"
  }
}`)),
				}, nil
			case "/v1/responses":
				b, _ := io.ReadAll(req.Body)
				responsesPayload = append([]byte(nil), b...)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("data: {\"type\":\"response.completed\"}\n\n")),
				}, nil
			default:
				t.Fatalf("unexpected path: %s", req.URL.Path)
				return nil, nil
			}
		}),
	}

	client, err := NewOpenAIClient("sk-test", "https://api.openai.com/v1", "gpt-5-mini", httpClient)
	if err != nil {
		t.Fatalf("NewOpenAIClient: %v", err)
	}
	stream, err := client.Stream(context.Background(), Request{
		Messages: []Message{
			{Role: RoleSystem, Content: "You are a coding assistant."},
			{Role: RoleUser, Content: "Build a todo app."},
			{Role: RoleAssistant, Content: "Sure, what stack should we use?"},
			{Role: RoleUser, Content: "Use Svelte."},
		},
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	for range stream {
	}

	var payload map[string]any
	if err := json.Unmarshal(responsesPayload, &payload); err != nil {
		t.Fatalf("unmarshal responses payload: %v", err)
	}
	input, ok := payload["input"].([]any)
	if !ok || len(input) != 4 {
		t.Fatalf("expected 4 input items in responses payload: %s", string(responsesPayload))
	}

	assertPartType := func(idx int, wantRole, wantType string) {
		t.Helper()
		item, ok := input[idx].(map[string]any)
		if !ok {
			t.Fatalf("input[%d] must be an object", idx)
		}
		if gotRole, _ := item["role"].(string); gotRole != wantRole {
			t.Fatalf("input[%d] unexpected role: got=%q want=%q", idx, gotRole, wantRole)
		}
		content, ok := item["content"].([]any)
		if !ok || len(content) == 0 {
			t.Fatalf("input[%d].content must be a non-empty array", idx)
		}
		part, ok := content[0].(map[string]any)
		if !ok {
			t.Fatalf("input[%d].content[0] must be an object", idx)
		}
		if gotType, _ := part["type"].(string); gotType != wantType {
			t.Fatalf("input[%d].content[0].type unexpected: got=%q want=%q payload=%s", idx, gotType, wantType, string(responsesPayload))
		}
	}

	assertPartType(0, "system", "input_text")
	assertPartType(1, "user", "input_text")
	assertPartType(2, "assistant", "output_text")
	assertPartType(3, "user", "input_text")
}

func TestIsOpenAIResponsesOnlyModelError(t *testing.T) {
	err := isOpenAIResponsesOnlyModelError(
		assertErr("openai returned 404: {\"error\":{\"message\":\"This model is only supported in v1/responses and not in v1/chat/completions.\"}}"),
	)
	if !err {
		t.Fatalf("expected responses-only model error to be detected")
	}
	if isOpenAIResponsesOnlyModelError(assertErr("openai returned 404: {\"error\":{\"message\":\"not found\"}}")) {
		t.Fatalf("did not expect generic 404 to trigger responses fallback")
	}
}

func assertErr(msg string) error {
	return &testError{msg: msg}
}

type testError struct {
	msg string
}

func (e *testError) Error() string { return e.msg }

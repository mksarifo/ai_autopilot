package models

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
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

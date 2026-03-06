package models

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGeminiClient_Stream_Basic(t *testing.T) {
	var (
		capturedPath  string
		capturedQuery string
		capturedBody  []byte
	)
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			capturedPath = req.URL.Path
			capturedQuery = req.URL.RawQuery
			body, _ := io.ReadAll(req.Body)
			capturedBody = append([]byte(nil), body...)
			sse := strings.Join([]string{
				`data: {"candidates":[{"content":{"parts":[{"text":"Hello"}]}}]}`,
				`data: {"candidates":[{"content":{"parts":[{"text":" world"}]},"finishReason":"STOP"}]}`,
			}, "\n") + "\n"
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		}),
	}

	client, err := NewGeminiClient("AIza-test", "https://generativelanguage.googleapis.com/v1beta", "gemini-2.0-flash", httpClient)
	if err != nil {
		t.Fatalf("NewGeminiClient: %v", err)
	}
	stream, err := client.Stream(context.Background(), Request{
		Messages: []Message{
			{Role: RoleSystem, Content: "You are strict"},
			{Role: RoleUser, Content: "Say hello"},
		},
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	var got string
	var sawDone bool
	for ev := range stream {
		switch ev.Kind {
		case StreamEventKindContent:
			got += ev.Content
		case StreamEventKindDone:
			sawDone = true
		}
	}
	if got != "Hello world" {
		t.Fatalf("unexpected stream content: %q", got)
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
	if capturedPath != "/v1beta/models/gemini-2.0-flash:streamGenerateContent" {
		t.Fatalf("unexpected request path: %q", capturedPath)
	}
	if !strings.Contains(capturedQuery, "alt=sse") || !strings.Contains(capturedQuery, "key=AIza-test") {
		t.Fatalf("unexpected query string: %q", capturedQuery)
	}

	var payload map[string]any
	if err := json.Unmarshal(capturedBody, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if _, ok := payload["system_instruction"]; !ok {
		t.Fatalf("expected system_instruction in payload: %s", string(capturedBody))
	}
}

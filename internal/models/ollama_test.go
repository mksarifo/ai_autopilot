package models

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestOllamaClient_Stream_Basic(t *testing.T) {
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/api/chat" {
				t.Fatalf("unexpected path: %s", req.URL.Path)
			}
			body := strings.Join([]string{
				`{"message":{"role":"assistant","content":"Hello"},"done":false}`,
				`{"message":{"role":"assistant","content":" world"},"done":false}`,
				`{"message":{"role":"assistant","content":""},"done":true}`,
			}, "\n") + "\n"
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}

	ollama, err := NewOllamaClient("http://ollama.local", "test-model", client)
	if err != nil {
		t.Fatalf("NewOllamaClient: %v", err)
	}

	ctx, cancel := TimeoutContext(context.Background(), 3*time.Second)
	defer cancel()

	events, err := ollama.Stream(ctx, Request{Messages: []Message{{Role: RoleUser, Content: "Say hello"}}})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	var got string
	var sawDone bool
	for ev := range events {
		switch ev.Kind {
		case StreamEventKindContent:
			got += ev.Content
		case StreamEventKindDone:
			sawDone = true
		}
	}

	if got != "Hello world" {
		t.Fatalf("unexpected content: %q", got)
	}
	if !sawDone {
		t.Fatalf("expected done event")
	}
}

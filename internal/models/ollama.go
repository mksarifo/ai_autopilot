package models

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"autopilot/internal/safeio"
)

// OllamaClient is a Client implementation for a local Ollama server.
type OllamaClient struct {
	baseURL    *url.URL
	model      string
	httpClient *http.Client
}

// NewOllamaClient constructs a new OllamaClient.
func NewOllamaClient(rawURL, model string, httpClient *http.Client) (*OllamaClient, error) {
	if rawURL == "" {
		rawURL = "http://127.0.0.1:11434"
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse ollama base url: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid ollama base url %q", rawURL)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 0}
	}
	return &OllamaClient{baseURL: u, model: model, httpClient: httpClient}, nil
}

// Provider implements Client.
func (c *OllamaClient) Provider() string { return "ollama" }

type ollamaChatRequest struct {
	Model  string          `json:"model"`
	Stream bool            `json:"stream"`
	Msgs   []ollamaMessage `json:"messages"`
}

type ollamaMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ollamaChatResponse struct {
	Message ollamaMessage   `json:"message"`
	Done    bool            `json:"done"`
	Error   json.RawMessage `json:"error,omitempty"`
}

// Stream implements Client.Stream using Ollama's /api/chat streaming interface.
func (c *OllamaClient) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	model := firstNonEmpty(req.Model, c.model)
	if model == "" {
		return nil, fmt.Errorf("ollama model must not be empty")
	}

	payload := ollamaChatRequest{Model: model, Stream: true, Msgs: make([]ollamaMessage, 0, len(req.Messages))}
	for _, m := range req.Messages {
		payload.Msgs = append(payload.Msgs, ollamaMessage{Role: string(m.Role), Content: m.Content})
	}

	body, err := json.Marshal(&payload)
	if err != nil {
		return nil, fmt.Errorf("marshal ollama request: %w", err)
	}

	u := *c.baseURL
	u.Path = joinURLPath(c.baseURL.Path, "/api/chat")

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create ollama request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("ollama request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer safeio.Close(resp.Body)
		msg := safeio.ReadAllLimitBestEffort(resp.Body, 16*1024)
		return nil, fmt.Errorf("ollama returned %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	events := make(chan StreamEvent)
	go func() {
		defer close(events)
		defer safeio.Close(resp.Body)

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
		for scanner.Scan() {
			select {
			case <-ctx.Done():
				return
			default:
			}
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			var chunk ollamaChatResponse
			if err := json.Unmarshal(line, &chunk); err != nil {
				continue
			}
			if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
				return
			}
			if chunk.Message.Content != "" {
				events <- StreamEvent{Kind: StreamEventKindContent, Content: chunk.Message.Content}
			}
			if chunk.Done {
				events <- StreamEvent{Kind: StreamEventKindDone}
				return
			}
		}
	}()

	return events, nil
}

// TimeoutContext returns a context with timeout if duration > 0.
func TimeoutContext(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, d)
}

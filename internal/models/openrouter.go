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

	"autopilot/internal/safeio"
)

// OpenRouterClient is a Client implementation for OpenRouter's chat completion API.
type OpenRouterClient struct {
	baseURL    *url.URL
	apiKey     string
	model      string
	httpClient *http.Client
}

// NewOpenRouterClient constructs a new OpenRouterClient.
// baseURL may be empty to use the default https://openrouter.ai/api/v1.
func NewOpenRouterClient(apiKey, baseURL, model string, httpClient *http.Client) (*OpenRouterClient, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("openrouter api key must not be empty")
	}
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse openrouter base url: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid openrouter base url %q", baseURL)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 0}
	}
	if model == "" {
		model = "openai/gpt-4.1-mini"
	}
	return &OpenRouterClient{baseURL: u, apiKey: apiKey, model: model, httpClient: httpClient}, nil
}

// Provider implements Client.
func (c *OpenRouterClient) Provider() string { return "openrouter" }

// Stream implements Client.Stream using OpenRouter's streaming chat completions.
func (c *OpenRouterClient) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	messages := make([]openAIChatMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		messages = append(messages, openAIChatMessage{Role: string(m.Role), Content: m.Content})
	}

	payload := openAIChatRequest{
		Model:          firstNonEmpty(req.Model, c.model),
		Messages:       messages,
		Temperature:    req.Temperature,
		MaxTokens:      req.MaxTokens,
		Stream:         true,
		ResponseFormat: req.ResponseFormat,
	}
	body, err := json.Marshal(&payload)
	if err != nil {
		return nil, fmt.Errorf("marshal openrouter request: %w", err)
	}

	u := *c.baseURL
	u.Path = joinURLPath(c.baseURL.Path, "/chat/completions")

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create openrouter request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openrouter request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer safeio.Close(resp.Body)
		msg := safeio.ReadAllLimitBestEffort(resp.Body, 16*1024)
		return nil, fmt.Errorf("openrouter returned %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	events := make(chan StreamEvent)
	go func() {
		defer close(events)
		defer safeio.Close(resp.Body)

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			if bytes.HasPrefix(line, []byte("data:")) {
				line = bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			}
			if bytes.Equal(line, []byte("[DONE]")) {
				events <- StreamEvent{Kind: StreamEventKindDone}
				return
			}
			var chunk openAIStreamChunk
			if err := json.Unmarshal(line, &chunk); err != nil {
				continue
			}
			for _, ch := range chunk.Choices {
				if ch.Delta.Content != "" {
					events <- StreamEvent{Kind: StreamEventKindContent, Content: ch.Delta.Content}
				}
			}
		}
	}()

	return events, nil
}

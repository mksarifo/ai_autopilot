package models

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// OpenAIClient is a Client implementation for OpenAI's chat completion API.
type OpenAIClient struct {
	provider   string
	baseURL    *url.URL
	apiKey     string
	model      string
	httpClient *http.Client
}

// NewOpenAIClient constructs a new OpenAIClient.
// baseURL may be empty to use the default https://api.openai.com/v1.
func NewOpenAIClient(apiKey, baseURL, model string, httpClient *http.Client) (*OpenAIClient, error) {
	return NewOpenAICompatibleClient("openai", apiKey, baseURL, model, httpClient)
}

// NewOpenAICompatibleClient constructs a client for providers that expose an
// OpenAI-compatible /chat/completions API.
func NewOpenAICompatibleClient(provider, apiKey, baseURL, model string, httpClient *http.Client) (*OpenAIClient, error) {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		provider = "openai"
	}
	if apiKey == "" {
		return nil, fmt.Errorf("%s api key must not be empty", provider)
	}
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse %s base url: %w", provider, err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid %s base url %q", provider, baseURL)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 0}
	}
	if model == "" {
		model = "gpt-4.1-mini"
	}
	return &OpenAIClient{
		provider:   provider,
		baseURL:    u,
		apiKey:     apiKey,
		model:      model,
		httpClient: httpClient,
	}, nil
}

// Provider implements Client.
func (c *OpenAIClient) Provider() string { return c.provider }

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIChatRequest struct {
	Model          string              `json:"model"`
	Messages       []openAIChatMessage `json:"messages"`
	Temperature    float32             `json:"temperature,omitempty"`
	MaxTokens      int                 `json:"max_tokens,omitempty"`
	Stream         bool                `json:"stream"`
	ResponseFormat *ResponseFormat     `json:"response_format,omitempty"`
}

type openAIStreamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
}

// Stream implements Client.Stream using OpenAI's streaming chat completions.
func (c *OpenAIClient) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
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
		return nil, fmt.Errorf("marshal %s request: %w", c.provider, err)
	}

	u := *c.baseURL
	u.Path = joinURLPath(c.baseURL.Path, "/chat/completions")

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create %s request: %w", c.provider, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%s request: %w", c.provider, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		return nil, fmt.Errorf("%s returned %d: %s", c.provider, resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	events := make(chan StreamEvent)
	go func() {
		defer close(events)
		defer resp.Body.Close()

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

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

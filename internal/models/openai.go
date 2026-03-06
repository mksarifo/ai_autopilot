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

type openAIResponsesInputPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type openAIResponsesInputItem struct {
	Role    string                     `json:"role"`
	Content []openAIResponsesInputPart `json:"content"`
}

type openAIResponsesTextFormat struct {
	Type   string         `json:"type"`
	Name   string         `json:"name,omitempty"`
	Schema map[string]any `json:"schema,omitempty"`
	Strict bool           `json:"strict,omitempty"`
}

type openAIResponsesTextConfig struct {
	Format *openAIResponsesTextFormat `json:"format,omitempty"`
}

type openAIResponsesRequest struct {
	Model           string                     `json:"model"`
	Input           []openAIResponsesInputItem `json:"input"`
	Temperature     float32                    `json:"temperature,omitempty"`
	MaxOutputTokens int                        `json:"max_output_tokens,omitempty"`
	Stream          bool                       `json:"stream"`
	Text            *openAIResponsesTextConfig `json:"text,omitempty"`
}

// Stream implements Client.Stream using OpenAI's streaming chat completions.
func (c *OpenAIClient) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	stream, err := c.streamChatCompletions(ctx, req)
	if err == nil {
		return stream, nil
	}
	if !isOpenAIResponsesOnlyModelError(err) {
		return nil, err
	}

	// Some newer OpenAI models reject /chat/completions and require /responses.
	fallbackStream, fallbackErr := c.streamResponses(ctx, req)
	if fallbackErr != nil {
		return nil, fmt.Errorf("%v; responses fallback failed: %w", err, fallbackErr)
	}
	return fallbackStream, nil
}

func (c *OpenAIClient) streamChatCompletions(ctx context.Context, req Request) (<-chan StreamEvent, error) {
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

	resp, err := c.postJSON(ctx, "/chat/completions", body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.httpStatusError(resp)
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

func (c *OpenAIClient) streamResponses(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	input := make([]openAIResponsesInputItem, 0, len(req.Messages))
	for _, m := range req.Messages {
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		input = append(input, openAIResponsesInputItem{
			Role: string(m.Role),
			Content: []openAIResponsesInputPart{
				{Type: "input_text", Text: content},
			},
		})
	}
	if len(input) == 0 {
		return nil, fmt.Errorf("%s request has no non-empty messages", c.provider)
	}

	payload := openAIResponsesRequest{
		Model:           firstNonEmpty(req.Model, c.model),
		Input:           input,
		Temperature:     req.Temperature,
		MaxOutputTokens: req.MaxTokens,
		Stream:          true,
	}
	if req.ResponseFormat != nil && strings.EqualFold(strings.TrimSpace(req.ResponseFormat.Type), "json_schema") && req.ResponseFormat.JSONSchema != nil {
		payload.Text = &openAIResponsesTextConfig{
			Format: &openAIResponsesTextFormat{
				Type:   "json_schema",
				Name:   req.ResponseFormat.JSONSchema.Name,
				Schema: req.ResponseFormat.JSONSchema.Schema,
				Strict: req.ResponseFormat.JSONSchema.Strict,
			},
		}
	}

	body, err := json.Marshal(&payload)
	if err != nil {
		return nil, fmt.Errorf("marshal %s responses request: %w", c.provider, err)
	}

	resp, err := c.postJSON(ctx, "/responses", body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.httpStatusError(resp)
	}

	events := make(chan StreamEvent)
	go func() {
		defer close(events)
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		doneSent := false
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			if bytes.HasPrefix(line, []byte("event:")) {
				// Event name is optional for our parser.
				continue
			}
			if bytes.HasPrefix(line, []byte("data:")) {
				line = bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			}
			if len(line) == 0 {
				continue
			}
			if bytes.Equal(line, []byte("[DONE]")) {
				events <- StreamEvent{Kind: StreamEventKindDone}
				doneSent = true
				return
			}

			deltas, completed := parseResponsesEvent(line)
			for _, delta := range deltas {
				if strings.TrimSpace(delta) == "" {
					continue
				}
				events <- StreamEvent{Kind: StreamEventKindContent, Content: delta}
			}
			if completed {
				events <- StreamEvent{Kind: StreamEventKindDone}
				doneSent = true
				return
			}
		}

		if !doneSent {
			events <- StreamEvent{Kind: StreamEventKindDone}
		}
	}()

	return events, nil
}

func (c *OpenAIClient) postJSON(ctx context.Context, path string, body []byte) (*http.Response, error) {
	u := *c.baseURL
	u.Path = joinURLPath(c.baseURL.Path, path)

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
	return resp, nil
}

func (c *OpenAIClient) httpStatusError(resp *http.Response) error {
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	return fmt.Errorf("%s returned %d: %s", c.provider, resp.StatusCode, strings.TrimSpace(string(msg)))
}

func isOpenAIResponsesOnlyModelError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(msg, "returned 404") &&
		strings.Contains(msg, "only supported in v1/responses") &&
		strings.Contains(msg, "not in v1/chat/completions")
}

func parseResponsesEvent(line []byte) ([]string, bool) {
	var obj map[string]any
	if err := json.Unmarshal(line, &obj); err != nil {
		return nil, false
	}

	eventType, _ := obj["type"].(string)
	eventType = strings.ToLower(strings.TrimSpace(eventType))
	if strings.Contains(eventType, "response.completed") || strings.Contains(eventType, "response.failed") {
		return nil, true
	}

	texts := make([]string, 0, 3)
	if delta, ok := obj["delta"].(string); ok && strings.TrimSpace(delta) != "" {
		texts = append(texts, delta)
		return texts, false
	}
	if outputText, ok := obj["output_text"].(string); ok && strings.TrimSpace(outputText) != "" {
		texts = append(texts, outputText)
		return texts, false
	}

	// Fallback extraction for nested output blocks.
	output, _ := obj["output"].([]any)
	for _, itemRaw := range output {
		item, ok := itemRaw.(map[string]any)
		if !ok {
			continue
		}
		content, _ := item["content"].([]any)
		for _, partRaw := range content {
			part, ok := partRaw.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := part["text"].(string); ok && strings.TrimSpace(text) != "" {
				texts = append(texts, text)
				continue
			}
			if text, ok := part["delta"].(string); ok && strings.TrimSpace(text) != "" {
				texts = append(texts, text)
				continue
			}
		}
	}
	return texts, false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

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

// GeminiClient is a Client implementation for Google's Gemini Generative Language API.
type GeminiClient struct {
	baseURL    *url.URL
	apiKey     string
	model      string
	httpClient *http.Client
}

// NewGeminiClient constructs a new Gemini client.
// baseURL may be empty to use https://generativelanguage.googleapis.com/v1beta.
func NewGeminiClient(apiKey, baseURL, model string, httpClient *http.Client) (*GeminiClient, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("gemini api key must not be empty")
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://generativelanguage.googleapis.com/v1beta"
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse gemini base url: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid gemini base url %q", baseURL)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 0}
	}
	if strings.TrimSpace(model) == "" {
		model = "gemini-2.0-flash"
	}
	return &GeminiClient{
		baseURL:    u,
		apiKey:     apiKey,
		model:      model,
		httpClient: httpClient,
	}, nil
}

// Provider implements Client.
func (c *GeminiClient) Provider() string { return "gemini" }

type geminiPart struct {
	Text string `json:"text,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts,omitempty"`
}

type geminiSystemInstruction struct {
	Parts []geminiPart `json:"parts,omitempty"`
}

type geminiGenerationConfig struct {
	Temperature     *float32 `json:"temperature,omitempty"`
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
}

type geminiGenerateRequest struct {
	Contents          []geminiContent          `json:"contents,omitempty"`
	SystemInstruction *geminiSystemInstruction `json:"system_instruction,omitempty"`
	GenerationConfig  *geminiGenerationConfig  `json:"generation_config,omitempty"`
}

type geminiStreamChunk struct {
	Candidates []struct {
		Content struct {
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
}

// Stream implements Client.Stream using Gemini streamGenerateContent SSE.
func (c *GeminiClient) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	model := strings.TrimSpace(firstNonEmpty(req.Model, c.model))
	model = strings.TrimPrefix(model, "models/")
	if model == "" {
		return nil, fmt.Errorf("gemini model must not be empty")
	}

	payload := geminiGenerateRequest{}
	systemTexts := make([]string, 0, 2)
	for _, msg := range req.Messages {
		content := strings.TrimSpace(msg.Content)
		if content == "" {
			continue
		}
		switch msg.Role {
		case RoleSystem:
			systemTexts = append(systemTexts, content)
		case RoleAssistant:
			payload.Contents = append(payload.Contents, geminiContent{
				Role:  "model",
				Parts: []geminiPart{{Text: content}},
			})
		default:
			payload.Contents = append(payload.Contents, geminiContent{
				Role:  "user",
				Parts: []geminiPart{{Text: content}},
			})
		}
	}
	if len(systemTexts) > 0 {
		payload.SystemInstruction = &geminiSystemInstruction{
			Parts: []geminiPart{{Text: strings.Join(systemTexts, "\n\n")}},
		}
	}
	if req.Temperature > 0 || req.MaxTokens > 0 {
		cfg := &geminiGenerationConfig{}
		if req.Temperature > 0 {
			temperature := req.Temperature
			cfg.Temperature = &temperature
		}
		if req.MaxTokens > 0 {
			cfg.MaxOutputTokens = req.MaxTokens
		}
		payload.GenerationConfig = cfg
	}
	if len(payload.Contents) == 0 {
		return nil, fmt.Errorf("gemini request has no user/assistant messages")
	}

	body, err := json.Marshal(&payload)
	if err != nil {
		return nil, fmt.Errorf("marshal gemini request: %w", err)
	}

	u := *c.baseURL
	u.Path = joinURLPath(c.baseURL.Path, "/models/"+model+":streamGenerateContent")
	q := u.Query()
	q.Set("alt", "sse")
	q.Set("key", c.apiKey)
	u.RawQuery = q.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create gemini request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("gemini request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer safeio.Close(resp.Body)
		msg := safeio.ReadAllLimitBestEffort(resp.Body, 16*1024)
		return nil, fmt.Errorf("gemini returned %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	events := make(chan StreamEvent)
	go func() {
		defer close(events)
		defer safeio.Close(resp.Body)

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		doneSent := false
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 || !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			line = bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			if len(line) == 0 {
				continue
			}
			if bytes.Equal(line, []byte("[DONE]")) {
				events <- StreamEvent{Kind: StreamEventKindDone}
				doneSent = true
				return
			}

			var chunk geminiStreamChunk
			if err := json.Unmarshal(line, &chunk); err != nil {
				continue
			}
			for _, cand := range chunk.Candidates {
				for _, part := range cand.Content.Parts {
					if strings.TrimSpace(part.Text) == "" {
						continue
					}
					events <- StreamEvent{Kind: StreamEventKindContent, Content: part.Text}
				}
			}
		}

		if !doneSent {
			events <- StreamEvent{Kind: StreamEventKindDone}
		}
	}()

	return events, nil
}

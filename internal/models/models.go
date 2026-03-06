package models

import (
	"context"
	"time"
)

// Package models provides model client abstractions over different providers.

// Role represents the role of a message in a chat-style request.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is a single chat message in a model request.
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

// Request is a provider-agnostic request payload for generating a streamed response.
type Request struct {
	Model             string          `json:"model"`
	Messages          []Message       `json:"messages"`
	Temperature       float32         `json:"temperature"`
	MaxTokens         int             `json:"max_tokens"`
	FirstTokenTimeout time.Duration   `json:"-"`
	ResponseFormat    *ResponseFormat `json:"response_format,omitempty"`
}

// ResponseFormat describes provider-side structured output constraints.
type ResponseFormat struct {
	Type       string          `json:"type"`
	JSONSchema *JSONSchemaSpec `json:"json_schema,omitempty"`
}

// JSONSchemaSpec is the JSON schema options used by providers that support
// response format enforcement.
type JSONSchemaSpec struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema map[string]any `json:"schema"`
}

// StreamEventKind distinguishes the type of streaming event.
type StreamEventKind string

const (
	// StreamEventKindContent indicates a content delta suitable for streaming to the TUI.
	StreamEventKindContent StreamEventKind = "content"
	// StreamEventKindDone indicates that the stream has finished successfully.
	StreamEventKindDone StreamEventKind = "done"
)

// StreamEvent is emitted incrementally by model clients as content is generated.
type StreamEvent struct {
	Kind    StreamEventKind `json:"kind"`
	Content string          `json:"content,omitempty"`
}

// StreamSelection is returned by router.Stream and includes the selected target.
type StreamSelection struct {
	Provider string
	Model    string
	Events   <-chan StreamEvent
}

// Client is the common interface that all model providers implement.
type Client interface {
	// Provider returns the provider identifier (e.g. "ollama", "openai").
	Provider() string
	// Stream starts a streaming generation request.
	Stream(ctx context.Context, req Request) (<-chan StreamEvent, error)
}

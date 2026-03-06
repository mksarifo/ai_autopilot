package models

import (
	"context"
	"fmt"
	"strings"
	"time"

	"autopilot/internal/agents"
)

// Router implements fallback routing across multiple model providers.
// It tries targets in order; the first client whose Stream call succeeds is used.
type Router struct {
	clients map[string]Client
}

const defaultTargetTemperature float32 = 0.2

// NewRouter constructs an empty Router. Clients can be added with AddClient.
func NewRouter() *Router {
	return &Router{clients: make(map[string]Client)}
}

// AddClient registers a client with the router, keyed by its Provider.
func (r *Router) AddClient(c Client) {
	if c == nil {
		return
	}
	if r.clients == nil {
		r.clients = make(map[string]Client)
	}
	r.clients[c.Provider()] = c
}

// Stream selects a provider/model combination from the given chain and
// delegates streaming to the corresponding Client. Targets are tried in order.
// A target is considered successful only when content arrives from the stream.
// Failure occurs only if all providers fail or none are registered.
func (r *Router) Stream(ctx context.Context, chain []agents.ModelTarget, req Request) (StreamSelection, error) {
	if len(chain) == 0 {
		return StreamSelection{}, fmt.Errorf("no model targets configured")
	}
	failures := make([]string, 0, len(chain))

	for _, target := range chain {
		provider := strings.TrimSpace(target.Provider)
		model := strings.TrimSpace(target.Model)
		if provider == "" || model == "" {
			failures = append(failures, fmt.Sprintf("invalid target provider=%q model=%q", provider, model))
			continue
		}

		client, ok := r.clients[provider]
		if !ok {
			failures = append(failures, fmt.Sprintf("provider %q unavailable", provider))
			continue
		}

		rreq := req
		rreq.Model = model
		rreq.Temperature = resolveTargetTemperature(target, req.Temperature)
		attemptCtx, attemptCancel := context.WithCancel(ctx)
		stream, err := client.Stream(attemptCtx, rreq)
		if err != nil {
			attemptCancel()
			failures = append(failures, fmt.Sprintf("%s/%s: %v", provider, model, err))
			continue
		}
		if stream == nil {
			attemptCancel()
			failures = append(failures, fmt.Sprintf("%s/%s: stream is nil", provider, model))
			continue
		}

		buffered, err := waitForFirstContent(attemptCtx, stream, req.FirstTokenTimeout)
		if err != nil {
			attemptCancel()
			failures = append(failures, fmt.Sprintf("%s/%s: %v", provider, model, err))
			continue
		}

		return StreamSelection{
			Provider: provider,
			Model:    model,
			Events:   buffered,
		}, nil
	}

	if len(failures) == 0 {
		return StreamSelection{}, fmt.Errorf("no matching clients for configured model targets")
	}
	return StreamSelection{}, fmt.Errorf("all model targets failed: %s", strings.Join(failures, "; "))
}

func resolveTargetTemperature(target agents.ModelTarget, fallback float32) float32 {
	if target.Temperature != nil {
		if t := *target.Temperature; t > 0 {
			return t
		}
	}
	if fallback > 0 {
		return fallback
	}
	return defaultTargetTemperature
}

func waitForFirstContent(ctx context.Context, stream <-chan StreamEvent, timeout time.Duration) (<-chan StreamEvent, error) {
	var (
		timer <-chan time.Time
		stop  func() bool
	)
	if timeout > 0 {
		t := time.NewTimer(timeout)
		timer = t.C
		stop = t.Stop
	} else {
		stop = func() bool { return true }
	}
	defer stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer:
			return nil, fmt.Errorf("first token timeout after %s", timeout)
		case ev, ok := <-stream:
			if !ok {
				return nil, fmt.Errorf("stream closed before first content")
			}
			if ev.Kind == StreamEventKindDone && strings.TrimSpace(ev.Content) == "" {
				return nil, fmt.Errorf("stream ended without content")
			}
			if ev.Kind != StreamEventKindContent || strings.TrimSpace(ev.Content) == "" {
				continue
			}
			out := make(chan StreamEvent, 1)
			out <- ev
			go func() {
				defer close(out)
				for e := range stream {
					out <- e
				}
			}()
			return out, nil
		}
	}
}

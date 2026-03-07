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

	for idx, target := range chain {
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

		targetsRemaining := len(chain) - idx
		startTimeout := computeStreamStartTimeout(ctx, req.FirstTokenTimeout, targetsRemaining)
		attemptCtx, attemptCancel := context.WithCancel(ctx)
		stream, err := callStreamWithStartTimeout(attemptCtx, client, rreq, startTimeout)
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
			Events:   forwardStreamWithCancel(buffered, attemptCancel),
		}, nil
	}

	if len(failures) == 0 {
		return StreamSelection{}, fmt.Errorf("no matching clients for configured model targets")
	}
	return StreamSelection{}, fmt.Errorf("all model targets failed: %s", strings.Join(failures, "; "))
}

func forwardStreamWithCancel(stream <-chan StreamEvent, cancel context.CancelFunc) <-chan StreamEvent {
	if cancel == nil {
		return stream
	}
	out := make(chan StreamEvent, 1)
	go func() {
		defer close(out)
		defer cancel()
		for ev := range stream {
			out <- ev
		}
	}()
	return out
}

const (
	defaultStreamStartTimeout = 4 * time.Second
	minStreamStartTimeout     = 100 * time.Millisecond
)

type streamCallResult struct {
	stream <-chan StreamEvent
	err    error
}

func callStreamWithStartTimeout(ctx context.Context, client Client, req Request, timeout time.Duration) (<-chan StreamEvent, error) {
	results := make(chan streamCallResult, 1)
	go func() {
		stream, err := client.Stream(ctx, req)
		results <- streamCallResult{stream: stream, err: err}
	}()

	if timeout <= 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case res := <-results:
			return res.stream, res.err
		}
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-results:
		return res.stream, res.err
	case <-timer.C:
		return nil, fmt.Errorf("stream start timeout after %s", timeout)
	}
}

func computeStreamStartTimeout(ctx context.Context, firstTokenTimeout time.Duration, targetsRemaining int) time.Duration {
	base := firstTokenTimeout
	if base <= 0 {
		base = defaultStreamStartTimeout
	}
	if base < minStreamStartTimeout {
		base = minStreamStartTimeout
	}
	if targetsRemaining <= 1 {
		if deadline, ok := ctx.Deadline(); ok {
			remaining := time.Until(deadline)
			if remaining > 0 {
				return remaining
			}
			return 0
		}
		return base
	}

	budget := base
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0
		}
		share := remaining / time.Duration(targetsRemaining)
		if share > 0 && share < budget {
			budget = share
		}
		if budget < minStreamStartTimeout {
			if remaining < minStreamStartTimeout {
				budget = remaining
			} else {
				budget = minStreamStartTimeout
			}
		}
		if budget > remaining {
			budget = remaining
		}
	}
	return budget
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

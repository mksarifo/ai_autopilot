package models

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"autopilot/internal/agents"
)

type fakeClient struct {
	provider string
	events   []StreamEvent
	err      error
	streamFn func(ctx context.Context, req Request) (<-chan StreamEvent, error)
}

func (f *fakeClient) Provider() string { return f.provider }

func (f *fakeClient) Stream(ctx context.Context, req Request) (<-chan StreamEvent, error) {
	if f.streamFn != nil {
		return f.streamFn(ctx, req)
	}
	if f.err != nil {
		return nil, f.err
	}
	ch := make(chan StreamEvent, len(f.events))
	for _, ev := range f.events {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

func TestRouter_FallbackOrder(t *testing.T) {
	router := NewRouter()
	router.AddClient(&fakeClient{provider: "fail", err: errors.New("nope")})
	router.AddClient(&fakeClient{provider: "ok", events: []StreamEvent{{Kind: StreamEventKindContent, Content: "hello"}}})

	selection, err := router.Stream(context.Background(), []agents.ModelTarget{
		{Provider: "fail", Model: "x"},
		{Provider: "ok", Model: "y"},
	}, Request{FirstTokenTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatalf("router.Stream: %v", err)
	}
	if selection.Provider != "ok" || selection.Model != "y" {
		t.Fatalf("unexpected selection: %+v", selection)
	}

	ev, ok := <-selection.Events
	if !ok {
		t.Fatalf("no events received")
	}
	if ev.Content != "hello" {
		t.Fatalf("unexpected content: %q", ev.Content)
	}
}

func TestRouter_AllFail(t *testing.T) {
	router := NewRouter()
	router.AddClient(&fakeClient{provider: "fail", err: errors.New("bad provider")})

	_, err := router.Stream(context.Background(), []agents.ModelTarget{
		{Provider: "missing", Model: "x"},
		{Provider: "fail", Model: "y"},
	}, Request{FirstTokenTimeout: 50 * time.Millisecond})
	if err == nil {
		t.Fatalf("expected error")
	}
	if !strings.Contains(err.Error(), "missing") || !strings.Contains(err.Error(), "bad provider") {
		t.Fatalf("expected aggregated failure reasons, got: %v", err)
	}
}

func TestRouter_EmptyStreamFallsBackToNextTarget(t *testing.T) {
	router := NewRouter()
	router.AddClient(&fakeClient{
		provider: "empty",
		events:   []StreamEvent{{Kind: StreamEventKindDone}},
	})
	router.AddClient(&fakeClient{
		provider: "ok",
		events:   []StreamEvent{{Kind: StreamEventKindContent, Content: "hello"}},
	})

	selection, err := router.Stream(context.Background(), []agents.ModelTarget{
		{Provider: "empty", Model: "m1"},
		{Provider: "ok", Model: "m2"},
	}, Request{FirstTokenTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatalf("router.Stream: %v", err)
	}
	if selection.Provider != "ok" || selection.Model != "m2" {
		t.Fatalf("unexpected selection: %+v", selection)
	}

	ev, ok := <-selection.Events
	if !ok {
		t.Fatalf("expected event from fallback provider")
	}
	if ev.Kind != StreamEventKindContent || ev.Content != "hello" {
		t.Fatalf("expected content from fallback provider, got %+v", ev)
	}
}

func TestRouter_FirstTokenTimeoutFallsBackToNextTarget(t *testing.T) {
	router := NewRouter()
	router.AddClient(&fakeClient{
		provider: "slow",
		streamFn: func(ctx context.Context, req Request) (<-chan StreamEvent, error) {
			ch := make(chan StreamEvent)
			go func() {
				defer close(ch)
				select {
				case <-ctx.Done():
					return
				case <-time.After(200 * time.Millisecond):
				}
			}()
			return ch, nil
		},
	})
	router.AddClient(&fakeClient{
		provider: "ok",
		events:   []StreamEvent{{Kind: StreamEventKindContent, Content: "ready"}},
	})

	selection, err := router.Stream(context.Background(), []agents.ModelTarget{
		{Provider: "slow", Model: "m1"},
		{Provider: "ok", Model: "m2"},
	}, Request{FirstTokenTimeout: 25 * time.Millisecond})
	if err != nil {
		t.Fatalf("router.Stream: %v", err)
	}
	if selection.Provider != "ok" || selection.Model != "m2" {
		t.Fatalf("unexpected selection: %+v", selection)
	}

	ev, ok := <-selection.Events
	if !ok {
		t.Fatalf("expected event from fallback target")
	}
	if ev.Kind != StreamEventKindContent || ev.Content != "ready" {
		t.Fatalf("unexpected event: %+v", ev)
	}
}

func TestRouter_StreamStartTimeoutFallsBackToNextTarget(t *testing.T) {
	router := NewRouter()
	router.AddClient(&fakeClient{
		provider: "hung",
		streamFn: func(ctx context.Context, req Request) (<-chan StreamEvent, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	router.AddClient(&fakeClient{
		provider: "ok",
		events:   []StreamEvent{{Kind: StreamEventKindContent, Content: "fallback"}},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	selection, err := router.Stream(ctx, []agents.ModelTarget{
		{Provider: "hung", Model: "m1"},
		{Provider: "ok", Model: "m2"},
	}, Request{FirstTokenTimeout: 40 * time.Millisecond})
	if err != nil {
		t.Fatalf("router.Stream: %v", err)
	}
	if selection.Provider != "ok" || selection.Model != "m2" {
		t.Fatalf("unexpected selection: %+v", selection)
	}
	if elapsed := time.Since(start); elapsed > 350*time.Millisecond {
		t.Fatalf("fallback took too long: %s", elapsed)
	}

	ev, ok := <-selection.Events
	if !ok {
		t.Fatalf("expected event from fallback target")
	}
	if ev.Kind != StreamEventKindContent || ev.Content != "fallback" {
		t.Fatalf("unexpected event: %+v", ev)
	}
}

func TestRouter_UsesTargetTemperature(t *testing.T) {
	var gotTemp float32
	router := NewRouter()
	router.AddClient(&fakeClient{
		provider: "ok",
		streamFn: func(ctx context.Context, req Request) (<-chan StreamEvent, error) {
			gotTemp = req.Temperature
			ch := make(chan StreamEvent, 2)
			ch <- StreamEvent{Kind: StreamEventKindContent, Content: "x"}
			ch <- StreamEvent{Kind: StreamEventKindDone}
			close(ch)
			return ch, nil
		},
	})

	targetTemp := float32(0.75)
	selection, err := router.Stream(context.Background(), []agents.ModelTarget{
		{Provider: "ok", Model: "m1", Temperature: &targetTemp},
	}, Request{FirstTokenTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatalf("router.Stream: %v", err)
	}
	for range selection.Events {
	}
	if gotTemp != targetTemp {
		t.Fatalf("expected target temperature %v, got %v", targetTemp, gotTemp)
	}
}

func TestRouter_CancelsAttemptContextAfterSuccessfulStreamDrain(t *testing.T) {
	router := NewRouter()
	canceled := make(chan struct{})
	router.AddClient(&fakeClient{
		provider: "ok",
		streamFn: func(ctx context.Context, req Request) (<-chan StreamEvent, error) {
			go func() {
				<-ctx.Done()
				close(canceled)
			}()
			ch := make(chan StreamEvent, 2)
			ch <- StreamEvent{Kind: StreamEventKindContent, Content: "hello"}
			ch <- StreamEvent{Kind: StreamEventKindDone}
			close(ch)
			return ch, nil
		},
	})

	selection, err := router.Stream(context.Background(), []agents.ModelTarget{
		{Provider: "ok", Model: "m1"},
	}, Request{FirstTokenTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatalf("router.Stream: %v", err)
	}

	ev, ok := <-selection.Events
	if !ok {
		t.Fatalf("expected first event")
	}
	if ev.Kind != StreamEventKindContent || ev.Content != "hello" {
		t.Fatalf("unexpected first event: %+v", ev)
	}
	select {
	case <-canceled:
		t.Fatalf("attempt context canceled before stream was drained")
	default:
	}

	for range selection.Events {
	}
	select {
	case <-canceled:
	case <-time.After(100 * time.Millisecond):
		t.Fatalf("expected attempt context cancellation after stream drain")
	}
}

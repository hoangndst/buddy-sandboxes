package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

type fakeDriver struct {
	mu     sync.Mutex
	events chan drivers.Event
	inputs []drivers.InputResponse
	steers []string
	cancel int
}

func (f *fakeDriver) Start(context.Context, drivers.RunConfig) error { return nil }
func (f *fakeDriver) SendPrompt(_ context.Context, p string) error {
	f.mu.Lock()
	f.steers = append(f.steers, p)
	f.mu.Unlock()
	return nil
}
func (f *fakeDriver) RespondInput(_ context.Context, r drivers.InputResponse) error {
	f.mu.Lock()
	f.inputs = append(f.inputs, r)
	f.mu.Unlock()
	return nil
}
func (f *fakeDriver) Cancel(context.Context) error {
	f.mu.Lock()
	f.cancel++
	f.mu.Unlock()
	return nil
}
func (f *fakeDriver) Events() <-chan drivers.Event { return f.events }
func (f *fakeDriver) SessionID() string            { return "sess-1" }
func (f *fakeDriver) Close() error                 { close(f.events); return nil }

func TestSelectDriverForHarness(t *testing.T) {
	cases := map[string]string{
		"claude":      "/usr/local/bin/claude",
		"claude-code": "/usr/local/bin/claude",
		"codex":       "/usr/local/bin/codex",
		"opencode":    "/usr/local/bin/opencode",
		"hermes":      "/usr/local/bin/hermes",
		"antigravity": "/usr/local/bin/agy",
		"agy":         "/usr/local/bin/agy",
		"shell":       "/bin/sh",
	}
	for id, wantBin := range cases {
		d, bin := selectDriverForHarness(id)
		if d == nil || bin != wantBin {
			t.Fatalf("harness %q: want binary %q, got (%v, %q)", id, wantBin, d, bin)
		}
	}
}

func TestControlLoopAndEventWriter(t *testing.T) {
	fd := &fakeDriver{events: make(chan drivers.Event, 2)}
	in := strings.Join([]string{
		`{"type":"input_response","request_id":"r1","decision":"approve"}`,
		`{"type":"steer","message":"focus on tests"}`,
		`{"type":"cancel"}`,
	}, "\n")
	runControlLoop(context.Background(), strings.NewReader(in), fd)
	if len(fd.inputs) != 1 || fd.inputs[0].RequestID != "r1" {
		t.Fatalf("unexpected inputs: %+v", fd.inputs)
	}
	if len(fd.steers) != 1 || fd.steers[0] != "focus on tests" {
		t.Fatalf("unexpected steers: %+v", fd.steers)
	}
	if fd.cancel != 1 {
		t.Fatalf("expected 1 cancel, got %d", fd.cancel)
	}

	fd.events <- drivers.Event{Type: drivers.EventMessage, Data: map[string]any{"text": "final"}}
	close(fd.events)
	var out bytes.Buffer
	last := writeDriverEvents(&out, fd)
	if last != "final" || !strings.Contains(out.String(), `"type":"message"`) {
		t.Fatalf("unexpected output: last=%q out=%q", last, out.String())
	}
}

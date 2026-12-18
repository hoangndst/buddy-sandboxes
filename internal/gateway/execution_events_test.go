package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func TestEnableEventsForCustomHarness(t *testing.T) {
	plan := &agents.RunPlan{IsCustomHarness: true, TaskJSON: []byte(`{"spec_version":"buddy.agent/v1","task_id":"task","prompt":"run"}`)}
	prefix := enableEvents(plan, "custom")
	if !strings.HasPrefix(prefix, "::buddy-event:") {
		t.Fatalf("event prefix = %q, want portable event prefix", prefix)
	}
	var spec agents.TaskSpec
	if err := json.Unmarshal(plan.TaskJSON, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.EventFormat != "jsonl" || spec.EventNonce == "" {
		t.Fatalf("task event settings = format %q nonce %q", spec.EventFormat, spec.EventNonce)
	}
	var logs bytes.Buffer
	c := &capture{queue: make(chan store.ExecutionEvent, 2)}
	w := lineCapture{sink: c, logs: &logs, stream: "stdout", prefix: prefix}
	_, _ = w.Write([]byte(prefix + `{"type":"message","data":{"text":"portable"}}` + "\n"))
	if len(c.queue) != 1 || (<-c.queue).Type != "message" {
		t.Fatalf("portable event was not captured; queued %d events", len(c.queue))
	}
}

func TestLineCapturePersistsPortableStatus(t *testing.T) {
	var logs bytes.Buffer
	c := &capture{queue: make(chan store.ExecutionEvent, 2)}
	w := lineCapture{sink: c, logs: &logs, stream: "stdout", prefix: "nonce "}
	_, _ = w.Write([]byte(`nonce {"type":"status","data":{"phase":"running","sessionId":"session-1"}}` + "\n"))
	if got := len(c.queue); got != 1 {
		t.Fatalf("queued %d events, want one status event", got)
	}
	event := <-c.queue
	if event.Type != eventTypeStatus {
		t.Fatalf("event type = %q, want status", event.Type)
	}
	var data map[string]any
	if err := json.Unmarshal(event.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["phase"] != "running" || data["sessionId"] != "session-1" {
		t.Fatalf("status data = %#v", data)
	}
	if logs.Len() != 0 {
		t.Fatalf("status frame leaked to plain logs: %q", logs.String())
	}
}

type eventFixture struct {
	TaskStore
	events []store.ExecutionEvent
}

func (f *eventFixture) ExecutionEventTotals(context.Context, string) (store.EventTotals, error) {
	return store.EventTotals{Last: 3}, nil
}
func (f *eventFixture) AppendExecutionEvents(_ context.Context, _ string, events []store.ExecutionEvent) error {
	f.events = append(f.events, events...)
	return nil
}
func (f *eventFixture) GetTask(context.Context, string) (*store.Task, error) {
	return &store.Task{Namespace: "mine"}, nil
}
func (f *eventFixture) GetExecution(context.Context, string) (*store.Execution, error) {
	now := time.Now()
	return &store.Execution{TaskID: "task", CompletedAt: &now}, nil
}
func (f *eventFixture) ExecutionEvents(_ context.Context, _ string, after int) ([]store.ExecutionEvent, error) {
	for i, e := range f.events {
		if e.Seq > after {
			return f.events[i:], nil
		}
	}
	return nil, nil
}

func TestExecutionEventCapture(t *testing.T) {
	f := &eventFixture{}
	c := startCapture(context.Background(), f, "id")
	var logs bytes.Buffer
	out := lineCapture{sink: c, logs: &logs, stream: "stdout", prefix: "nonce "}
	stderr := lineCapture{sink: c, logs: &logs, stream: "stderr"}
	_, _ = out.Write([]byte("non"))
	_, _ = stderr.Write([]byte("stderr\n"))
	_, _ = out.Write([]byte("ce {\"type\":\"message\",\"data\":{\"text\":\"ok\"}}\n"))
	_, _ = out.Write(bytes.Repeat([]byte("x"), (512<<10)+1))
	_, _ = out.Write([]byte("ignored\nlast"))
	out.close()
	c.finish()
	wantLogs := "stderr\n" + strings.Repeat("x", (512<<10)+1) + "ignored\nlast"
	if logs.String() != wantLogs || len(f.events) != 5 || f.events[0].Seq != 4 || f.events[1].Type != "message" || f.events[2].Type != "warning" || f.events[4].Type != "status" {
		t.Fatalf("logs=%q events=%v", logs.String(), f.events)
	}
	h := &TaskHandlers{store: f}
	for _, tc := range []struct {
		ns, cursor string
		code       int
	}{{"other", "", 404}, {"mine", "-1", 400}, {"mine", "5", 200}} {
		r := httptest.NewRequest("GET", "/id/events", nil)
		r.Header.Set("Last-Event-ID", tc.cursor)
		w := httptest.NewRecorder()
		h.ExecutionRouter().ServeHTTP(w, r.WithContext(WithTenantNamespace(r.Context(), tc.ns)))
		if w.Code != tc.code {
			t.Fatalf("response %d: %s", w.Code, w.Body.String())
		}
		if tc.code == 200 && (strings.Contains(w.Body.String(), "id: 5") || !strings.Contains(w.Body.String(), "id: 6\nevent: warning") || !strings.Contains(w.Body.String(), "event: end")) {
			t.Fatal(w.Body.String())
		}
	}
	responses := make([]string, 2)
	for i, follow := range []string{"false", "true"} {
		r := httptest.NewRequest("GET", "/id/events?follow="+follow, nil)
		w := httptest.NewRecorder()
		h.ExecutionRouter().ServeHTTP(w, r.WithContext(WithTenantNamespace(r.Context(), "mine")))
		if w.Code != 200 {
			t.Fatalf("replay response %d: %s", w.Code, w.Body.String())
		}
		responses[i] = w.Body.String()
	}
	if responses[0] != responses[1] {
		t.Fatalf("follow=false replay differs from terminal follow replay:\nfalse: %s\ntrue: %s", responses[0], responses[1])
	}
	r := httptest.NewRequest("GET", "/id/events?follow=false", nil)
	r.Header.Set("Last-Event-ID", "5")
	w := httptest.NewRecorder()
	h.ExecutionRouter().ServeHTTP(w, r.WithContext(WithTenantNamespace(r.Context(), "mine")))
	if w.Code != 200 || strings.Contains(w.Body.String(), "id: 5") || !strings.Contains(w.Body.String(), "id: 6\nevent: warning") {
		t.Fatalf("cursor replay did not resume after event 5: %d %s", w.Code, w.Body.String())
	}
}

func TestLineCaptureTreatsForgedNonceAsLog(t *testing.T) {
	var logs bytes.Buffer
	c := &capture{queue: make(chan store.ExecutionEvent, 2)}
	w := lineCapture{sink: c, logs: &logs, stream: "stdout", prefix: "expected-nonce "}
	_, _ = w.Write([]byte("forged-nonce {\"type\":\"message\",\"data\":{\"text\":\"fake\"}}\n"))
	if !strings.Contains(logs.String(), "forged-nonce") {
		t.Fatalf("forged nonce was not preserved as a plain log: %q", logs.String())
	}
	if len(c.queue) != 1 {
		t.Fatalf("queued %d events, want one log event", len(c.queue))
	}
	event := <-c.queue
	if event.Type != "log" {
		t.Fatalf("forged nonce created a structured event: %+v", event)
	}
}

func TestCaptureEmitDoesNotBlockWhenQueueIsFull(t *testing.T) {
	c := &capture{queue: make(chan store.ExecutionEvent, 1), done: make(chan struct{}), stop: make(chan struct{})}
	c.emit("log", map[string]string{"text": "first"})
	returned := make(chan struct{})
	go func() {
		c.emit("log", map[string]string{"text": "second"})
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("emit blocked on a full event queue")
	}
	if c.dropped != 1 {
		t.Fatalf("dropped events = %d, want 1", c.dropped)
	}
}

func TestCaptureEmitAfterFinishIsSafe(t *testing.T) {
	f := &eventFixture{}
	c := startCapture(context.Background(), f, "id")
	if c == nil {
		t.Fatal("startCapture returned nil")
	}
	var workers sync.WaitGroup
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for range 32 {
				c.emit("message", map[string]string{"text": "concurrent event"})
			}
		}()
	}
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			c.finish()
		}()
	}
	workers.Wait()
	c.emit("message", map[string]string{"text": "late event"})
	if len(f.events) == 0 || f.events[len(f.events)-1].Data == nil {
		t.Fatalf("terminal event was not persisted: %+v", f.events)
	}
}

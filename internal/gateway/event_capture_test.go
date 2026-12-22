package gateway

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type memoryEventWriter struct {
	mu     sync.Mutex
	events []store.ExecutionEvent
}

func (m *memoryEventWriter) ExecutionEventTotals(context.Context, string) (store.EventTotals, error) {
	return store.EventTotals{}, nil
}

func (m *memoryEventWriter) AppendExecutionEvents(_ context.Context, _ string, batch []store.ExecutionEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, batch...)
	return nil
}

func TestEventCaptureAllowsSubagentEvents(t *testing.T) {
	sink := &capture{
		queue: make(chan store.ExecutionEvent, 4),
		done:  make(chan struct{}),
		stop:  make(chan struct{}),
	}
	lc := &lineCapture{
		sink:   sink,
		prefix: "BUDDY_EVENT:",
		stream: "stdout",
	}
	lc.line([]byte(`BUDDY_EVENT:{"type":"subagent","data":{"key":"subagent:sa-1","id":"sa-1","name":"Task","status":"running"}}`))
	select {
	case ev := <-sink.queue:
		if ev.Type != eventTypeSubagent {
			t.Fatalf("event type = %q, want %q", ev.Type, eventTypeSubagent)
		}
	default:
		t.Fatal("expected subagent event to be queued without downgrading")
	}
}

func TestEventCaptureCoalescesStreamingDeltas(t *testing.T) {
	writer := &memoryEventWriter{}
	c := &capture{
		queue: make(chan store.ExecutionEvent, 32),
		done:  make(chan struct{}),
		stop:  make(chan struct{}),
	}
	go c.run(context.Background(), writer, "exec-1", store.EventTotals{})

	now := time.Now().UTC()
	c.queue <- store.ExecutionEvent{Type: eventTypeMessage, Data: json.RawMessage(`{"content":{"type":"text","text":"Hello"}}`), TS: now}
	c.queue <- store.ExecutionEvent{Type: eventTypeMessage, Data: json.RawMessage(`{"content":{"type":"text","text":" "}}`), TS: now}
	c.queue <- store.ExecutionEvent{Type: eventTypeMessage, Data: json.RawMessage(`{"text":"world"}`), TS: now}
	c.queue <- store.ExecutionEvent{Type: "tool_call", Data: json.RawMessage(`{"id":"tc-1","name":"read"}`), TS: now}
	c.queue <- store.ExecutionEvent{Type: eventTypeMessage, Data: json.RawMessage(`{"text":"After tool","final":true}`), TS: now}
	c.finish()

	writer.mu.Lock()
	events := append([]store.ExecutionEvent(nil), writer.events...)
	writer.mu.Unlock()

	if len(events) != 4 {
		t.Fatalf("got %d events (%+v), want 4 (coalesced msg, tool_call, final msg, finished)", len(events), events)
	}
	var first map[string]string
	if err := json.Unmarshal(events[0].Data, &first); err != nil {
		t.Fatalf("unmarshal coalesced message: %v", err)
	}
	if first["text"] != "Hello world" {
		t.Fatalf("coalesced text = %q, want %q", first["text"], "Hello world")
	}
	if events[1].Type != "tool_call" {
		t.Fatalf("event[1].Type = %q, want tool_call", events[1].Type)
	}
	if events[2].Type != eventTypeMessage {
		t.Fatalf("event[2].Type = %q, want message", events[2].Type)
	}
	if events[3].Type != eventTypeStatus {
		t.Fatalf("event[3].Type = %q, want status", events[3].Type)
	}
}

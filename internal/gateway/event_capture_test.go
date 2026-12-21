package gateway

import (
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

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

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type eventWriter interface {
	ExecutionEventTotals(context.Context, string) (store.EventTotals, error)
	AppendExecutionEvents(context.Context, string, []store.ExecutionEvent) error
}

const (
	eventTypeStatus        = "status"
	eventTypeMessage       = "message"
	eventTypeReasoning     = "reasoning"
	eventTypeLog           = "log"
	eventTypeSubagent      = "subagent"
	eventTypeInputRequired = "input_required"
	eventTypeInputResponse = "input_response"

	maxCoalescedTextBytes = 512
)

// extractStreamText extracts text from a plain streaming message or reasoning
// chunk so adjacent deltas can be coalesced without losing order or whitespace.
// Returns ("", false) for events carrying id, key, final, or done markers.
func extractStreamText(data json.RawMessage) (string, bool) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return "", false
	}
	for _, marker := range []string{"id", "key", "final", "done"} {
		if v, ok := raw[marker]; ok {
			val := string(bytes.TrimSpace(v))
			if val != "null" && val != queryFalse && val != `""` {
				return "", false
			}
		}
	}
	if t, ok := raw["text"]; ok {
		var s string
		if err := json.Unmarshal(t, &s); err == nil {
			return s, true
		}
	}
	if c, ok := raw["content"]; ok {
		var block struct {
			Type string  `json:"type"`
			Text *string `json:"text"`
		}
		if err := json.Unmarshal(c, &block); err == nil && (block.Type == "" || block.Type == "text") && block.Text != nil {
			return *block.Text, true
		}
	}
	return "", false
}

type textCoalescer struct {
	kind string
	buf  strings.Builder
	ts   time.Time
}

func (tc *textCoalescer) flush(emit func(store.ExecutionEvent)) {
	if tc.kind == "" {
		return
	}
	payload, err := json.Marshal(map[string]string{"text": tc.buf.String()})
	kind, ts := tc.kind, tc.ts
	tc.kind = ""
	tc.buf.Reset()
	if err == nil {
		emit(store.ExecutionEvent{Type: kind, Data: payload, TS: ts})
	}
}

func (tc *textCoalescer) tryAppend(e store.ExecutionEvent, emit func(store.ExecutionEvent)) bool {
	if e.Type != eventTypeMessage && e.Type != eventTypeReasoning {
		return false
	}
	chunk, ok := extractStreamText(e.Data)
	if !ok {
		return false
	}
	if tc.kind != "" && tc.kind != e.Type {
		tc.flush(emit)
	}
	if tc.kind == "" {
		tc.kind = e.Type
		tc.ts = e.TS
	}
	tc.buf.WriteString(chunk)
	if tc.buf.Len() >= maxCoalescedTextBytes {
		tc.flush(emit)
	}
	return true
}

type capture struct {
	mu         sync.Mutex
	queue      chan store.ExecutionEvent
	done       chan struct{}
	stop       chan struct{}
	closed     bool
	detached   bool
	dropped    uint64
	dropWarned bool
}

func startCapture(ctx context.Context, db TaskStore, id string) *capture {
	sink, ok := db.(eventWriter)
	if !ok {
		return nil
	}
	totals, err := sink.ExecutionEventTotals(ctx, id)
	if err != nil {
		log.Printf("execution %s: load event totals: %v", id, err)
		return nil
	}
	c := &capture{queue: make(chan store.ExecutionEvent, 32), done: make(chan struct{}), stop: make(chan struct{})}
	go c.run(ctx, sink, id, totals)
	return c
}

func (c *capture) emit(kind string, data any) {
	if c == nil {
		return
	}
	raw, err := json.Marshal(data)
	if err == nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed {
			return
		}
		event := store.ExecutionEvent{Type: kind, Data: raw, TS: time.Now().UTC()}
		select {
		case c.queue <- event:
		default:
			c.dropped++
			if !c.dropWarned {
				c.dropWarned = true
				log.Printf("dropping execution events because the persistence queue is full")
			}
		}
	}
}
func (c *capture) phase(name string) { c.emit(eventTypeStatus, map[string]string{"phase": name}) }
func (c *capture) finish() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		<-c.done
		return
	}
	c.closed = true
	close(c.stop)
	c.mu.Unlock()
	<-c.done
}

// detach flushes queued events without emitting a terminal {"phase":"finished"} event.
func (c *capture) detach() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		<-c.done
		return
	}
	c.detached = true
	c.closed = true
	close(c.stop)
	c.mu.Unlock()
	<-c.done
}

func finishExecutionEvents(c *capture, status string, runErr error) {
	if status == statusWaitingForInput {
		c.detach()
		return
	}
	if status == statusFailed || runErr != nil {
		c.phase("failed")
	}
	c.finish()
}

func (c *capture) run(ctx context.Context, sink eventWriter, id string, t store.EventTotals) {
	var persistenceLost uint64
	defer func() {
		c.mu.Lock()
		dropped := c.dropped
		c.mu.Unlock()
		if dropped > 0 || persistenceLost > 0 {
			log.Printf("execution %s: dropped %d queued events and failed to persist %d events", id, dropped, persistenceLost)
		}
		close(c.done)
	}()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	var batch []store.ExecutionEvent
	flush := func() {
		if len(batch) == 0 {
			return
		}
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if err := sink.AppendExecutionEvents(writeCtx, id, batch); err != nil {
			log.Printf("execution %s: append events: %v", id, err)
			persistenceLost += uint64(len(batch))
		}
		batch = nil
	}
	var warned bool
	var plan, usage json.RawMessage
	var lastUsage time.Time
	var coalescer textCoalescer
	appendEvent := func(e store.ExecutionEvent) {
		t.Last++
		e.Seq = t.Last
		batch = append(batch, e)
		if len(batch) >= 64 {
			flush()
		}
	}
	emitCounted := func(e store.ExecutionEvent) {
		size := len(e.Data) + 64
		if t.Count >= 19996 || t.Bytes+size > 8<<20-128<<10 {
			if !warned {
				warned = true
				appendEvent(store.ExecutionEvent{Type: "warning", Data: json.RawMessage(`{"message":"Event limit reached"}`), TS: e.TS})
			}
			if e.Type != eventTypeMessage || t.Count >= 19997 || t.Bytes+size > 8<<20-4096 {
				return
			}
		}
		t.Count++
		t.Bytes += size
		appendEvent(e)
	}
	process := func(e store.ExecutionEvent) {
		size := len(e.Data) + 64
		if e.Type == eventTypeLog {
			if t.Logs+size > 1<<20 {
				return
			}
			t.Logs += size
			appendEvent(e)
			return
		}
		if coalescer.tryAppend(e, emitCounted) {
			return
		}
		coalescer.flush(emitCounted)
		if e.Type == eventTypeStatus && bytes.Equal(e.Data, []byte(`{"phase":"finished"}`)) {
			if usage != nil {
				appendEvent(store.ExecutionEvent{Type: "usage", Data: usage, TS: e.TS})
			}
			appendEvent(e)
			return
		}
		if e.Type == "plan" {
			if bytes.Equal(plan, e.Data) {
				return
			}
			plan = e.Data
		}
		if e.Type == "usage" {
			if e.TS.Sub(lastUsage) < 2*time.Second {
				usage = e.Data
				return
			}
			usage = nil
			lastUsage = e.TS
		}
		emitCounted(e)
	}
	for {
		select {
		case <-c.stop:
			for {
				select {
				case e := <-c.queue:
					process(e)
				default:
					coalescer.flush(emitCounted)
					c.mu.Lock()
					isDetached := c.detached
					c.mu.Unlock()
					if !isDetached {
						finished, _ := json.Marshal(map[string]string{"phase": "finished"})
						process(store.ExecutionEvent{Type: eventTypeStatus, Data: finished, TS: time.Now().UTC()})
					}
					flush()
					return
				}
			}
		case <-tick.C:
			coalescer.flush(emitCounted)
			flush()
		case e := <-c.queue:
			process(e)
		}
	}
}

func enableEvents(_ *agents.RunPlan, _ string) string {
	return ""
}

type lineCapture struct {
	sink            *capture
	logs            io.Writer
	stream, prefix  string
	buf             []byte
	discard         bool
	onInputRequired func(requestID string)
}

func (w *lineCapture) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		part, rest, found := bytes.Cut(p, []byte{'\n'})
		if w.discard {
			_, _ = w.logs.Write(part)
		} else {
			if len(w.buf)+len(part) > 512<<10 {
				_, _ = w.logs.Write(w.buf)
				_, _ = w.logs.Write(part)
				w.buf = nil
				w.discard = true
				w.warn("Output line exceeds 512 KiB")
			} else {
				w.buf = append(w.buf, part...)
			}
		}
		if found {
			if !w.discard {
				w.line(append(w.buf, '\n'))
			} else {
				_, _ = w.logs.Write([]byte{'\n'})
			}
			w.buf = nil
			w.discard = false
		}
		p = rest
	}
	return n, nil
}
func (w *lineCapture) close() {
	if len(w.buf) > 0 {
		w.plain(w.buf)
	}
	w.buf = nil
}
func (w *lineCapture) warn(message string) {
	w.sink.emit("warning", map[string]string{"message": message})
}
func (w *lineCapture) plain(line []byte) {
	_, _ = w.logs.Write(line)
	for len(line) > 0 {
		n := min(len(line), 64<<10)
		for n > 0 && n < len(line) && !utf8.RuneStart(line[n]) {
			n--
		}
		if n == 0 {
			n = min(len(line), 64<<10)
		}
		w.sink.emit(eventTypeLog, map[string]string{"stream": w.stream, "text": strings.ReplaceAll(string(line[:n]), "\x00", "�")})
		line = line[n:]
	}
}
func (w *lineCapture) line(line []byte) {
	payload := line
	if w.prefix != "" && bytes.HasPrefix(line, []byte(w.prefix)) {
		payload = line[len(w.prefix):]
	} else if w.prefix != "" || !bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
		w.plain(line)
		return
	}
	var event struct {
		Type string
		Data map[string]any
	}
	if json.Unmarshal(payload, &event) != nil || event.Data == nil {
		if w.prefix != "" {
			w.warn("Invalid runner event")
		}
		w.plain(payload)
		return
	}
	switch event.Type {
	case eventTypeStatus, "tool_call", "tool_result", eventTypeMessage, "reasoning", "usage", "plan", "file_change",
		eventTypeSubagent, eventTypeInputRequired, eventTypeInputResponse, "warning", "error", eventTypeLog:
	default:
		w.warn("Unknown runner event")
		w.plain(payload)
		return
	}
	for key, value := range event.Data {
		if s, ok := value.(string); ok {
			limit := 64 << 10
			if key == "output" {
				limit = 16 << 10
			}
			if len(s) > limit {
				for limit > 0 && !utf8.RuneStart(s[limit]) {
					limit--
				}
				s = s[:limit]
				event.Data["truncated"] = true
			}
			event.Data[key] = strings.ReplaceAll(s, "\x00", "�")
		}
	}
	if event.Type == eventTypeInputRequired || event.Type == eventTypeInputResponse {
		if reqID := normalizeRequestID(event.Data["request_id"]); reqID != "" {
			event.Data["request_id"] = reqID
			if event.Type == eventTypeInputRequired {
				event.Data["key"] = "input:" + reqID
			}
		}
	}
	w.sink.emit(event.Type, event.Data)
	if event.Type == eventTypeInputRequired && w.onInputRequired != nil {
		if reqID := normalizeRequestID(event.Data["request_id"]); reqID != "" {
			w.onInputRequired(reqID)
		}
	}
}

func normalizeRequestID(v any) string {
	switch val := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(val)
	case float64:
		if val == float64(int64(val)) {
			return fmt.Sprintf("%d", int64(val))
		}
		return fmt.Sprintf("%g", val)
	default:
		s := strings.TrimSpace(fmt.Sprint(val))
		if s == "<nil>" {
			return ""
		}
		return s
	}
}

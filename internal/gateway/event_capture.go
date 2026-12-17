package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type eventWriter interface {
	ExecutionEventTotals(context.Context, string) (store.EventTotals, error)
	AppendExecutionEvents(context.Context, string, []store.ExecutionEvent) error
}

const (
	eventTypeStatus  = "status"
	eventTypeMessage = "message"
)

type capture struct {
	queue chan store.ExecutionEvent
	done  chan struct{}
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
	c := &capture{make(chan store.ExecutionEvent, 32), make(chan struct{})}
	go c.run(ctx, sink, id, totals)
	return c
}

func (c *capture) emit(kind string, data any) {
	if c == nil {
		return
	}
	raw, err := json.Marshal(data)
	if err == nil {
		c.queue <- store.ExecutionEvent{Type: kind, Data: raw, TS: time.Now().UTC()}
	}
}
func (c *capture) phase(name string) { c.emit(eventTypeStatus, map[string]string{"phase": name}) }
func (c *capture) finish() {
	if c == nil {
		return
	}
	c.phase("finished")
	close(c.queue)
	<-c.done
}

func (c *capture) run(ctx context.Context, sink eventWriter, id string, t store.EventTotals) {
	defer close(c.done)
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
		}
		batch = nil
	}
	var warned bool
	var plan, usage json.RawMessage
	var lastUsage time.Time
	appendEvent := func(e store.ExecutionEvent) {
		t.Last++
		e.Seq = t.Last
		batch = append(batch, e)
		if len(batch) >= 64 {
			flush()
		}
	}
	for {
		select {
		case <-tick.C:
			flush()
		case e, ok := <-c.queue:
			if !ok {
				flush()
				return
			}
			size := len(e.Data) + 64
			if e.Type == "log" {
				if t.Logs+size > 1<<20 {
					continue
				}
				t.Logs += size
				appendEvent(e)
				continue
			}
			if e.Type == eventTypeStatus && bytes.Equal(e.Data, []byte(`{"phase":"finished"}`)) {
				if usage != nil {
					appendEvent(store.ExecutionEvent{Type: "usage", Data: usage, TS: e.TS})
				}
				appendEvent(e)
				continue
			}
			if e.Type == "plan" {
				if bytes.Equal(plan, e.Data) {
					continue
				}
				plan = e.Data
			}
			if e.Type == "usage" {
				if e.TS.Sub(lastUsage) < 2*time.Second {
					usage = e.Data
					continue
				}
				usage = nil
				lastUsage = e.TS
			}
			if t.Count >= 19996 || t.Bytes+size > 8<<20-128<<10 {
				if !warned {
					warned = true
					appendEvent(store.ExecutionEvent{Type: "warning", Data: json.RawMessage(`{"message":"Event limit reached"}`), TS: e.TS})
				}
				if e.Type != eventTypeMessage || t.Count >= 19997 || t.Bytes+size > 8<<20-4096 {
					continue
				}
			}
			t.Count++
			t.Bytes += size
			appendEvent(e)
		}
	}
}

func enableEvents(plan *agents.RunPlan, harness string) string {
	if plan.IsCustomHarness {
		return ""
	}
	switch harness {
	case agents.HarnessClaudeCode, agents.HarnessCodex, agents.HarnessOpenCode, agents.HarnessHermes:
	default:
		return ""
	}
	var spec agents.TaskSpec
	if json.Unmarshal(plan.TaskJSON, &spec) != nil {
		return ""
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return ""
	}
	spec.EventNonce = hex.EncodeToString(nonce[:])
	spec.EventFormat = "jsonl"
	updated, err := json.Marshal(spec)
	if err != nil {
		return ""
	}
	plan.TaskJSON = updated
	return "::buddy-event:" + spec.EventNonce + ":: "
}

type lineCapture struct {
	sink           *capture
	logs           io.Writer
	stream, prefix string
	buf            []byte
	discard        bool
}

func (w *lineCapture) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		part, rest, found := bytes.Cut(p, []byte{'\n'})
		if !w.discard {
			if len(w.buf)+len(part) > 512<<10 {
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
		w.sink.emit("log", map[string]string{"stream": w.stream, "text": strings.ReplaceAll(string(line[:n]), "\x00", "�")})
		line = line[n:]
	}
}
func (w *lineCapture) line(line []byte) {
	if w.prefix == "" || !bytes.HasPrefix(line, []byte(w.prefix)) {
		w.plain(line)
		return
	}
	var event struct {
		Type string
		Data map[string]any
	}
	if json.Unmarshal(line[len(w.prefix):], &event) != nil || event.Data == nil {
		w.warn("Invalid runner event")
		return
	}
	switch event.Type {
	case "tool_call", eventTypeMessage, "reasoning", "usage", "plan", "file_change", "warning", "error", "log":
	default:
		w.warn("Unknown runner event")
		return
	}
	for key, value := range event.Data {
		if s, ok := value.(string); ok {
			limit := 64 << 10
			if key == "output" {
				limit = 16 << 10
			}
			if len(s) > limit {
				s = s[:limit]
				event.Data["truncated"] = true
			}
			event.Data[key] = strings.ReplaceAll(s, "\x00", "�")
		}
	}
	w.sink.emit(event.Type, event.Data)
}

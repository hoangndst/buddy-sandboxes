// Package adapters translates completed harness records to execution events.
package adapters

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

type object = map[string]any

func obj(v any) object { m, _ := v.(object); return m }
func str(v any) string { s, _ := v.(string); return s }
func list(v any) []any { a, _ := v.([]any); return a }

var validID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$")

type Stream struct {
	Harness, Nonce, Session string
	Out, Response           io.Writer
	buf                     []byte
	dropping                bool
	index                   int
}

func (s *Stream) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		line, rest, done := bytes.Cut(p, []byte{'\n'})
		if !s.dropping {
			if len(line)+len(s.buf) > 512<<10 {
				s.dropping = true
				s.emit("warning", object{"message": "Skipped oversized harness record"})
			} else {
				s.buf = append(s.buf, line...)
			}
		}
		if done {
			s.Flush()
		}
		p = rest
	}
	return n, nil
}
func (s *Stream) Flush() {
	if !s.dropping && len(s.buf) > 0 {
		s.parse(s.buf)
	}
	s.buf = s.buf[:0]
	s.dropping = false
}
func (s *Stream) emit(kind string, d object) {
	for k, v := range d {
		limit := 64 << 10
		if k == "output" {
			limit = 16 << 10
		}
		if k == "input" && str(v) == "" && v != nil {
			b, _ := json.Marshal(v)
			if len(b) > limit {
				v = string(b)
			}
		}
		if t := str(v); len(t) > limit {
			for !utf8.RuneStart(t[limit]) {
				limit--
			}
			d[k] = t[:limit]
			d["truncated"] = true
		}
	}
	b, err := json.Marshal(object{"type": kind, "data": d})
	if err == nil {
		_, _ = fmt.Fprintf(s.Out, "::buddy-event:%s:: %s\n", s.Nonce, b)
	}
}
func (s *Stream) text(kind, id, t string) {
	if t == "" {
		return
	}
	if id == "" {
		s.index++
		id = fmt.Sprintf("part-%d", s.index)
	}
	if kind == "message" {
		_, _ = fmt.Fprintln(s.Response, t)
	}
	s.emit(kind, object{"id": id, "text": t, "done": true})
}
func (s *Stream) tool(id, name, status string, input, output any) {
	kind := "other"
	switch strings.ToLower(name) {
	case "bash", "shell", "command_execution":
		kind = "execute"
	case "read":
		kind = "read"
	case "edit", "write", "apply_patch":
		kind = "edit"
	case "grep", "glob", "web_search":
		kind = "search"
	case "webfetch":
		kind = "fetch"
	}
	d := object{"id": id, "kind": kind, "status": status}
	if name != "" {
		d["name"] = name
	}
	if input != nil {
		d["input"] = input
	}
	if output != nil {
		d["output"] = output
	}
	s.emit("tool_call", d)
}
func (s *Stream) parse(line []byte) {
	if s.Harness == "hermes" {
		t := strings.TrimSpace(string(line))
		if id, ok := strings.CutPrefix(t, "session_id:"); ok {
			if validID.MatchString(strings.TrimSpace(id)) {
				s.Session = strings.TrimSpace(id)
			}
			return
		}
		if strings.HasPrefix(t, "Security scanner:") || strings.HasPrefix(t, "╭─ Reasoning") || strings.HasPrefix(t, "╰──") {
			return
		}
		s.text("message", "", string(line))
		return
	}
	var e object
	if json.Unmarshal(line, &e) != nil {
		s.emit("warning", object{"message": "Skipped malformed harness record"})
		return
	}
	typ := str(e["type"])
	if typ == "error" || typ == "turn.failed" {
		s.emit("error", object{"message": str(e["message"]) + str(obj(e["error"])["message"])})
		return
	}
	var usage object
	switch s.Harness {
	case "codex":
		if typ == "thread.started" {
			s.Session = str(e["thread_id"])
		}
		usage = obj(e["usage"])
		item := obj(e["item"])
		id := str(item["id"])
		kind := str(item["type"])
		done := typ == "item.completed"
		switch kind {
		case "agent_message", "reasoning":
			if done {
				if kind == "agent_message" {
					kind = "message"
				}
				s.text(kind, id, str(item["text"]))
			}
		case "todo_list":
			var entries []object
			for _, v := range list(item["items"]) {
				i := obj(v)
				state := "pending"
				if i["completed"] == true {
					state = "completed"
				}
				entries = append(entries, object{"content": i["text"], "status": state})
			}
			s.emit("plan", object{"entries": entries})
		case "file_change":
			if done {
				for _, v := range list(item["changes"]) {
					c := obj(v)
					op := map[string]string{"add": "create", "update": "edit", "delete": "delete"}[str(c["kind"])]
					if op != "" {
						s.emit("file_change", object{"path": c["path"], "op": op})
					}
				}
			}
		case "command_execution", "mcp_tool_call", "web_search":
			status := "running"
			input := item["command"]
			if input == nil {
				input = item["arguments"]
			}
			if done {
				status = "completed"
				input = nil
				if item["status"] == "failed" {
					status = "failed"
				}
			}
			s.tool(id, kind, status, input, item["aggregated_output"])
		}
	case "claude", "claude-code":
		if typ == "system" && e["subtype"] == "init" {
			s.Session = str(e["session_id"])
		}
		usage = obj(e["usage"])
		for _, block := range list(obj(e["message"])["content"]) {
			b := obj(block)
			switch str(b["type"]) {
			case "text":
				if typ == "assistant" {
					s.text("message", "", str(b["text"]))
				}
			case "thinking":
				s.text("reasoning", "", str(b["thinking"]))
			case "tool_use":
				s.tool(str(b["id"]), str(b["name"]), "running", b["input"], nil)
			case "tool_result":
				status := "completed"
				if b["is_error"] == true {
					status = "failed"
				}
				out := str(b["content"])
				if out == "" {
					raw, _ := json.Marshal(b["content"])
					out = string(raw)
				}
				s.tool(str(b["tool_use_id"]), "", status, nil, out)
			}
		}
	case "opencode":
		if id := str(e["sessionID"]); id != "" {
			s.Session = id
		}
		p := obj(e["part"])
		id := str(p["id"])
		switch typ {
		case "text", "reasoning":
			if typ == "text" {
				typ = "message"
			}
			s.text(typ, id, str(p["text"]))
		case "tool_use":
			state := obj(p["state"])
			status := str(state["status"])
			if status == "error" {
				status = "failed"
			}
			s.tool(str(p["callID"]), str(p["tool"]), status, state["input"], state["output"])
		case "step_finish":
			u := obj(p["tokens"])
			usage = object{"input_tokens": u["input"], "output_tokens": u["output"], "cached_input_tokens": obj(u["cache"])["read"]}
		}
	}
	if !validID.MatchString(s.Session) {
		s.Session = ""
	}
	if usage != nil {
		s.emit("usage", object{"inputTokens": usage["input_tokens"], "outputTokens": usage["output_tokens"], "cachedTokens": usage["cached_input_tokens"]})
	}
}

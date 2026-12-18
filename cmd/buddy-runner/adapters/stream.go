// Package adapters translates completed harness records to execution events.
package adapters

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type object = map[string]any

const (
	messageType             = "message"
	reasoningType           = "reasoning"
	errorType               = "error"
	textType                = "text"
	completedState          = "completed"
	failedState             = "failed"
	runningStatus           = "running"
	claudeCodeHarnessID     = "claude-code"
	claudeHarnessID         = "claude"
	codexHarnessID          = "codex"
	openCodeHarnessID       = "opencode"
	maxHermesReasoningBytes = 64 << 10
)

func obj(v any) object { m, _ := v.(object); return m }
func str(v any) string { s, _ := v.(string); return s }
func list(v any) []any { a, _ := v.([]any); return a }

var validID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$")

type Stream struct {
	Harness, Nonce, Session string
	Out                     io.Writer
	buf                     []byte
	dropping                bool
	index                   int
	response                string
	portableMessageSeen     bool
	plainFallback           strings.Builder
	plainFallbackTruncated  bool
	hermesReasoning         bool
	hermesReasoningBytes    int
	opencodeInputTokens     int64
	opencodeOutputTokens    int64
	opencodeCachedTokens    int64
}

// ResponseText returns the final assistant response after the last tool call.
func (s *Stream) ResponseText() string {
	if s.portableMessageSeen || s.response != "" {
		return s.response
	}
	return s.plainFallback.String()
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
			for limit > 0 && !utf8.RuneStart(t[limit]) {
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
	if kind == messageType && s.Harness != "hermes" {
		s.response = t
	}
	s.emit(kind, object{"id": id, "text": t, "done": true})
}
func (s *Stream) tool(id, name, status string, input, output any) {
	if status == "running" {
		s.response = ""
	}
	d := object{"id": id, "status": status}
	if name != "" {
		d["name"] = name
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
		d["kind"] = kind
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
	var e object
	decodeErr := json.Unmarshal(line, &e)
	if decodeErr == nil && e["buddy_event"] != nil {
		s.parseBuddy(e)
		return
	}
	if s.Harness == "hermes" {
		s.parseHermes(line)
		return
	}
	if !s.knownHarness() {
		s.capturePlainFallback(string(line))
	}
	if decodeErr != nil {
		s.emit("warning", object{"message": "Skipped malformed harness record"})
		s.emit("log", object{"text": string(line)})
		return
	}
	typ := str(e["type"])
	if typ == errorType || typ == "turn.failed" {
		s.emit(errorType, object{"message": str(e["message"]) + str(obj(e[errorType])["message"])})
		return
	}
	var usage object
	switch s.Harness {
	case "codex":
		usage = s.parseCodex(e, typ)
	case "claude", "claude-code":
		usage = s.parseClaude(e, typ)
	case "opencode":
		usage = s.parseOpenCode(e, typ)
	}
	if !validID.MatchString(s.Session) {
		s.Session = ""
	}
	if usage != nil {
		s.emit("usage", object{
			"inputTokens":  usage["input_tokens"],
			"outputTokens": usage["output_tokens"],
			"cachedTokens": usage["cached_input_tokens"],
		})
	}
}

func (s *Stream) knownHarness() bool {
	switch s.Harness {
	case claudeCodeHarnessID, claudeHarnessID, codexHarnessID, openCodeHarnessID, hermesHarnessID:
		return true
	default:
		return false
	}
}

func (s *Stream) capturePlainFallback(line string) {
	const limit = 64 << 10
	if s.plainFallbackTruncated || line == "" {
		return
	}
	remaining := limit - s.plainFallback.Len()
	if remaining <= 0 {
		s.plainFallbackTruncated = true
		return
	}
	if s.plainFallback.Len() > 0 {
		if remaining == 1 {
			s.plainFallbackTruncated = true
			return
		}
		s.plainFallback.WriteByte('\n')
		remaining--
	}
	if len(line) > remaining {
		line = line[:remaining]
		for len(line) > 0 && !utf8.ValidString(line) {
			line = line[:len(line)-1]
		}
		s.plainFallbackTruncated = true
	}
	s.plainFallback.WriteString(line)
}

func (s *Stream) parseHermes(line []byte) {
	t := strings.TrimSpace(string(line))
	if id, ok := strings.CutPrefix(t, "session_id:"); ok {
		if validID.MatchString(strings.TrimSpace(id)) {
			s.Session = strings.TrimSpace(id)
		}
		return
	}
	if s.hermesReasoning {
		if strings.Contains(t, "└") || strings.Contains(t, "╰") {
			s.hermesReasoning = false
			s.hermesReasoningBytes = 0
			return
		}
		s.hermesReasoningBytes += len(line)
		if s.hermesReasoningBytes > maxHermesReasoningBytes {
			s.hermesReasoning = false
			s.hermesReasoningBytes = 0
		}
		return
	}
	if strings.HasPrefix(t, "┌─ Reasoning") || strings.HasPrefix(t, "╭─ Reasoning") {
		s.hermesReasoning = true
		s.hermesReasoningBytes = 0
		return
	}
	if strings.HasPrefix(t, "Security scanner:") || strings.HasPrefix(t, "⚠ tirith security scanner") {
		return
	}
	if t != "" {
		if s.response != "" {
			s.response += "\n"
		}
		s.response += t
	}
	s.text(messageType, "", string(line))
}

func (s *Stream) parseCodex(e object, typ string) object {
	if typ == "thread.started" {
		s.Session = str(e["thread_id"])
	}
	item := obj(e["item"])
	id, kind := str(item["id"]), str(item["type"])
	done := typ == "item.completed"
	switch kind {
	case "agent_message", reasoningType:
		if done {
			if kind == "agent_message" {
				kind = messageType
			}
			s.text(kind, id, str(item["text"]))
		}
	case "todo_list":
		items := list(item["items"])
		entries := make([]object, 0, len(items))
		for _, value := range items {
			entry := obj(value)
			state := "pending"
			if entry["completed"] == true {
				state = completedState
			}
			entries = append(entries, object{"content": entry["text"], "status": state})
		}
		s.emit("plan", object{"entries": entries})
	case "file_change":
		if done {
			for _, value := range list(item["changes"]) {
				change := obj(value)
				op := map[string]string{"add": "create", "update": "edit", "delete": "delete"}[str(change["kind"])]
				if op != "" {
					s.emit("file_change", object{"path": change["path"], "op": op})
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
			status = completedState
			input = nil
			if item["status"] == failedState || tokenCount(item["exit_code"]) != 0 {
				status = failedState
			}
		}
		s.tool(id, kind, status, input, item["aggregated_output"])
	}
	return obj(e["usage"])
}

func (s *Stream) parseClaude(e object, typ string) object {
	if typ == "result" && str(e["result"]) != "" {
		s.response = str(e["result"])
	}
	if typ == "system" && e["subtype"] == "init" {
		s.Session = str(e["session_id"])
	}
	for _, block := range list(obj(e["message"])["content"]) {
		content := obj(block)
		switch str(content["type"]) {
		case textType:
			if typ == "assistant" {
				s.text(messageType, "", str(content["text"]))
			}
		case "thinking":
			s.text(reasoningType, "", str(content["thinking"]))
		case "tool_use":
			s.tool(str(content["id"]), str(content["name"]), "running", content["input"], nil)
		case "tool_result":
			status := completedState
			if content["is_error"] == true {
				status = failedState
			}
			var out any
			switch value := content["content"].(type) {
			case nil:
			case string:
				out = value
			default:
				raw, _ := json.Marshal(value)
				out = string(raw)
			}
			s.tool(str(content["tool_use_id"]), "", status, nil, out)
		}
	}
	return obj(e["usage"])
}

func (s *Stream) parseOpenCode(e object, typ string) object {
	if id := str(e["sessionID"]); id != "" {
		s.Session = id
	}
	part := obj(e["part"])
	id := str(part["id"])
	switch typ {
	case textType, reasoningType:
		if typ == textType {
			typ = messageType
		}
		s.text(typ, id, str(part["text"]))
	case "tool_use":
		state := obj(part["state"])
		status := str(state["status"])
		if status == errorType {
			status = failedState
		}
		s.tool(str(part["callID"]), str(part["tool"]), status, state["input"], state["output"])
	case "step_finish":
		tokens := obj(part["tokens"])
		s.opencodeInputTokens += tokenCount(tokens["input"])
		s.opencodeOutputTokens += tokenCount(tokens["output"])
		s.opencodeCachedTokens += tokenCount(obj(tokens["cache"])["read"])
		return object{
			"input_tokens":        s.opencodeInputTokens,
			"output_tokens":       s.opencodeOutputTokens,
			"cached_input_tokens": s.opencodeCachedTokens,
		}
	}
	return nil
}

func tokenCount(value any) int64 {
	switch n := value.(type) {
	case float64:
		return int64(n)
	case int:
		return int64(n)
	case int64:
		return n
	case json.Number:
		count, _ := n.Int64()
		return count
	case string:
		count, _ := strconv.ParseInt(n, 10, 64)
		return count
	default:
		return 0
	}
}

// parseBuddy accepts normalized records independently of the harness identifier.
func (s *Stream) parseBuddy(e object) {
	kind := str(e["type"])
	data := obj(e["data"])
	valid := false
	switch kind {
	case "status", reasoningType, messageType, "tool_call", "plan", "file_change", "usage", "log", "warning", errorType:
		valid = true
	}
	if e["buddy_event"] != float64(1) || !valid || data == nil {
		s.emit("warning", object{"message": "Skipped invalid Buddy event"})
		return
	}
	for snake, camel := range map[string]string{
		"session_id": "sessionId", "input_tokens": "inputTokens",
		"output_tokens": "outputTokens", "cached_tokens": "cachedTokens", "tool_call_id": "id",
	} {
		if value, ok := data[snake]; ok {
			if _, exists := data[camel]; !exists {
				data[camel] = value
			}
			delete(data, snake)
		}
	}
	if kind == "status" {
		id := str(data["sessionId"])
		if validID.MatchString(id) {
			s.Session = id
		}
	}
	if kind == "tool_call" && str(data["status"]) == runningStatus {
		s.response = ""
	}
	if kind == messageType && (str(data["role"]) == "" || str(data["role"]) == "assistant") {
		s.portableMessageSeen = true
		s.response += str(data["text"])
	}
	s.emit(kind, data)
}

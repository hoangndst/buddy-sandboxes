package drivers

import (
	"fmt"
	"maps"
	"strings"
)

const (
	statusCompleted  = "completed"
	statusInProgress = "in_progress"
	fileOpCreate     = "create"
)

// NewPlanEvent returns a canonical plan replacement event keyed to "plan".
func NewPlanEvent(entries []map[string]any) Event {
	return Event{
		Type: EventPlan,
		Data: map[string]any{
			"key":     EventPlan,
			"entries": entries,
		},
	}
}

// NewFileChangeEvent returns a canonical file_change event keyed by file path (or call id).
func NewFileChangeEvent(id, path, op, diff, status string) Event {
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		cleanPath = id
	}
	if op == "" {
		op = ToolKindEdit
	}
	if status == "" {
		status = statusCompleted
	}
	data := map[string]any{
		"key":    "file:" + cleanPath,
		"path":   cleanPath,
		"op":     op,
		"diff":   diff,
		"status": status,
	}
	if id != "" {
		data["id"] = id
	}
	return Event{
		Type: EventFileChange,
		Data: data,
	}
}

// NewSubagentEvent returns a canonical subagent event keyed by invocation id.
func NewSubagentEvent(id, name, status, task, response string) Event {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		cleanID = strings.TrimSpace(name)
	}
	if status == "" {
		status = statusInProgress
	}
	data := map[string]any{
		"key":    "subagent:" + cleanID,
		"id":     cleanID,
		"name":   strings.TrimSpace(name),
		"status": status,
	}
	if strings.TrimSpace(task) != "" {
		data["task"] = strings.TrimSpace(task)
	}
	if response != "" {
		data["response"] = response
	}
	return Event{
		Type: EventSubagent,
		Data: data,
	}
}

// NewInputRequiredEvent returns a canonical input_required event keyed by request_id.
// Harness params are copied first so canonical request_id and kind can never be overwritten.
func NewInputRequiredEvent(reqID, kind string, params map[string]any) Event {
	cleanID := strings.TrimSpace(reqID)
	cleanKind := strings.TrimSpace(kind)
	if cleanKind == "" {
		cleanKind = "permission"
	}
	data := make(map[string]any, len(params)+4)
	maps.Copy(data, params)
	if rawKind, ok := data["kind"].(string); ok && rawKind != "" && rawKind != cleanKind {
		data["raw_kind"] = rawKind
	}
	if _, hasCmd := data["command"]; !hasCmd {
		if cmd := extractInputCommand(params); cmd != "" {
			data["command"] = cmd
		}
	}
	if _, hasTool := data["tool"]; !hasTool {
		if tc, ok := params["toolCall"].(map[string]any); ok {
			if title, ok := tc["title"].(string); ok && strings.TrimSpace(title) != "" {
				data["tool"] = strings.TrimSpace(title)
			}
		}
	}
	if _, hasPrompt := data["prompt"]; !hasPrompt {
		for _, k := range []string{"question", "message", "reason"} {
			if s, ok := params[k].(string); ok && strings.TrimSpace(s) != "" {
				data["prompt"] = strings.TrimSpace(s)
				break
			}
		}
	}
	data["key"] = "input:" + cleanID
	data["request_id"] = cleanID
	data["kind"] = cleanKind
	return Event{
		Type: EventInputRequired,
		Data: data,
	}
}

func extractInputCommand(params map[string]any) string {
	for _, k := range []string{"command", "filepath", "filePath", "path"} {
		if s, ok := params[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	tc, ok := params["toolCall"].(map[string]any)
	if !ok {
		return ""
	}
	if rawInput, ok := tc["rawInput"].(map[string]any); ok {
		for _, k := range []string{"command", "filepath", "filePath", "path"} {
			if s, ok := rawInput[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	if title, ok := tc["title"].(string); ok && strings.TrimSpace(title) != "" {
		return strings.TrimSpace(title)
	}
	return ""
}

// ExtractToolID resolves a stable tool invocation identifier from harness payloads.
func ExtractToolID(data map[string]any) string {
	for _, key := range []string{"id", "toolCallId", "tool_call_id", "tool_use_id", "itemId", "call_id"} {
		if v, ok := data[key]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	if item, ok := data["item"].(map[string]any); ok {
		if v, ok := item["id"]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

// ExtractToolInput returns the map input payload from common harness field names.
func ExtractToolInput(data map[string]any) map[string]any {
	for _, key := range []string{"input", "rawInput", "args", "arguments"} {
		if m, ok := data[key].(map[string]any); ok {
			return m
		}
	}
	return nil
}

// ExtractCommand returns the shell command string if present in data or its input map.
func ExtractCommand(data map[string]any) string {
	if cmd, ok := data["command"].(string); ok && strings.TrimSpace(cmd) != "" {
		return cmd
	}
	if input := ExtractToolInput(data); input != nil {
		if cmd, ok := input["command"].(string); ok && strings.TrimSpace(cmd) != "" {
			return cmd
		}
	}
	if raw, ok := data["input"].(string); ok && strings.TrimSpace(raw) != "" {
		return raw
	}
	return ""
}

// NormalizeToolKind maps ACP kinds, tool names, and structural input shapes to a canonical ToolKind.
func NormalizeToolKind(rawKind, name string, input map[string]any) string {
	switch strings.ToLower(strings.TrimSpace(rawKind)) {
	case ToolKindRead, ToolKindEdit, ToolKindDelete, ToolKindMove,
		ToolKindSearch, ToolKindExecute, ToolKindThink, ToolKindFetch,
		ToolKindSubagent, ToolKindOther:
		return strings.ToLower(strings.TrimSpace(rawKind))
	}
	if input != nil {
		if _, ok := input["subagent_type"].(string); ok {
			return ToolKindSubagent
		}
		_, hasPrompt := input["prompt"].(string)
		_, hasDesc := input["description"].(string)
		if hasPrompt && hasDesc {
			return ToolKindSubagent
		}
		if cmd, ok := input["command"].(string); ok && strings.TrimSpace(cmd) != "" {
			return ToolKindExecute
		}
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "bash", "shell", "exec", "sh", "terminal", "command", "commandexecution", "command_execution":
		return ToolKindExecute
	case "task", "subagent", "agent", "spawn_agent":
		return ToolKindSubagent
	case "read", "read_file", "view", "cat":
		return ToolKindRead
	case "edit", "write", "write_file", "apply_patch", "patch", "multiedit", "multi_edit", "filechange", "file_change":
		return ToolKindEdit
	case ToolKindDelete, "remove", "rm", "delete_file":
		return ToolKindDelete
	case ToolKindMove, "rename", "mv":
		return ToolKindMove
	case "glob", "grep", "search", "find", "ripgrep":
		return ToolKindSearch
	case "fetch", "webfetch", "web_fetch", "http", "curl":
		return ToolKindFetch
	case "think", "reasoning":
		return ToolKindThink
	default:
		return ToolKindOther
	}
}

// NormalizeToolData clones a tool event map and populates canonical id, name, kind, and command fields.
func NormalizeToolData(data map[string]any) map[string]any {
	out := make(map[string]any, len(data)+4)
	maps.Copy(out, data)
	if id := ExtractToolID(data); id != "" {
		out["id"] = id
	}
	name, _ := out["name"].(string)
	if name == "" {
		if title, ok := out["title"].(string); ok && title != "" {
			name = title
			out["name"] = title
		}
	}
	input := ExtractToolInput(data)
	if input != nil && out["input"] == nil {
		out["input"] = input
	}
	if cmd := ExtractCommand(data); cmd != "" {
		out["command"] = cmd
	}
	rawKind, _ := data["kind"].(string)
	out["kind"] = NormalizeToolKind(rawKind, name, input)
	return out
}

// ExtractPlanEntries converts ACP plan, Codex turn/plan/updated, and todowrite/TodoWrite
// inputs into canonical plan entries. Returns ok=false when no entry list is present.
func ExtractPlanEntries(data map[string]any) ([]map[string]any, bool) {
	if data == nil {
		return nil, false
	}
	var rawList []any
	for _, key := range []string{"entries", "todos", "steps", "plan"} {
		if list, ok := data[key].([]any); ok {
			rawList = list
			break
		}
	}
	if rawList == nil {
		return nil, false
	}
	entries := make([]map[string]any, 0, len(rawList))
	for _, item := range rawList {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		content := firstNonEmptyString(m, "content", "step", "title", "text")
		if content == "" {
			continue
		}
		status := firstNonEmptyString(m, "status")
		if status == "" {
			status = "pending"
		}
		entry := map[string]any{
			"content": content,
			"status":  normalizePlanStatus(status),
		}
		if priority := firstNonEmptyString(m, "priority"); priority != "" {
			entry["priority"] = priority
		}
		entries = append(entries, entry)
	}
	return entries, true
}

func normalizePlanStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "inprogress", statusInProgress, "running", "active":
		return statusInProgress
	case "done", statusCompleted, "complete", "succeeded":
		return statusCompleted
	case "failed", "error":
		return "failed"
	case "cancelled", "canceled":
		return "cancelled"
	default:
		return "pending"
	}
}

// ParseApplyPatch extracts per-file changes from Codex/OpenCode "*** Begin Patch" blocks.
func ParseApplyPatch(patch string) []Event {
	if !strings.Contains(patch, "*** Begin Patch") && !strings.Contains(patch, "*** Add File:") &&
		!strings.Contains(patch, "*** Update File:") && !strings.Contains(patch, "*** Delete File:") {
		return nil
	}
	var events []Event
	var curPath, curOp string
	var buf strings.Builder
	flush := func() {
		if curPath == "" {
			return
		}
		events = append(events, NewFileChangeEvent("", curPath, curOp, strings.TrimSpace(buf.String()), statusCompleted))
		curPath = ""
		curOp = ""
		buf.Reset()
	}
	for line := range strings.SplitSeq(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "*** Add File:"):
			flush()
			curPath = strings.TrimSpace(strings.TrimPrefix(line, "*** Add File:"))
			curOp = fileOpCreate
		case strings.HasPrefix(line, "*** Update File:"):
			flush()
			curPath = strings.TrimSpace(strings.TrimPrefix(line, "*** Update File:"))
			curOp = ToolKindEdit
		case strings.HasPrefix(line, "*** Delete File:"):
			flush()
			curPath = strings.TrimSpace(strings.TrimPrefix(line, "*** Delete File:"))
			curOp = ToolKindDelete
		case strings.HasPrefix(line, "*** Move to:"):
			if curPath != "" {
				curOp = ToolKindMove
				buf.WriteString(line)
				buf.WriteByte('\n')
			}
		case strings.HasPrefix(line, "*** End Patch"), strings.HasPrefix(line, "*** Begin Patch"):
			if strings.HasPrefix(line, "*** End Patch") {
				flush()
			}
		default:
			if curPath != "" {
				buf.WriteString(line)
				buf.WriteByte('\n')
			}
		}
	}
	flush()
	return events
}

// ExtractFileChanges builds canonical file_change events from structured output
// file metadata, ACP diff content blocks, apply_patch inputs, or Edit/Write/MultiEdit payloads.
func ExtractFileChanges(id string, data map[string]any) []Event {
	var events []Event
	if metaEvents := extractMetadataFileChanges(id, data); len(metaEvents) > 0 {
		return metaEvents
	}
	if content, ok := data["content"].([]any); ok {
		for _, item := range content {
			m, ok := item.(map[string]any)
			if !ok || m["type"] != "diff" {
				continue
			}
			path := firstNonEmptyString(m, "path", "file_path", "filePath", "relativePath")
			diff := firstNonEmptyString(m, "diff", "patch")
			if diff == "" {
				oldText, _ := m["oldText"].(string)
				newText, _ := m["newText"].(string)
				diff = formatSimpleDiff(oldText, newText)
			}
			op := normalizeFileOp(firstNonEmptyString(m, "op", "type", "kind"))
			events = append(events, NewFileChangeEvent(id, path, op, diff, statusCompleted))
		}
	}
	if len(events) > 0 {
		return events
	}
	input := ExtractToolInput(data)
	for _, src := range []map[string]any{input, mapField(data, "rawOutput"), mapField(data, "output")} {
		if src == nil {
			continue
		}
		if patchText, ok := src["patchText"].(string); ok && patchText != "" {
			events = append(events, ParseApplyPatch(patchText)...)
		}
		if patch, ok := src["patch"].(string); ok && patch != "" {
			events = append(events, ParseApplyPatch(patch)...)
		}
		if len(events) > 0 {
			if id != "" {
				for i := range events {
					events[i].Data["id"] = id
				}
			}
			return events
		}
	}
	if input != nil {
		events = append(events, extractInputFileChanges(id, input)...)
	}
	return events
}

func mapField(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	out, _ := m[key].(map[string]any)
	return out
}

func normalizeFileOp(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "add", fileOpCreate, "created", "new":
		return fileOpCreate
	case ToolKindDelete, "deleted", "remove", "removed":
		return ToolKindDelete
	case ToolKindMove, "moved", "rename", "renamed":
		return ToolKindMove
	default:
		return ToolKindEdit
	}
}

func extractMetadataFileChanges(id string, data map[string]any) []Event {
	candidates := []map[string]any{
		mapField(mapField(data, "rawOutput"), "metadata"),
		mapField(mapField(data, "output"), "metadata"),
		mapField(data, "metadata"),
	}
	for _, meta := range candidates {
		files, ok := meta["files"].([]any)
		if !ok || len(files) == 0 {
			continue
		}
		var events []Event
		for _, raw := range files {
			f, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			path := firstNonEmptyString(f, "path", "relativePath", "filePath", "file_path")
			if path == "" {
				continue
			}
			diff := firstNonEmptyString(f, "diff", "patch")
			if diff == "" {
				oldText, _ := f["oldText"].(string)
				newText, _ := f["newText"].(string)
				diff = formatSimpleDiff(oldText, newText)
			}
			op := normalizeFileOp(firstNonEmptyString(f, "type", "kind", "op"))
			events = append(events, NewFileChangeEvent(id, path, op, diff, statusCompleted))
		}
		if len(events) > 0 {
			return events
		}
	}
	return nil
}

func extractInputFileChanges(id string, input map[string]any) []Event {
	path := firstNonEmptyString(input, "file_path", "path", "filePath", "relativePath")
	if path == "" {
		return nil
	}
	if edits, ok := input["edits"].([]any); ok && len(edits) > 0 {
		var b strings.Builder
		for _, raw := range edits {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			oldStr, _ := m["old_string"].(string)
			newStr, _ := m["new_string"].(string)
			if diff := formatSimpleDiff(oldStr, newStr); diff != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(diff)
			}
		}
		if b.Len() > 0 {
			return []Event{NewFileChangeEvent(id, path, ToolKindEdit, b.String(), statusCompleted)}
		}
	}
	oldStr, hasOld := input["old_string"].(string)
	newStr, hasNew := input["new_string"].(string)
	if hasOld || hasNew {
		return []Event{NewFileChangeEvent(id, path, ToolKindEdit, formatSimpleDiff(oldStr, newStr), statusCompleted)}
	}
	if content, ok := input["content"].(string); ok && content != "" {
		return []Event{NewFileChangeEvent(id, path, fileOpCreate, formatSimpleDiff("", content), statusCompleted)}
	}
	return nil
}

func formatSimpleDiff(oldText, newText string) string {
	var b strings.Builder
	if oldText != "" {
		for line := range strings.SplitSeq(oldText, "\n") {
			b.WriteByte('-')
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	if newText != "" {
		for line := range strings.SplitSeq(newText, "\n") {
			b.WriteByte('+')
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func firstNonEmptyString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

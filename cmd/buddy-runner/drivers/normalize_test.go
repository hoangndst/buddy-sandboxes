package drivers

import (
	"testing"
)

func TestNormalizeToolKind(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		tool  string
		input map[string]any
		want  string
	}{
		{name: "explicit ACP kind wins", raw: "edit", tool: "bash", want: ToolKindEdit},
		{
			name:  "subagent_type structural",
			tool:  "custom",
			input: map[string]any{"subagent_type": "general"},
			want:  ToolKindSubagent,
		},
		{
			name:  "prompt+description structural",
			tool:  "task",
			input: map[string]any{"prompt": "hi", "description": "review"},
			want:  ToolKindSubagent,
		},
		{name: "command structural", tool: "exec_tool", input: map[string]any{"command": "ls"}, want: ToolKindExecute},
		{name: "bash by name", tool: "bash", want: ToolKindExecute},
		{name: "apply_patch by name", tool: "apply_patch", want: ToolKindEdit},
		{name: "glob by name", tool: "glob", want: ToolKindSearch},
		{name: "unknown fallback", tool: "mystery", want: ToolKindOther},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeToolKind(tc.raw, tc.tool, tc.input); got != tc.want {
				t.Fatalf("NormalizeToolKind(%q, %q) = %q, want %q", tc.raw, tc.tool, got, tc.want)
			}
		})
	}
}

func TestExtractPlanEntriesAndNewPlanEvent(t *testing.T) {
	inputs := []struct {
		name string
		data map[string]any
	}{
		{
			name: "opencode/claude todos",
			data: map[string]any{
				"todos": []any{
					map[string]any{"content": "Step 1", "status": "completed"},
					map[string]any{"content": "Step 2", "status": "inProgress"},
				},
			},
		},
		{
			name: "codex plan steps",
			data: map[string]any{
				"plan": []any{
					map[string]any{"step": "Step 1", "status": "done"},
					map[string]any{"title": "Step 2", "status": "running"},
				},
			},
		},
		{
			name: "acp entries",
			data: map[string]any{
				"entries": []any{
					map[string]any{"content": "Step 1", "status": "completed"},
					map[string]any{"content": "Step 2", "status": "in_progress"},
				},
			},
		},
	}
	for _, tc := range inputs {
		t.Run(tc.name, func(t *testing.T) {
			entries, ok := ExtractPlanEntries(tc.data)
			if !ok || len(entries) != 2 {
				t.Fatalf("expected 2 entries, got ok=%v entries=%v", ok, entries)
			}
			ev := NewPlanEvent(entries)
			if ev.Type != EventPlan || ev.Data["key"] != EventPlan {
				t.Fatalf("unexpected plan event: %+v", ev)
			}
			if entries[0]["status"] != "completed" || entries[1]["status"] != "in_progress" {
				t.Fatalf("unexpected normalized statuses: %+v", entries)
			}
		})
	}
}

func TestParseApplyPatchAndExtractFileChanges(t *testing.T) {
	patch := `*** Begin Patch
*** Add File: /workspace/calc.py
+def add(a, b):
+    return a + b
*** Update File: /workspace/test_calc.py
@@
-old
+new
*** Delete File: /workspace/tmp.txt
*** End Patch`

	events := ExtractFileChanges("call-1", map[string]any{
		"input": map[string]any{"patchText": patch},
	})
	if len(events) != 3 {
		t.Fatalf("expected 3 file_change events, got %d", len(events))
	}
	want := []struct {
		path string
		op   string
	}{
		{"/workspace/calc.py", "create"},
		{"/workspace/test_calc.py", "edit"},
		{"/workspace/tmp.txt", "delete"},
	}
	for i, w := range want {
		if events[i].Type != EventFileChange {
			t.Fatalf("event %d type = %q, want file_change", i, events[i].Type)
		}
		if events[i].Data["path"] != w.path || events[i].Data["op"] != w.op {
			t.Fatalf("event %d got path=%v op=%v, want %+v", i, events[i].Data["path"], events[i].Data["op"], w)
		}
		if events[i].Data["key"] != "file:"+w.path {
			t.Fatalf("event %d key = %v, want file:%s", i, events[i].Data["key"], w.path)
		}
		if events[i].Data["id"] != "call-1" {
			t.Fatalf("event %d id = %v, want call-1", i, events[i].Data["id"])
		}
	}

	writeEvents := ExtractFileChanges("call-3", map[string]any{
		"input": map[string]any{"file_path": "/workspace/new.py", "content": "print(1)\n"},
	})
	if len(writeEvents) != 1 ||
		writeEvents[0].Data["path"] != "/workspace/new.py" ||
		writeEvents[0].Data["op"] != "create" {
		t.Fatalf("unexpected write file_change events: %+v", writeEvents)
	}
	editEvents := ExtractFileChanges("call-4", map[string]any{
		"input": map[string]any{"file_path": "/workspace/new.py", "old_string": "1", "new_string": "2"},
	})
	if len(editEvents) != 1 || editEvents[0].Data["op"] != ToolKindEdit {
		t.Fatalf("unexpected edit file_change events: %+v", editEvents)
	}
	if editEvents[0].Data["diff"] != "-1\n+2" {
		t.Fatalf("expected standard unified diff '-1\\n+2', got %q", editEvents[0].Data["diff"])
	}
	metaEvents := ExtractFileChanges("call-5", map[string]any{
		"rawOutput": map[string]any{
			"metadata": map[string]any{
				"files": []any{
					map[string]any{
						"relativePath": "smoke_fc/hello.py",
						"type":         "update",
						"patch":        "@@ -1 +1 @@\n-a\n+b",
					},
				},
			},
		},
	})
	if len(metaEvents) != 1 ||
		metaEvents[0].Data["path"] != "smoke_fc/hello.py" ||
		metaEvents[0].Data["op"] != ToolKindEdit ||
		metaEvents[0].Data["diff"] != "@@ -1 +1 @@\n-a\n+b" {
		t.Fatalf("unexpected metadata.files events: %+v", metaEvents)
	}

	sub := NewSubagentEvent("sa-1", "Audit", statusCompleted, "Check edge cases", "All clear")
	if sub.Type != EventSubagent ||
		sub.Data["key"] != "subagent:sa-1" ||
		sub.Data["status"] != statusCompleted ||
		sub.Data["task"] != "Check edge cases" ||
		sub.Data["response"] != "All clear" {
		t.Fatalf("unexpected subagent event: %+v", sub)
	}

	diffEvents := ExtractFileChanges("call-2", map[string]any{
		"content": []any{
			map[string]any{
				"type":    "diff",
				"path":    "src/main.go",
				"oldText": "old()",
				"newText": "new()",
			},
		},
	})
	if len(diffEvents) != 1 || diffEvents[0].Data["diff"] != "-old()\n+new()" {
		t.Fatalf("unexpected ACP diff event: %+v", diffEvents)
	}
}

func TestNormalizeToolData(t *testing.T) {
	got := NormalizeToolData(map[string]any{
		"toolCallId": "tc-9",
		"title":      "bash",
		"rawInput":   map[string]any{"command": "python3 -m unittest -v"},
	})
	if got["id"] != "tc-9" || got["name"] != "bash" || got["kind"] != ToolKindExecute {
		t.Fatalf("unexpected normalized tool data: %+v", got)
	}
	if got["command"] != "python3 -m unittest -v" {
		t.Fatalf("command = %v, want python3 -m unittest -v", got["command"])
	}
}

func TestNewInputRequiredEvent(t *testing.T) {
	ev := NewInputRequiredEvent("42", "permission", map[string]any{
		"request_id": "evil-override",
		"kind":       "other",
		"toolCall": map[string]any{
			"title": "/run/buddy/skills",
			"rawInput": map[string]any{
				"filepath": "/run/buddy/skills/manifest.json",
			},
		},
		"reason": "Need access to skills manifest",
	})
	if ev.Type != EventInputRequired {
		t.Fatalf("type = %q, want %q", ev.Type, EventInputRequired)
	}
	if ev.Data["request_id"] != "42" || ev.Data["key"] != "input:42" {
		t.Fatalf("canonical request_id/key overwritten: %+v", ev.Data)
	}
	if ev.Data["kind"] != "permission" || ev.Data["raw_kind"] != "other" {
		t.Fatalf("canonical kind overwritten: %+v", ev.Data)
	}
	if ev.Data["command"] != "/run/buddy/skills/manifest.json" {
		t.Fatalf("command = %v, want /run/buddy/skills/manifest.json", ev.Data["command"])
	}
	if ev.Data["tool"] != "/run/buddy/skills" {
		t.Fatalf("tool = %v, want /run/buddy/skills", ev.Data["tool"])
	}
	if ev.Data["prompt"] != "Need access to skills manifest" {
		t.Fatalf("prompt = %v, want Need access to skills manifest", ev.Data["prompt"])
	}
}

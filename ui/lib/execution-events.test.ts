import assert from "node:assert/strict";
import test from "node:test";
import {
  answeredInputIDs,
  foldEvent,
  inputTargetLabel,
  isInputAnswered,
  isTerminalPhase,
  isWaitingPhase,
  lastInputResponseSeqs,
  normalizeEvent,
  type Frame,
} from "./execution-events.ts";

test("groups driver tool IDs, appends deltas, retains args and flags errors", () => {
  const rows = new Map<string, Frame>();
  const events: Frame[] = [
    {
      seq: 1,
      type: "tool_call",
      data: { toolCallId: "t1", title: "Shell", rawInput: { command: "ls" } },
    },
    {
      seq: 2,
      type: "tool_result",
      data: { toolCallId: "t1", delta: true, output: "first" },
    },
    {
      seq: 3,
      type: "tool_result",
      data: { toolCallId: "t1", delta: true, output: " second" },
    },
    {
      seq: 4,
      type: "tool_result",
      data: { toolCallId: "t1", status: "failed", is_error: true },
    },
  ];
  events.forEach((e) => foldEvent(rows, e));
  assert.equal(rows.size, 1);
  assert.deepEqual(rows.get("tool:t1")?.data.input, { command: "ls" });
  assert.equal(rows.get("tool:t1")?.data.output, "first second");
  assert.equal(rows.get("tool:t1")?.data.is_error, true);
  assert.equal(rows.get("tool:t1")?.data.status, "failed");
});

test("marks MCP tool results failed from status, isError, or nested result.isError", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, { seq: 1, type: "tool_call", data: { id: "mcp-1", name: "buddy_platform.search_tools" } });
  foldEvent(rows, { seq: 2, type: "tool_result", data: { id: "mcp-1", status: "failed", output: "denied" } });
  assert.equal(rows.get("tool:mcp-1")?.data.is_error, true);
  assert.equal(rows.get("tool:mcp-1")?.data.status, "failed");

  const camel = new Map<string, Frame>();
  foldEvent(camel, { seq: 1, type: "tool_result", data: { id: "mcp-2", isError: true, output: "nope" } });
  assert.equal(camel.get("tool:mcp-2")?.data.is_error, true);
  assert.equal(camel.get("tool:mcp-2")?.data.status, "failed");

  const nested = new Map<string, Frame>();
  foldEvent(nested, {
    seq: 1,
    type: "tool_result",
    data: { id: "mcp-3", result: { isError: true }, output: "tool error" },
  });
  assert.equal(nested.get("tool:mcp-3")?.data.is_error, true);
  assert.equal(nested.get("tool:mcp-3")?.data.status, "failed");
});
test("joins adjacent ACP message chunks and replaces final snapshots", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, {
    seq: 1,
    type: "message",
    data: { content: { type: "text", text: "Hello" } },
  });
  foldEvent(rows, {
    seq: 2,
    type: "message",
    data: { content: { type: "text", text: " world" } },
  });
  assert.equal(rows.size, 1);
  assert.equal([...rows.values()][0].data.text, "Hello world");
  foldEvent(rows, { seq: 3, type: "usage", data: { input_tokens: 2 } });
  foldEvent(rows, {
    seq: 4,
    type: "message",
    data: { text: "Hello world", final: true },
  });
  assert.equal([...rows.values()][0].data.text, "Hello world");
  assert.equal(rows.size, 2);
});
test("normalizes Claude results, Codex deltas and usage, and plan steps", () => {
  assert.equal(
    normalizeEvent({
      seq: 1,
      type: "tool_result",
      data: { tool_use_id: "t", content: "ok" },
    }).data.id,
    "t",
  );
  assert.equal(
    normalizeEvent({
      seq: 1,
      type: "tool_result",
      data: { itemId: "t", delta: "PASS" } as unknown as Frame["data"],
    }).data.output,
    "PASS",
  );
  assert.equal(
    normalizeEvent({
      seq: 1,
      type: "usage",
      data: { input_tokens: 12, cache_read_input_tokens: 7 },
    }).data.cachedTokens,
    7,
  );
  assert.deepEqual(
    normalizeEvent({
      seq: 1,
      type: "plan",
      data: { steps: [{ step: "Read" }] },
    }).data.entries,
    [{ content: "Read", status: "pending" }],
  );
});

test("continuation final messages preserve the earlier response", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, {
    seq: 1,
    type: "message",
    data: { text: "First answer", final: true },
  });
  foldEvent(rows, {
    seq: 2,
    type: "input_response",
    data: { request_id: "req", decision: "approve" },
  });
  foldEvent(rows, {
    seq: 3,
    type: "message",
    data: { text: "Continued answer", final: true },
  });
  assert.deepEqual(
    [...rows.values()]
      .filter((f) => f.type === "message")
      .map((f) => f.data.text),
    ["First answer", "Continued answer"],
  );
});

test("folds all AI element event types (subagent, file_change, plan, reasoning, input, errors)", () => {
  const rows = new Map<string, Frame>();
  const events: Frame[] = [
    { seq: 1, type: "reasoning", data: { text: "Step 1. " } },
    { seq: 2, type: "reasoning", data: { text: "Step 2." } },
    {
      seq: 3,
      type: "tool_call",
      data: {
        id: "todo-1",
        name: "todowrite",
        input: {
          todos: [{ content: "Inspect diff", status: "in_progress" }],
        },
      },
    },
    {
      seq: 4,
      type: "tool_call",
      data: {
        id: "sub-1",
        name: "task",
        input: {
          description: "Review UI diff",
          subagent_type: "general",
          prompt: "Check approval-card.tsx",
        },
      },
    },
    {
      seq: 5,
      type: "tool_result",
      data: { id: "sub-1", output: "No blockers", status: "completed" },
    },
    {
      seq: 6,
      type: "file_change",
      data: {
        path: "ui/components/ai-elements/approval-card.tsx",
        op: "edit",
        diff: "@@ -1 +1 @@\n-old\n+new",
      },
    },
    {
      seq: 7,
      type: "input_required",
      data: {
        request_id: "req-1",
        kind: "command",
        command: "go test ./...",
      },
    },
    {
      seq: 8,
      type: "input_response",
      data: { request_id: "req-1", decision: "approve" },
    },
    {
      seq: 9,
      type: "subagent",
      data: { name: "Code Reviewer", status: "completed", text: "LGTM" },
    },
    {
      seq: 10,
      type: "error",
      data: { message: "rate limited" },
    },
  ];
  events.forEach((e) => foldEvent(rows, e));

  const reasoning = [...rows.values()].find((f) => f.type === "reasoning");
  assert.equal(reasoning?.data.text, "Step 1. Step 2.");

  const todo = rows.get("tool:todo-1");
  assert.equal(Array.isArray((todo?.data.input as { todos?: unknown[] })?.todos), true);

  const subTool = rows.get("tool:sub-1");
  assert.equal(subTool?.data.output, "No blockers");
  assert.equal(subTool?.data.status, "completed");

  const fileChange = [...rows.values()].find((f) => f.type === "file_change");
  assert.equal(fileChange?.data.path, "ui/components/ai-elements/approval-card.tsx");
  assert.equal(fileChange?.data.diff, "@@ -1 +1 @@\n-old\n+new");

  const req = [...rows.values()].find((f) => f.type === "input_required");
  const res = [...rows.values()].find((f) => f.type === "input_response");
  assert.equal(req?.data.request_id, "req-1");
  assert.equal(res?.data.decision, "approve");

  const subEvent = [...rows.values()].find((f) => f.type === "subagent");
  assert.equal(subEvent?.data.name, "Code Reviewer");
  assert.equal(subEvent?.data.text, "LGTM");

  const errEvent = [...rows.values()].find((f) => f.type === "error");
  assert.equal(errEvent?.data.message, "rate limited");
});

test("replaces plan and file_change entries in place by canonical key", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, {
    seq: 1,
    type: "plan",
    data: { key: "plan", entries: [{ content: "A", status: "pending" }] },
  });
  foldEvent(rows, {
    seq: 2,
    type: "plan",
    data: { key: "plan", entries: [{ content: "A", status: "in_progress" }] },
  });
  foldEvent(rows, {
    seq: 3,
    type: "plan",
    data: { key: "plan", entries: [{ content: "A", status: "completed" }] },
  });
  assert.equal(rows.size, 1);
  assert.equal(rows.get("plan")?.data.entries?.[0].status, "completed");

  foldEvent(rows, {
    seq: 4,
    type: "file_change",
    data: { path: "calc.py", op: "create", diff: "+add" },
  });
  foldEvent(rows, {
    seq: 5,
    type: "file_change",
    data: { path: "calc.py", op: "edit", diff: "+add\n+mul" },
  });
  assert.equal(rows.size, 2);
  assert.equal(rows.get("file:calc.py")?.data.op, "edit");
  assert.equal(rows.get("file:calc.py")?.data.diff, "+add\n+mul");
});

test("folds canonical subagent events by id and omits absent token counts", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, {
    seq: 1,
    type: "subagent",
    data: { id: "sa-1", name: "Audit ops.py", status: "running", task: "Check edge cases" },
  });
  foldEvent(rows, {
    seq: 2,
    type: "subagent",
    data: { id: "sa-1", name: "Audit ops.py", status: "completed", response: "All clear" },
  });
  assert.equal(rows.size, 1);
  const sa = rows.get("subagent:sa-1");
  assert.equal(sa?.data.status, "completed");
  assert.equal(sa?.data.task, "Check edge cases");
  assert.equal(sa?.data.response, "All clear");
  assert.equal(sa?.data.inputTokens, undefined);
  assert.equal(sa?.data.outputTokens, undefined);
  assert.equal(sa?.data.cachedTokens, undefined);
});

test("keeps streaming message chunks joined across interleaved log events", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, { seq: 1, type: "message", data: { text: "Created `math" } });
  foldEvent(rows, { seq: 2, type: "message", data: { text: "_util" } });
  foldEvent(rows, { seq: 3, type: "log", data: { stream: "stderr", text: "debug line" } });
  foldEvent(rows, { seq: 4, type: "message", data: { text: ".py` with `double(x)`." } });
  const msgs = [...rows.values()].filter((f) => f.type === "message");
  assert.equal(msgs.length, 1);
  assert.equal(msgs[0].data.text, "Created `math_util.py` with `double(x)`.");
});

test("preserves tool_call seq across parallel tool_result and detached input_required", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, { seq: 162, type: "tool_call", data: { id: "t1", name: "read" } });
  foldEvent(rows, { seq: 166, type: "tool_call", data: { id: "t2", name: "grep" } });
  foldEvent(rows, {
    seq: 168,
    type: "input_required",
    data: { request_id: "0", kind: "permission", toolCall: { title: "/run/buddy/skills" } },
  });
  foldEvent(rows, { seq: 169, type: "tool_result", data: { id: "t1", status: "completed", output: "ok" } });
  foldEvent(rows, { seq: 173, type: "status", data: { phase: "waiting_for_input_detached", request_id: "0" } });

  assert.equal(rows.get("tool:t1")?.seq, 162);
  assert.equal(rows.get("tool:t1")?.data.status, "completed");
  assert.equal(rows.get("input:0")?.type, "input_required");
  assert.equal(rows.get("status")?.data.phase, "waiting_for_input_detached");
  assert.equal(isWaitingPhase("waiting_for_input_detached"), true);
  assert.equal(isTerminalPhase("waiting_for_input_detached"), false);
});

test("normalizes numeric request_id, deduplicates input_required, and extracts nested target", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, {
    seq: 10,
    type: "input_required",
    data: {
      request_id: 7 as unknown as string,
      kind: "permission",
      toolCall: {
        title: "/run/buddy/skills",
        rawInput: { filepath: "/run/buddy/skills/manifest.json" },
      },
    },
  });
  foldEvent(rows, {
    seq: 11,
    type: "input_required",
    data: { request_id: "7", kind: "permission", command: "cat /run/buddy/skills/manifest.json" },
  });
  assert.equal([...rows.values()].filter((f) => f.type === "input_required").length, 1);
  assert.equal(rows.get("input:7")?.data.request_id, "7");
  assert.equal(
    inputTargetLabel(rows.get("input:7")!.data),
    "cat /run/buddy/skills/manifest.json",
  );
  foldEvent(rows, { seq: 12, type: "input_response", data: { request_id: "7", decision: "approve" } });
  assert.equal(answeredInputIDs([...rows.entries()]).has("7"), true);
});

test("re-emitted request_id after cold resume stays unanswered until a newer response arrives", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, { seq: 43, type: "input_required", data: { request_id: "0", kind: "permission" } });
  assert.equal(isInputAnswered(rows.get("input:0")!, lastInputResponseSeqs([...rows.entries()])), false);

  foldEvent(rows, { seq: 48, type: "input_response", data: { request_id: "0", option_id: "always" } });
  assert.equal(isInputAnswered(rows.get("input:0")!, lastInputResponseSeqs([...rows.entries()])), true);

  // Cold resume restarts RPC counter at "0" -> seq 56 must be treated as a new unanswered prompt.
  foldEvent(rows, { seq: 56, type: "input_required", data: { request_id: "0", kind: "permission" } });
  assert.equal(isInputAnswered(rows.get("input:0")!, lastInputResponseSeqs([...rows.entries()])), false);

  foldEvent(rows, { seq: 62, type: "input_response", data: { request_id: "0", decision: "approve" } });
  assert.equal(isInputAnswered(rows.get("input:0")!, lastInputResponseSeqs([...rows.entries()])), true);
});

test("preserves whitespace-only text chunks instead of stringifying JSON", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, { seq: 1, type: "message", data: { content: { type: "text", text: "Checks run" } } });
  foldEvent(rows, { seq: 2, type: "message", data: { content: { type: "text", text: "\n\n" } } });
  foldEvent(rows, { seq: 3, type: "message", data: { content: { type: "text", text: "passed for" } } });
  foldEvent(rows, { seq: 4, type: "message", data: { content: { type: "text", text: " " } } });
  foldEvent(rows, { seq: 5, type: "message", data: { content: { type: "text", text: "18 posts" } } });
  const msgs = [...rows.values()].filter((f) => f.type === "message");
  assert.equal(msgs.length, 1);
  assert.equal(msgs[0].data.text, "Checks run\n\npassed for 18 posts");
});

test("keeps the first event timestamp and latest end timestamp while folding", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, {
    seq: 1,
    type: "reasoning",
    data: { text: "Look " },
    ts: "2026-12-28T18:00:00.000Z",
  });
  foldEvent(rows, {
    seq: 2,
    type: "reasoning",
    data: { text: "closer" },
    ts: "2026-12-28T18:00:07.000Z",
  });
  const reasoning = [...rows.values()].find((frame) => frame.type === "reasoning");
  assert.equal(reasoning?.ts, "2026-12-28T18:00:00.000Z");
  assert.equal(reasoning?.endedTs, "2026-12-28T18:00:07.000Z");
  assert.equal(reasoning?.data.text, "Look closer");
});

test("treats empty-string tool_result status as completed unless delta is set", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, { seq: 1, type: "tool_call", data: { id: "w1", name: "write", status: "in_progress" } });
  foldEvent(rows, { seq: 2, type: "tool_result", data: { id: "w1", status: "", output: "ok" } });
  assert.equal(rows.get("tool:w1")?.data.status, "completed");

  foldEvent(rows, { seq: 3, type: "tool_call", data: { id: "w2", name: "write", status: "in_progress" } });
  foldEvent(rows, { seq: 4, type: "tool_result", data: { id: "w2", status: "", delta: true, output: "part" } });
  assert.equal(rows.get("tool:w2")?.data.status, "running");
});

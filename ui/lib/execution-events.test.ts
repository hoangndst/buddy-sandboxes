import assert from "node:assert/strict";
import test from "node:test";
import { foldEvent, normalizeEvent, type Frame } from "./execution-events.ts";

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

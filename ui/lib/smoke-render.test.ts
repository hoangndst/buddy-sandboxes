import test from "node:test";
import assert from "node:assert/strict";
import {
  eventText,
  foldEvent,
  isInputAnswered,
  isTerminalPhase,
  isWaitingPhase,
  lastInputResponseSeqs,
  type Frame,
} from "./execution-events.ts";
import {
  activitySteps,
  eventSources,
  eventSuites,
  fileTree,
} from "./ai-elements.ts";

const JSON_LEAK_RE = /\{\s*"text"\s*:|"type"\s*:\s*"text"|\[object Object\]/;

function assertNoLeak(value: string, context: string) {
  assert.doesNotMatch(value, JSON_LEAK_RE, `Unexpected leaked markup in ${context}: ${value}`);
}

test("smoke: eventText handles empty, whitespace, nested, and nullish values", () => {
  assert.equal(eventText(""), "");
  assert.equal(eventText(" "), " ");
  assert.equal(eventText("\n\n"), "\n\n");
  assert.equal(eventText({ type: "text", text: "" }), "");
  assert.equal(eventText({ type: "text", text: " " }), " ");
  assert.equal(eventText({ type: "text", text: "\n\n" }), "\n\n");
  assert.equal(eventText({ content: { type: "text", text: " " } }), " ");
  assert.equal(eventText({ content: { type: "text", text: "\n" } }), "\n");
  assert.equal(eventText(null), "null");
  assert.equal(eventText(undefined), "");
  assertNoLeak(eventText({ type: "text", text: "\n\n" }), "newline block");
});

test("smoke: streamed ACP markdown with headings, tables, and code fences has zero JSON leaks", () => {
  const chunks = [
    "Showcase run complete",
    "\n\n",
    "| Component | File | Status |",
    "\n",
    "| --- | --- | --- |",
    "\n",
    "| Calc |",
    " ",
    "`ops.py`",
    " ",
    "| Pass |",
    "\n\n",
    "```python",
    "\n",
    "from calc import add, div, mean",
    "\n\n",
    "print(add(1, 2))",
    "\n",
    "```",
  ];
  const rows = new Map<string, Frame>();
  chunks.forEach((text, i) => {
    foldEvent(rows, {
      seq: i + 1,
      type: "message",
      data: { content: { type: "text", text } },
    });
  });
  const messages = [...rows.values()].filter((f) => f.type === "message");
  assert.equal(messages.length, 1);
  const rendered = messages[0].data.text ?? "";
  assertNoLeak(rendered, "streamed markdown");
  assert.equal(rendered, chunks.join(""));
});

test("smoke: empty final snapshot preserves previously streamed message", () => {
  const rows = new Map<string, Frame>();
  foldEvent(rows, { seq: 1, type: "message", data: { text: "Hello " } });
  foldEvent(rows, { seq: 2, type: "message", data: { text: "world" } });
  foldEvent(rows, { seq: 3, type: "message", data: { final: true, text: "" } });
  const msgs = [...rows.values()].filter((f) => f.type === "message");
  assert.equal(msgs.length, 1);
  assert.equal(msgs[0].data.text, "Hello world");
});

test("smoke: full multi-element showcase turn folds cleanly without leaks", () => {
  const rows = new Map<string, Frame>();
  const frames: Frame[] = [
    { seq: 1, type: "status", data: { phase: "running" } },
    {
      seq: 2,
      type: "plan",
      data: {
        entries: [
          { content: "Inspect workspace", status: "in_progress" },
          { content: "Build calc", status: "pending" },
        ],
      },
    },
    { seq: 3, type: "reasoning", data: { content: { type: "text", text: "Checking " } } },
    { seq: 4, type: "reasoning", data: { content: { type: "text", text: " " } } },
    { seq: 5, type: "reasoning", data: { content: { type: "text", text: "files" } } },
    { seq: 6, type: "tool_call", data: { id: "tc-1", name: "read", input: { path: "/workspace/a.py" } } },
    { seq: 7, type: "tool_result", data: { id: "tc-1", output: "ok", status: "completed" } },
    {
      seq: 8,
      type: "file_change",
      data: { path: "showcase/calc/ops.py", op: "create", diff: "+def add(a, b): return a + b" },
    },
    {
      seq: 9,
      type: "subagent",
      data: { id: "sa-1", name: "Audit edge cases", status: "running", task: "Check NaN and zero" },
    },
    {
      seq: 10,
      type: "subagent",
      data: { id: "sa-1", name: "Audit edge cases", status: "completed", response: "Looks safe" },
    },
    {
      seq: 11,
      type: "input_required",
      data: {
        request_id: "perm-1",
        kind: "permission",
        toolCall: { title: "Run git status" },
        options: [{ optionId: "allow_once", name: "Allow once", kind: "allow_once" }],
      },
    },
    { seq: 12, type: "input_response", data: { request_id: "perm-1", option_id: "allow_once" } },
    { seq: 13, type: "warning", data: { message: { type: "text", text: "Event limit approaching" } as unknown as string } },
    { seq: 14, type: "error", data: { error: { type: "text", text: "Non-fatal warning" } as unknown as string } },
    { seq: 15, type: "stack_trace", data: { stack: { type: "text", text: "Traceback line 1" } } },
    {
      seq: 16,
      type: "test_results",
      data: {
        suites: [
          {
            name: "test_ops",
            tests: [
              { name: "test_add", status: "passed" },
              { name: "test_div_zero", status: "failed", error: "ZeroDivisionError" },
              { name: "test_skip", status: "skipped" },
            ],
          },
        ],
      },
    },
    {
      seq: 17,
      type: "sources",
      data: {
        sources: [
          { url: "https://example.com/docs", title: "Docs" },
          { url: "javascript:alert(1)", title: "Evil" },
        ],
      },
    },
    { seq: 18, type: "status", data: { phase: "finished" } },
  ];

  for (const frame of frames) foldEvent(rows, frame);

  // Reasoning preserved whitespace
  const reasoning = [...rows.values()].find((f) => f.type === "reasoning");
  assert.equal(reasoning?.data.text, "Checking  files");
  assertNoLeak(reasoning?.data.text ?? "", "reasoning");

  // Tool result folded into tool_call
  assert.equal(rows.get("tool:tc-1")?.data.status, "completed");

  // File tree builds nested nodes
  const tree = fileTree(
    [...rows.values()]
      .filter((f) => f.type === "file_change")
      .map((f) => ({ path: f.data.path!, diff: f.data.diff, operation: f.data.op })),
  );
  assert.equal(tree[0].name, "showcase");

  // Approval answered cleanly
  const respSeqs = lastInputResponseSeqs([...rows.entries()]);
  assert.equal(isInputAnswered(rows.get("input:perm-1")!, respSeqs), true);

  // Object payloads render cleanly via eventText without [object Object]
  const warning = [...rows.values()].find((f) => f.type === "warning");
  const error = [...rows.values()].find((f) => f.type === "error");
  const stack = [...rows.values()].find((f) => f.type === "stack_trace");
  assert.equal(eventText(warning?.data.message), "Event limit approaching");
  assert.equal(eventText(error?.data.error), "Non-fatal warning");
  assert.equal(eventText(stack?.data.stack), "Traceback line 1");
  assertNoLeak(eventText(warning?.data.message), "warning");
  assertNoLeak(eventText(error?.data.error), "error");
  assertNoLeak(eventText(stack?.data.stack), "stack_trace");

  // Sources filter dangerous URLs
  const sources = eventSources([...rows.values()].find((f) => f.type === "sources")?.data.sources);
  assert.equal(sources.length, 1);
  assert.equal(sources[0].url, "https://example.com/docs");

  // Test results parse mixed statuses
  const suites = eventSuites([...rows.values()].find((f) => f.type === "test_results")?.data.suites);
  assert.equal(suites[0].tests.length, 3);

  // Plan steps parse cleanly
  const plan = activitySteps(rows.get("plan")?.data.entries);
  assert.equal(plan.length, 2);

  // Terminal & waiting phases
  assert.equal(isTerminalPhase(rows.get("status")?.data.phase), true);
  assert.equal(isWaitingPhase("waiting_for_input_detached"), true);
});

import { utf8Bytes } from "./bytes.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { agentTextError, agentTextPayload, filterMemories, keepLineBreaks, memoryDraft, memoryPath, memoryPayload, pinnedUsage, upsertMemory, validateMemory, withKind, type AgentMemory } from "./agent-context.ts";

const memory = (patch: Partial<AgentMemory>): AgentMemory => ({ id: "m", key: "k", content: "hello", kind: "fact", pinned: true, ...patch });

test("counts UTF-8 bytes", () => {
  assert.equal(utf8Bytes("é"), 2);
  assert.equal(utf8Bytes("🦊"), 4);
});

test("keeps single line breaks outside code fences", () => {
  assert.equal(keepLineBreaks("a\nb\n\nc\n```\nx\ny\n```"), "a  \nb\n\nc\n```\nx\ny\n```");
});

test("sends only changed agent text on edit", () => {
  const legacy = { systemPrompt: "x".repeat(9000), identity: "calm" };
  assert.deepEqual(agentTextPayload(legacy, "calm ", legacy.systemPrompt), {});
  assert.equal(agentTextError(legacy, "calm", legacy.systemPrompt), "");
  assert.deepEqual(agentTextPayload(legacy, "", legacy.systemPrompt), { identity: "" });
  assert.deepEqual(agentTextPayload(undefined, " calm ", ""), { identity: "calm" });
  assert.match(agentTextError(undefined, "é".repeat(1025), ""), /Identity/);
});

test("filters facts and preferences together", () => {
  const list = [memory({ kind: "fact" }), memory({ kind: "preference" }), memory({ kind: "user" })];
  assert.equal(filterMemories(list, "fact").length, 2);
  assert.equal(filterMemories(list, "all").length, 3);
});

test("budgets pinned bytes per slot and scope", () => {
  const list = [memory({ key: "a" }), memory({ key: "b", kind: "preference" }), memory({ key: "c", workspaceName: "ws" }), memory({ key: "d", pinned: false })];
  assert.equal(pinnedUsage(list, "").slots.fact, 10);
  assert.equal(pinnedUsage(list, "ws").total, 5);
  assert.equal(pinnedUsage(list, "", "a").total, 5);
});

test("topics are never pinned and every field is sent", () => {
  const draft = withKind({ ...memoryDraft(), key: "a", content: " b " }, "topic");
  assert.deepEqual(memoryPayload({ ...draft, pinned: true }), { workspaceName: "", key: "a", content: "b", summary: "", kind: "topic", pinned: false });
  assert.equal(withKind(draft, "user").pinned, true);
});

test("validates keys, duplicates, and budgets", () => {
  const list = [memory({ key: "a", content: "x".repeat(2000) })];
  const draft = { ...memoryDraft(), key: "b", content: "y".repeat(100) };
  assert.match(validateMemory(draft, list, false).budgetError, /48 pinned bytes/);
  assert.equal(validateMemory({ ...draft, pinned: false }, list, false).valid, true);
  assert.match(validateMemory({ ...draft, key: "a" }, list, false).keyError, /already exists/);
  assert.equal(validateMemory({ ...draft, key: "a" }, list, true).valid, true);
  assert.ok(validateMemory({ ...draft, key: "_a" }, list, false).keyError);
});

test("derived summaries follow edits and custom ones are kept", () => {
  assert.equal(memoryDraft(memory({ content: "# Use <b>", summary: "Use &lt;b&gt;" })).summary, "");
  assert.equal(memoryDraft(memory({ summary: "Custom" })).summary, "Custom");
});

test("upserts in API order and scopes delete paths", () => {
  const list = upsertMemory([memory({ key: "a", pinned: false }), memory({ key: "c" })], memory({ key: "b" }));
  assert.deepEqual(list.map((item) => item.key), ["b", "c", "a"]);
  assert.equal(memoryPath("x", { key: "k", workspaceName: "my ws" }), "agents/x/memories/k?workspace=my%20ws");
});

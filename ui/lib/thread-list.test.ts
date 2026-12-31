import assert from "node:assert/strict";
import test from "node:test";
import { activeThreadCounts, isComplete, oversizedBatch, readThreadView, selectedThreadAgent, sliceThreads, sortAgentsByActivity, threadPagePath, threadViewHref, toThreadBatch, threadTitleError, withRename, markThreadListStale, takeThreadListStale, withRenames } from "./thread-list.ts";

const thread = (id: string, agentId: string, status = "active", updatedAt = "2026-01-01T00:00:00Z") => ({ id, title: `Title ${id}`, agentId, status, updatedAt });

test("thread views round-trip through the URL and ignore bad values", () => {
  assert.equal(threadViewHref({ agentId: "a", status: "active", page: 1 }), "/threads?agent=a");
  const view = { agentId: "a", status: "archived" as const, page: 3 };
  assert.deepEqual(readThreadView(Object.fromEntries(new URL(threadViewHref(view), "http://x").searchParams)), view);
  assert.deepEqual(readThreadView({ agent: ["a"], status: "nope", page: "-2" }), { agentId: "", status: "active", page: 1 });
});

test("one complete batch serves every agent, status, search, and page", () => {
  const threads = [...Array.from({ length: 25 }, (_, i) => thread(`a${i}`, "a")), thread("old", "a", "archived"), thread("b1", "b")];
  assert.equal(sliceThreads(threads, { agentId: "a", status: "active", page: 2 }).threads.length, 5);
  assert.equal(sliceThreads(threads, { agentId: "a", status: "all", page: 1 }).total, 26);
  assert.deepEqual(sliceThreads(threads, { agentId: "a", status: "active", page: 1 }, "A24").threads.map((t) => t.id), ["a24"]);
  assert.deepEqual([...activeThreadCounts(threads)], [["a", 25], ["b", 1]]);
});

test("partial batches are detected and paged by the API", () => {
  assert.equal(isComplete(toThreadBatch({ threads: null })), true);
  assert.equal(isComplete(toThreadBatch({ threads: [thread("1", "a")], total: 101 })), false);
  assert.equal(threadPagePath({ agentId: "a", status: "archived", page: 2 }), "threads?agentId=a&status=archived&limit=20&offset=20");
  assert.equal(threadPagePath({ agentId: "a", status: "all", page: 1 }), "threads?agentId=a&limit=20&offset=0");
});

test("recently used agents sort first", () => {
  const agents = [{ id: "a", name: "A" }, { id: "b", name: "B" }, { id: "c", name: "0" }];
  const sorted = sortAgentsByActivity(agents, [thread("1", "a"), thread("2", "b", "active", "2026-02-01T00:00:00Z")]);
  assert.deepEqual(sorted.map((agent) => agent.id), ["b", "a", "c"]);
});

test("agents with more threads than one batch holds skip the batch", () => {
  assert.equal(oversizedBatch(undefined), undefined);
  assert.equal(oversizedBatch(100), undefined);
  const batch = oversizedBatch(101);
  assert.ok(batch && !isComplete(batch));
});

test("the selected agent falls back to the first one", () => {
  const agents = [{ id: "a" }, { id: "b" }];
  assert.equal(selectedThreadAgent(agents, "b")?.id, "b");
  assert.equal(selectedThreadAgent(agents, "")?.id, "a");
  assert.equal(selectedThreadAgent(agents, "missing")?.id, "a");
  assert.equal(selectedThreadAgent([], "a"), undefined);
});

test("thread titles are limited by UTF-8 bytes", () => {
  assert.equal(threadTitleError(` ${"a".repeat(120)} `), "");
  assert.equal(threadTitleError("a".repeat(121)), "Remove 1 character.");
  assert.match(threadTitleError("é".repeat(61)), /too long/);
});

test("renames apply only to older copies", () => {
  const known = new Map([["2", { title: "New", updatedAt: "2026-01-02T00:00:00Z" }]]);
  const list = [thread("1", "a"), thread("2", "a")];
  assert.equal(withRename(thread("2", "a", "active", "2026-01-03T00:00:00Z"), known).title, "Title 2");
  assert.deepEqual(withRenames(list, known, true).map((item) => item.title), ["New", "Title 1"]);
  assert.deepEqual(withRenames(list, known, false).map((item) => item.title), ["Title 1", "New"]);
});

test("only a list restored from history reloads after a change", () => {
  const first = {};
  assert.equal(takeThreadListStale(first), false);
  markThreadListStale();
  const fresh = {};
  assert.equal(takeThreadListStale(fresh), false);
  assert.equal(takeThreadListStale(first), true);
  assert.equal(takeThreadListStale(first), false);
});

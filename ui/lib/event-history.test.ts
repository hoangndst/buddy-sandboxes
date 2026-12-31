import assert from "node:assert/strict";
import test from "node:test";
import { createHistoryCache, createLimiter } from "./event-history.ts";

test("limiter caps concurrency, serves the newest waiter, and drops aborted ones", async () => {
  const take = createLimiter(1);
  const open = new AbortController().signal;
  const release = await take(open);
  const order: string[] = [];
  void take(open).then((done) => { order.push("old"); done(); });
  const aborted = new AbortController();
  const dropped = take(aborted.signal);
  void take(open).then((done) => { order.push("new"); done(); });
  aborted.abort();
  await assert.rejects(dropped);
  assert.deepEqual(order, []);
  release();
  release();
  await new Promise((resolve) => setTimeout(resolve));
  assert.deepEqual(order, ["new", "old"]);
});

test("history cache evicts the least recently used entry", () => {
  const cache = createHistoryCache<number>(2);
  cache.set("a", 1);
  cache.set("b", 2);
  cache.get("a");
  cache.set("c", 3);
  assert.equal(cache.get("b"), undefined);
  assert.equal(cache.get("a"), 1);
  cache.clear();
  assert.equal(cache.get("a"), undefined);
});

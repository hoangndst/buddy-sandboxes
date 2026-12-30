import assert from "node:assert/strict";
import test from "node:test";
import { nextPageRetry } from "./page-retry.ts";

test("waits longer after each failure in a row and never more than 30 seconds", () => {
  let state = { count: 0, at: 0, delay: 0 };
  let now = 1_000_000;
  const delays = Array.from({ length: 6 }, () => {
    state = nextPageRetry(state, now);
    now += state.delay + 500;
    return state.delay;
  });
  assert.deepEqual(delays, [3000, 6000, 12_000, 24_000, 30_000, 30_000]);
});

test("starts again after a quiet minute", () => {
  assert.equal(nextPageRetry({ count: 5, at: 1_000_000 }, 1_060_001).delay, 3000);
});

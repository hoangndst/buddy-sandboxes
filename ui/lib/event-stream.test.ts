import assert from "node:assert/strict";
import test from "node:test";
import { createSlots, streamFailures } from "./event-stream.ts";

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

test("runs a bounded number of jobs at once and the last turn first", async () => {
  const take = createSlots(2);
  const { signal } = new AbortController();
  const started: number[] = [];
  const releases = new Map<number, () => void>();
  for (let turn = 1; turn <= 5; turn++) void take(signal).then((release) => { started.push(turn); releases.set(turn, release); });
  await settle();
  assert.deepEqual(started, [1, 2]);
  releases.get(1)!();
  await settle();
  assert.deepEqual(started, [1, 2, 5]);
  releases.get(5)!();
  releases.get(2)!();
  await settle();
  assert.deepEqual(started, [1, 2, 5, 4, 3]);
});

test("a job that is cancelled in line does not take a slot", async () => {
  const take = createSlots(1);
  const page = new AbortController();
  const release = await take(new AbortController().signal);
  const cancelled = take(page.signal);
  page.abort();
  await assert.rejects(cancelled);
  await assert.rejects(take(page.signal));
  release();
  const next = await take(new AbortController().signal);
  next();
});

test("a quiet stream that the server ends every 10 minutes never runs out of retries", () => {
  let failures = 0;
  for (let close = 0; close < 18; close++) failures = streamFailures(failures, 10 * 60_000);
  assert.equal(failures, 1);
});

test("connections that fail at once still count up", () => {
  let failures = 0;
  for (let i = 0; i < 6; i++) failures = streamFailures(failures, 200);
  assert.equal(failures, 6);
  assert.equal(streamFailures(5, 40_000), 1);
});

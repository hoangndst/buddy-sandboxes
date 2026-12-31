import assert from "node:assert/strict";
import test from "node:test";
import { scheduleEditKey, startingDeadline, type Schedule } from "./schedule.ts";

test("clearing the deadline of an existing schedule sends 0", () => {
  assert.deepEqual(startingDeadline(120, true), { startingDeadlineSeconds: 120 });
  assert.deepEqual(startingDeadline(undefined, true), { startingDeadlineSeconds: 0 });
  assert.deepEqual(startingDeadline(undefined, false), {});
});

test("the edit key ignores runs and follows edits", () => {
  const schedule = { id: "s1", name: "Daily", updatedAt: "a" } as Schedule;
  assert.equal(scheduleEditKey({ ...schedule, updatedAt: "b", lastRunAt: "b" }), scheduleEditKey(schedule));
  assert.notEqual(scheduleEditKey({ ...schedule, name: "Weekly" }), scheduleEditKey(schedule));
});

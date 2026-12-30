import assert from "node:assert/strict";
import test from "node:test";
import { startingDeadline } from "./schedule.ts";

test("an emptied deadline is cleared on edit and left out on create", () => {
  assert.deepEqual(startingDeadline(300, true), { startingDeadlineSeconds: 300 });
  assert.deepEqual(startingDeadline(undefined, true), { startingDeadlineSeconds: 0 });
  assert.deepEqual(startingDeadline(undefined, false), {});
});

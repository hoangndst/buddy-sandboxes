import assert from "node:assert/strict";
import test from "node:test";
import { shouldResumeSleepingThread } from "./thread-resume.ts";

test("resumes only a sleeping thread that already has a warm sandbox", () => {
  assert.equal(shouldResumeSleepingThread("sleeping", "sbx-thr-1"), true);
  assert.equal(shouldResumeSleepingThread("Sleeping", " sbx-thr-1 "), true);
  assert.equal(shouldResumeSleepingThread("sleeping", ""), false);
  assert.equal(shouldResumeSleepingThread("sleeping", null), false);
  for (const state of ["none", "idle_warm", "waking", "running_turn", "suspending", ""]) {
    assert.equal(shouldResumeSleepingThread(state, "sbx-thr-1"), false);
  }
});

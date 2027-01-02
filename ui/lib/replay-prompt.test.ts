import assert from "node:assert/strict";
import test from "node:test";
import { applyTaskKeys, isReplayPrompt, threadTaskKeysPath } from "./replay-prompt.ts";

test("hides a replay prompt by idempotency key or generated text", () => {
  assert.equal(isReplayPrompt({ idempotencyKey: "approval-replay:appr_1", prompt: "Continue" }), true);
  assert.equal(isReplayPrompt({ prompt: "The user approved your pending call to cloudflare:whoami and it has now executed." }), true);
  assert.equal(isReplayPrompt({ prompt: "  The user declined your pending approval (appr_1)." }), true);
  assert.equal(isReplayPrompt({ prompt: "check again", idempotencyKey: "54aed2dc-f3eb-44" }), false);
  assert.equal(isReplayPrompt({ prompt: "Please note: The user approved your pending call to nothing" }), false);
});

test("copies task idempotency keys onto matching turns", () => {
  const turns = applyTaskKeys(
    [{ taskId: "task-1", prompt: "hi" }, { taskId: "task-2", prompt: "The user approved your pending call to x" }],
    [{ id: "task-2", idempotencyKey: "approval-replay:appr_2" }],
  );
  assert.equal(turns[0]?.idempotencyKey, undefined);
  assert.equal(turns[1]?.idempotencyKey, "approval-replay:appr_2");
  assert.equal(threadTaskKeysPath("thr-1", 100), "tasks?threadId=thr-1&limit=100&offset=100");
});

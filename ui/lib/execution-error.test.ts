import assert from "node:assert/strict";
import test from "node:test";
import { describeExecutionError } from "./execution-error.ts";
import { executionOutcome, foldEvent, normalizeEvent, type Frame } from "./execution-events.ts";

const fold = (...events: Record<string, string>[]) => {
  const rows = new Map<string, Frame>();
  events.forEach((data, index) => foldEvent(rows, { seq: index + 1, type: "status", data }));
  return rows.get("status")!;
};

test("closing the stream keeps the failure before it", () => {
  const row = fold({ phase: "waking" }, { phase: "starting" }, { phase: "failed" }, { phase: "finished" });
  assert.equal(row.data.phase, "failed");
  assert.equal(row.progress?.stage, "starting");
  assert.equal(executionOutcome("running", row.progress), "failed");
});

test("an agent error survives verification and the end of the stream", () => {
  const row = fold({ phase: "running" }, { phase: "failed", error: "quota" }, { phase: "verifying" }, { phase: "failed" }, { phase: "finished" });
  assert.deepEqual(row.progress, { stage: "verifying", outcome: "failed", error: "quota" });
});

test("the execution status decides once it has settled", () => {
  const bare = fold({ phase: "running" }, { phase: "finished" });
  assert.equal(bare.data.phase, "finished");
  assert.equal(executionOutcome("failed", bare.progress), "failed");
  assert.equal(executionOutcome("running", bare.progress), "");
  const done = fold({ phase: "completed" }, { phase: "verifying" }, { phase: "finished" });
  assert.equal(executionOutcome("BudgetExceeded", done.progress), "BudgetExceeded");
  assert.equal(executionOutcome("running", fold({ phase: "failed" }, { phase: "waking" }).progress), "");
});

test("only tool events get an error flag", () => {
  assert.equal("is_error" in normalizeEvent({ seq: 1, type: "status", data: { phase: "finished" } }).data, false);
  assert.equal(normalizeEvent({ seq: 1, type: "tool_result", data: { exitCode: 2 } }).data.is_error, true);
});

test("long errors get a short summary and keep the full text", () => {
  const raw = 'write task specification: error sending request: Post "https://10.96.0.1:443/api/v1/namespaces/ns/pods/pod/exec?command=%2Fopt%2Fbuddy%2Fbin%2Fbuddy-runner&command=write-file&stdin=true": context deadline exceeded';
  const error = describeExecutionError(raw)!;
  assert.equal(error.summary, "Task inputs could not be copied into the sandbox. The request timed out.");
  assert.equal(error.details, raw);
  assert.match(error.formatted!, /^write task specification:\nerror sending request:\nPost /);
  assert.match(error.formatted!, /\n {2}\?command=\/opt\/buddy\/bin\/buddy-runner\n {2}&command=write-file/);
  assert.match(error.formatted!, /":\ncontext deadline exceeded$/);
});

test("short and unknown errors stay readable", () => {
  assert.equal(describeExecutionError("  "), undefined);
  assert.deepEqual(describeExecutionError("model not found"), { summary: "Model not found." });
  assert.deepEqual(describeExecutionError("execution total deadline exceeded"), { summary: "The execution ran out of time." });
  const unknown = describeExecutionError(`fetch model list: Get "https://example.com/${"a".repeat(100)}": EOF`)!;
  assert.equal(unknown.summary, "Fetch model list.");
  const long = describeExecutionError("word ".repeat(100))!;
  assert.ok(long.summary.length <= 161 && long.summary.endsWith("…"));
});

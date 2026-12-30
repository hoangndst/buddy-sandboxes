import assert from "node:assert/strict";
import test from "node:test";
import { isActiveStatus, statusPresentation, traceStatus } from "./status.ts";
import { sandboxDisplayStatus, sandboxIsChanging } from "./sandbox-status.ts";
test("execution, thread, and tool aliases share the same status presentation", () => {
  assert.deepEqual(
    statusPresentation("running_turn"),
    statusPresentation("running"),
  );
  assert.deepEqual(
    statusPresentation("output-available"),
    statusPresentation("completed"),
  );
  assert.deepEqual(
    statusPresentation("output-error"),
    statusPresentation("error"),
  );
  assert.equal(statusPresentation("Cancelled").tone, "destructive");
  assert.equal(traceStatus("waiting_for_input"), "pending");
  assert.equal(
    statusPresentation("waiting_for_input").label,
    "Waiting for input",
  );
});
test("parked executions remain active while their sandbox is asleep", () => {
  assert.equal(isActiveStatus("waiting_for_input_detached"), true);
  assert.equal(statusPresentation("waiting_for_input_detached").kind, "paused");
  assert.equal(isActiveStatus("completed"), false);
  assert.equal(
    sandboxDisplayStatus({ phase: "Running", suspensionPhase: "Suspended" }),
    "Sleeping",
  );
  assert.equal(
    sandboxDisplayStatus({ phase: "Running", suspensionPhase: "Resuming" }),
    "Waking",
  );
});
test("a sandbox page polls only while the status still changes", () => {
  const running = { phase: "Running", suspensionPhase: "None", suspend: false };
  assert.equal(sandboxIsChanging(running), false);
  assert.equal(sandboxIsChanging({ ...running, phase: "Pending" }), true);
  assert.equal(sandboxIsChanging({ ...running, suspend: true }), true);
  assert.equal(sandboxIsChanging({ ...running, suspend: true, suspensionPhase: "Suspending" }), true);
  assert.equal(sandboxIsChanging({ ...running, suspend: true, suspensionPhase: "Suspended" }), false);
  // Right after Wake the controller still reports the old phase.
  assert.equal(sandboxIsChanging({ ...running, suspensionPhase: "Suspended" }), true);
  assert.equal(sandboxIsChanging({ ...running, suspensionPhase: "Resuming" }), true);
  assert.equal(sandboxIsChanging({ phase: "Failed", suspensionPhase: "None", suspend: true }), false);
  assert.equal(sandboxIsChanging({ phase: "Succeeded" }), false);
});

import assert from "node:assert/strict";
import test from "node:test";
import { sandboxIsChanging } from "./sandbox-status.ts";

test("sandboxes change only during transitions", () => {
  assert.equal(sandboxIsChanging({ phase: "Pending" }), true);
  assert.equal(sandboxIsChanging({ phase: "Running", suspend: true, suspensionPhase: "None" }), true);
  assert.equal(sandboxIsChanging({ phase: "Running", suspend: false, suspensionPhase: "Suspended" }), true);
  assert.equal(sandboxIsChanging({ phase: "Running", suspend: false, suspensionPhase: "Resuming" }), true);
  assert.equal(sandboxIsChanging({ phase: "Running", suspend: false, suspensionPhase: "None" }), false);
  assert.equal(sandboxIsChanging({ phase: "Pending", suspend: true, suspensionPhase: "Suspended" }), false);
  assert.equal(sandboxIsChanging({ phase: "Failed", suspend: true }), false);
});

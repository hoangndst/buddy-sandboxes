import assert from "node:assert/strict";
import test from "node:test";
import { agentDeleteError, agentDeleteMessage, agentDeleteOutcome, applyAgentDelete } from "./agent-delete.ts";

test("describes each delete outcome", () => {
  assert.equal(agentDeleteOutcome(undefined), "unknown");
  assert.deepEqual(agentDeleteMessage({ status: "deleted", reason: "", suspendedSchedules: 2 }), { title: "Agent deleted" });
  assert.match(agentDeleteMessage({ status: "disabled", suspendedSchedules: 1 }).description ?? "", /1 schedule paused/);
  assert.match(agentDeleteMessage({ status: "disabled", suspendedSchedules: 3 }).description ?? "", /3 schedules paused/);
  assert.doesNotMatch(agentDeleteMessage({ status: "disabled", suspendedSchedules: 0 }).description ?? "", /paused/);
});

test("maps delete errors", () => {
  assert.equal(agentDeleteError(409, "Conflict: cannot delete agent while tasks are active"), "Cannot delete agent while tasks are active");
  assert.equal(agentDeleteError(500, "Get agent: connection refused"), "Internal server error");
  assert.equal(agentDeleteError(404, "Agent not found"), "Agent not found");
});

test("applies the outcome to a list", () => {
  const agents = [{ id: "a", enabled: true }, { id: "b", enabled: true }];
  assert.deepEqual(applyAgentDelete(agents, "a", "deleted"), [agents[1]]);
  assert.deepEqual(applyAgentDelete(agents, "a", "disabled"), [{ id: "a", enabled: false }, agents[1]]);
  assert.deepEqual(applyAgentDelete(agents, "a", "disabled", true), [agents[1]]);
});

import test from "node:test";
import assert from "node:assert/strict";
import { overviewPollInterval, sandboxCounts, workspaceStatus } from "./buddy-mood.ts";

const running = { name: "a", phase: "Running" };

test("workspaceStatus maps overview data to a mood", () => {
  assert.equal(workspaceStatus(null).mood, "lost");
  assert.equal(workspaceStatus({}).mood, "sleeping");
  assert.equal(workspaceStatus({ recentSandboxes: [running] }).mood, "idle");
  assert.equal(workspaceStatus({ recentSandboxes: [{ name: "b", phase: "Pending" }] }).mood, "waiting");
  assert.equal(workspaceStatus({ tasksActive: 1 }).mood, "working");
  assert.equal(workspaceStatus({ tasksActive: 5 }).mood, "busy");
  const failed = { name: "c", phase: "Failed" };
  assert.deepEqual(workspaceStatus({ recentSandboxes: [failed] }), { mood: "worried", title: "c failed", href: "/sandboxes/c" });
  assert.equal(workspaceStatus({ tasksActive: 3, recentSandboxes: [failed] }).mood, "working");
});

test("sleeping sandboxes do not count as running", () => {
  const asleep = { name: "d", phase: "Running", suspensionPhase: "Suspended" };
  assert.deepEqual(sandboxCounts({ sandboxesTotal: 2, sandboxesRunning: 2, recentSandboxes: [running, asleep] }), { total: 2, running: 1 });
  assert.deepEqual(sandboxCounts({ sandboxesTotal: 20, sandboxesRunning: 7, recentSandboxes: [running] }), { total: 20, running: 7 });
  assert.equal(workspaceStatus({ recentSandboxes: [{ name: "e", phase: "Running", suspend: true }] }).mood, "sleeping");
});

test("overview polling follows activity and backs off after errors", () => {
  const failed = { name: "c", phase: "Failed" };
  assert.equal(overviewPollInterval({ recentSandboxes: [failed] }, 0), 120_000);
  assert.equal(overviewPollInterval({ tasksActive: 1, recentSandboxes: [failed] }, 0), 30_000);
  assert.equal(overviewPollInterval({ recentSandboxes: [{ name: "b", phase: "Pending" }] }, 0), 30_000);
  assert.deepEqual([1, 2, 3, 9].map((n) => overviewPollInterval(null, n)), [30_000, 60_000, 120_000, 300_000]);
});

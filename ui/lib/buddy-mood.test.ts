import assert from "node:assert/strict";
import { test } from "node:test";
import { systemSnapshot, systemStatus, type SystemSnapshot } from "./buddy-mood.ts";

const calm: SystemSnapshot = { sandboxes: 4, running: 0, pending: 0, activeTasks: 0, failed: [] };
const mood = (change: Partial<SystemSnapshot>) => systemStatus({ ...calm, ...change }).mood;

test("the mood follows the most urgent state", () => {
  assert.equal(systemStatus(null).mood, "lost");
  assert.equal(mood({ failed: ["a"], activeTasks: 9, running: 2 }), "worried");
  assert.equal(mood({ activeTasks: 9, pending: 1 }), "busy");
  assert.equal(mood({ activeTasks: 1, pending: 1 }), "working");
  assert.equal(mood({ pending: 1, running: 2 }), "waiting");
  assert.equal(mood({ running: 2 }), "idle");
  assert.equal(mood({}), "sleeping");
});

test("the text names the problem and links to it", () => {
  const one = systemStatus({ ...calm, failed: ["spike / 1"] });
  assert.equal(one.title, "spike / 1 failed");
  assert.equal(one.href, "/sandboxes/spike%20%2F%201");
  assert.equal(systemStatus({ ...calm, failed: ["a", "b"] }).title, "2 sandboxes failed");
  assert.equal(systemStatus({ ...calm, sandboxes: 1, running: 1, activeTasks: 1 }).title, "1 task in progress");
  assert.equal(systemStatus({ ...calm, sandboxes: 1, running: 1 }).detail, "1 of 1 sandbox running");
});

test("a snapshot counts sleeping sandboxes as not running", () => {
  const recentSandboxes = [
    { name: "a", phase: "Running" },
    { name: "b", phase: "Running", suspensionPhase: "Suspended" },
    { name: "c", phase: "Failed" },
    { name: "d", phase: "Pending" },
  ];
  assert.deepEqual(systemSnapshot({ sandboxesTotal: 4, sandboxesRunning: 2, tasksActive: 1, recentSandboxes }), {
    sandboxes: 4, running: 1, pending: 1, activeTasks: 1, failed: ["c"],
  });
  assert.equal(systemSnapshot({ sandboxesTotal: 40, sandboxesRunning: 12, recentSandboxes }).running, 12);
});

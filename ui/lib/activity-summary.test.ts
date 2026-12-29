import assert from "node:assert/strict";
import test from "node:test";
import {
  activitySummaryTitle,
  formatActivityDuration,
  frameDurationSeconds,
  groupActivityRuns,
  isTurnActivityType,
  turnDurationSeconds,
} from "./activity-summary.ts";
import type { Frame } from "./execution-events.ts";

test("formats compact activity durations without punctuation marks", () => {
  assert.equal(formatActivityDuration(0.4), "<1s");
  assert.equal(formatActivityDuration(12), "12s");
  assert.equal(formatActivityDuration(124), "2m 4s");
  assert.equal(formatActivityDuration(3724), "1h 2m 4s");
});

test("reads reasoning duration from explicit fields or event timestamps", () => {
  const timed: Frame = {
    seq: 1,
    type: "reasoning",
    data: { text: "plan" },
    ts: "2026-12-28T18:00:00.000Z",
    endedTs: "2026-12-28T18:00:12.000Z",
  };
  assert.equal(frameDurationSeconds(timed), 12);
  assert.equal(
    frameDurationSeconds({
      seq: 2,
      type: "reasoning",
      data: { durationMs: 4500 },
    }),
    4.5,
  );
  assert.equal(
    frameDurationSeconds({
      seq: 3,
      type: "reasoning",
      data: { durationSeconds: 8 },
    }),
    8,
  );
  assert.equal(
    frameDurationSeconds({ seq: 4, type: "reasoning", data: { text: "x" } }),
    undefined,
  );
});

test("turn duration spans the first and last event timestamps", () => {
  const frames: Frame[] = [
    {
      seq: 1,
      type: "reasoning",
      data: {},
      ts: "2026-12-28T18:00:00.000Z",
      endedTs: "2026-12-28T18:00:05.000Z",
    },
    {
      seq: 2,
      type: "tool_call",
      data: {},
      ts: "2026-12-28T18:00:06.000Z",
      endedTs: "2026-12-28T18:00:20.000Z",
    },
  ];
  assert.equal(turnDurationSeconds(frames), 20);
  assert.equal(turnDurationSeconds([{ seq: 1, type: "tool_call", data: {} }]), undefined);
});

test("summary titles use duration and step count", () => {
  assert.equal(
    activitySummaryTitle({ running: true, stepCount: 3 }),
    "Working, 3 steps",
  );
  assert.equal(
    activitySummaryTitle({
      running: false,
      stepCount: 4,
      durationSeconds: 124,
      failedCount: 1,
    }),
    "Worked for 2m 4s, 4 steps, 1 failed",
  );
  assert.equal(
    activitySummaryTitle({ running: false, stepCount: 1 }),
    "1 step",
  );
  assert.equal(isTurnActivityType("reasoning"), true);
  assert.equal(isTurnActivityType("message"), false);
});

test("groups each stretch of work between the messages it belongs to", () => {
  const rows = [
    { type: "reasoning" },
    { type: "tool_call" },
    { type: "status", hidden: true },
    { type: "message" },
    { type: "reasoning" },
    { type: "tool_call" },
    { type: "message" },
  ];
  assert.deepEqual(
    groupActivityRuns(
      rows,
      (row) => isTurnActivityType(row.type),
      (row) => row.hidden === true,
    ),
    [
      {
        kind: "activity",
        items: [{ type: "reasoning" }, { type: "tool_call" }],
      },
      { kind: "item", item: { type: "message" } },
      {
        kind: "activity",
        items: [{ type: "reasoning" }, { type: "tool_call" }],
      },
      { kind: "item", item: { type: "message" } },
    ],
  );
});

import assert from "node:assert/strict";
import test from "node:test";
import { toolDisplayName } from "./tool-label.ts";

test("normalizes Codex, OpenCode, and Hermes platform tool names", () => {
  assert.deepEqual(toolDisplayName("buddy_platform.search_tools"), {
    label: "buddy-platform / search_tools",
    raw: "buddy_platform.search_tools",
  });
  assert.deepEqual(toolDisplayName("buddy-platform_search_tools"), {
    label: "buddy-platform / search_tools",
    raw: "buddy-platform_search_tools",
  });
  assert.deepEqual(
    toolDisplayName("mcp__editor_buddy_platform_a1b2c3__search_tools"),
    {
      label: "buddy-platform / search_tools",
      raw: "mcp__editor_buddy_platform_a1b2c3__search_tools",
    },
  );
});

test("leaves ordinary tool names unchanged", () => {
  assert.deepEqual(toolDisplayName("read"), { label: "read", raw: "read" });
  assert.deepEqual(toolDisplayName("  "), { label: "", raw: "" });
});

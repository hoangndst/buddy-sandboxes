import assert from "node:assert/strict";
import test from "node:test";
import { resolveHarnessProvider } from "./harness-provider.ts";

test("uses configured provider metadata for custom harnesses", () => {
  const harnesses = [
    { id: "harness-custom-anth", provider: "anthropic" },
    { id: "harness-custom-flex", provider: "" },
    { id: "harness-custom-openai", provider: "OpenAI" },
  ];

  assert.equal(resolveHarnessProvider("harness-custom-anth", harnesses), "anthropic");
  assert.equal(resolveHarnessProvider("harness-custom-flex", harnesses), "");
  assert.equal(resolveHarnessProvider("harness-custom-openai", harnesses), "openai");
});

test("falls back only for known built-in harnesses when metadata is absent", () => {
  assert.equal(resolveHarnessProvider("codex"), "openai");
  assert.equal(resolveHarnessProvider("claude"), "anthropic");
  assert.equal(resolveHarnessProvider("claude-code"), "anthropic");
  assert.equal(resolveHarnessProvider("opencode"), "");
  assert.equal(resolveHarnessProvider("hermes"), "");
  assert.equal(resolveHarnessProvider("shell"), "");
  assert.equal(resolveHarnessProvider("harness-123456"), "");
});

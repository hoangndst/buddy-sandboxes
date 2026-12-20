import assert from "node:assert/strict";
import test from "node:test";
import { formatApiModeLabel, resolveApiModeCompatibility } from "./api-mode-compat.ts";

test("detects incompatible harness and discovered chat-only credential", () => {
  const result = resolveApiModeCompatibility({
    harnessSupported: ["responses"],
    harnessPreferred: "responses",
    credentialApiMode: "auto",
    credentialDiscovered: ["chat_completions"],
    credentialBaseUrl: "https://chat-only.example.com/v1",
  });
  assert.equal(result.compatible, false);
  assert.equal(result.status, "incompatible");
  assert.equal(
    result.reason,
    "Runtime requires Responses API; credential supports Chat Completions.",
  );
});

test("selects shared mode for dual-mode harness on chat-only endpoint", () => {
  const result = resolveApiModeCompatibility({
    harnessSupported: ["responses", "chat_completions"],
    harnessPreferred: "responses",
    credentialApiMode: "auto",
    credentialDiscovered: ["chat_completions"],
    credentialBaseUrl: "https://chat-only.example.com/v1",
  });
  assert.equal(result.compatible, true);
  assert.equal(result.status, "compatible");
  assert.equal(result.resolvedMode, "chat_completions");
});

test("pinned responses rejects chat-only harness", () => {
  const result = resolveApiModeCompatibility({
    harnessSupported: ["chat_completions"],
    harnessPreferred: "chat_completions",
    credentialApiMode: "responses",
    credentialDiscovered: ["responses", "chat_completions"],
    credentialBaseUrl: "https://azure.example.com/openai/v1",
  });
  assert.equal(result.compatible, false);
  assert.equal(result.status, "incompatible");
});

test("unprobed custom endpoint returns unknown status", () => {
  const result = resolveApiModeCompatibility({
    harnessSupported: ["responses"],
    harnessPreferred: "responses",
    credentialApiMode: "",
    credentialBaseUrl: "https://custom.example.com/v1",
  });
  assert.equal(result.compatible, true);
  assert.equal(result.status, "unknown");
  assert.equal(result.resolvedMode, "responses");
});

test("default api.openai.com supports both modes", () => {
  const result = resolveApiModeCompatibility({
    harnessSupported: ["responses", "chat_completions"],
    harnessPreferred: "responses",
    credentialApiMode: "auto",
    credentialBaseUrl: "",
  });
  assert.equal(result.compatible, true);
  assert.equal(result.resolvedMode, "responses");
  assert.equal(formatApiModeLabel(result.resolvedMode), "Responses API");
});

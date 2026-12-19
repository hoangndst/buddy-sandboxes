import assert from "node:assert/strict";
import test from "node:test";
import { agentYaml, resourceYaml } from "./resource-yaml.ts";
test("agent exports use the CLI manifest spec without response metadata", () => {
  const yaml = agentYaml({
    id: "private-id",
    name: "test",
    harnessId: "antigravity",
    enabled: false,
    systemPrompt: "line 1\nline 2",
    maxSteps: 0,
    timeoutSeconds: 60,
    ownerNamespace: "team",
  });
  assert.match(yaml, /kind: Agent/);
  assert.match(yaml, /enabled: false/);
  assert.match(yaml, /timeoutSeconds: 60/);
  assert.doesNotMatch(yaml, /private-id|ownerNamespace|maxSteps/);
  assert.match(yaml, /systemPrompt: "line 1\\nline 2"/);
});
test("skill scalars safely preserve YAML punctuation and empty enabled state", () => {
  const yaml = resourceYaml("Skill", "review: #1", {
    description: "a: b",
    content: "# Hello\nDo work",
    enabled: false,
  });
  assert.match(yaml, /name: "review: #1"/);
  assert.match(yaml, /content: "# Hello\\nDo work"/);
  assert.match(yaml, /enabled: false/);
});

import assert from "node:assert/strict";
import test from "node:test";
import { parse } from "yaml";
import { agentYaml, resourceYaml } from "./resource-yaml.ts";

test("agent manifest exports preserve multiline prompts as readable YAML", () => {
  const yaml = agentYaml({
    id: "private-id",
    name: "test",
    harnessId: "antigravity",
    enabled: false,
    systemPrompt: "line 1\nline 2\n",
    maxSteps: 0,
    timeoutSeconds: 60,
    ownerNamespace: "team",
  });
  const manifest = parse(yaml);
  assert.equal(manifest.kind, "Agent");
  assert.equal(manifest.spec.enabled, false);
  assert.equal(manifest.spec.timeoutSeconds, 60);
  assert.equal(manifest.spec.systemPrompt, "line 1\nline 2\n");
  assert.match(yaml, /systemPrompt: \|\n    line 1\n    line 2/);
  assert.doesNotMatch(yaml, /private-id|ownerNamespace|maxSteps|\\n/);
});
test("skill manifests round-trip punctuation, Markdown, and disabled state", () => {
  const yaml = resourceYaml("Skill", "review: #1", {
    description: "a: b",
    content: "# Hello\nDo work",
    enabled: false,
  });
  const manifest = parse(yaml);
  assert.equal(manifest.metadata.name, "review: #1");
  assert.equal(manifest.spec.content, "# Hello\nDo work");
  assert.equal(manifest.spec.enabled, false);
  assert.match(yaml, /content: \|-/);
});

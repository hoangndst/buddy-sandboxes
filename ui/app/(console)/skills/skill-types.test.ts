import assert from "node:assert/strict";
import test from "node:test";
import { skillMarkdownBody } from "./skill-types.ts";

test("strips YAML front matter from skill preview body", () => {
  const source = "---\nname: performance-optimization\ndescription: Use when discovering bottlenecks\n---\n\n# Performance optimization guidelines\n";
  assert.equal(skillMarkdownBody(source), "\n# Performance optimization guidelines\n");
  assert.equal(skillMarkdownBody("# No front matter\n"), "# No front matter\n");
  assert.equal(skillMarkdownBody("---\nname: only\n---"), "");
});

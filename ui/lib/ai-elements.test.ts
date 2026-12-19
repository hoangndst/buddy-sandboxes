import assert from "node:assert/strict";
import test from "node:test";
import {
  safeSourceUrl,
  fileTree,
  eventSources,
  eventSuites,
} from "./ai-elements.ts";
test("citations reject executable and non-web URLs", () => {
  for (const url of [
    "javascript:alert(1)",
    "data:text/html,test",
    "file:///tmp/private",
    "/relative",
  ])
    assert.equal(safeSourceUrl(url), undefined);
  assert.equal(
    eventSources([
      { url: "javascript:alert(1)" },
      { url: "https://example.com", title: "Example" },
    ]).length,
    1,
  );
});
test("file trees group folders and replace duplicate paths without losing multiline diffs", () => {
  const tree = fileTree([
    { path: "src/app.ts", diff: "old" },
    { path: "src/app.ts", diff: "- old\n+ new" },
    { path: "src/lib/a.ts" },
  ]);
  assert.equal(tree.length, 1);
  assert.equal(tree[0].children.length, 2);
  assert.equal(tree[0].children[0].file?.diff, "- old\n+ new");
  assert.deepEqual(eventSuites({ bad: "shape" }), []);
});

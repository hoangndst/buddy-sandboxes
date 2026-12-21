import assert from "node:assert/strict";
import test from "node:test";
import {
  activitySteps,
  compactToolTitle,
  eventSources,
  eventSuites,
  fileTree,
  safeSourceUrl,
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
    { path: "src/app.ts", operation: "edit", diff: "old" },
    { path: "src/app.ts", operation: "edit", diff: "- old\n+ new" },
    { path: "src/lib/a.ts", operation: "create" },
    { path: "src/lib/old.ts", operation: "delete" },
  ]);
  assert.equal(tree.length, 1);
  assert.equal(tree[0].name, "src");
  assert.equal(tree[0].children.length, 2);
  assert.equal(tree[0].children[0].file?.diff, "- old\n+ new");
  assert.equal(tree[0].children[0].file?.operation, "edit");
  assert.equal(tree[0].children[1].children.length, 2);
  assert.equal(tree[0].children[1].children[0].file?.operation, "create");
  assert.equal(tree[0].children[1].children[1].file?.operation, "delete");
});

test("activitySteps normalizes title, content, step and ignores invalid entries", () => {
  assert.deepEqual(
    activitySteps([
      { title: "Read file", status: "completed" },
      { content: "Run tests", status: "in_progress" },
      { step: "Summarize" },
      "bad",
      null,
      [1, 2],
    ]),
    [
      { title: "Read file", status: "completed" },
      { title: "Run tests", status: "in_progress" },
      { title: "Summarize", status: "pending" },
    ],
  );
  assert.deepEqual(activitySteps(undefined), []);
});

test("eventSuites parses suites and test statuses and ignores malformed shapes", () => {
  assert.deepEqual(eventSuites({ bad: "shape" }), []);
  assert.deepEqual(
    eventSuites([
      {
        name: "unit",
        tests: [
          { name: "passes", status: "passed" },
          { name: "fails", status: "failed", error: "boom" },
          { name: "waits" },
        ],
      },
    ]),
    [
      {
        name: "unit",
        tests: [
          { name: "passes", status: "passed", error: undefined },
          { name: "fails", status: "failed", error: "boom" },
          { name: "waits", status: "pending", error: undefined },
        ],
      },
    ],
  );
});

test("compactToolTitle leaves short titles intact and shortens long URLs and strings", () => {
  assert.equal(compactToolTitle("git status"), "git status");
  const longUrl =
    "https://raw.githubusercontent.com/hoangndst/buddy-sandboxes/4b3265398aae6c7d72e29d4b76242d2c8720fe85/ui/app/(console)/threads/thread-chat.tsx";
  assert.equal(
    compactToolTitle(longUrl),
    "raw.githubusercontent.com…/threads/thread-chat.tsx",
  );
  const longText = "a".repeat(100);
  assert.equal(compactToolTitle(longText).length, 70);
  assert.equal(compactToolTitle(longText).endsWith("…"), true);
});

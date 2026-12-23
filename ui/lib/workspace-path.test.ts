import assert from "node:assert/strict";
import { test } from "node:test";
import { resolveWorkspacePath } from "./workspace-path";

test("resolves relative paths against base file directory", () => {
  assert.equal(resolveWorkspacePath("docs/guide/intro.md", "./setup.md"), "docs/guide/setup.md");
  assert.equal(resolveWorkspacePath("docs/guide/intro.md", "../notes.md"), "docs/notes.md");
  assert.equal(resolveWorkspacePath("docs/guide/intro.md", "images/diagram.png"), "docs/guide/images/diagram.png");
  assert.equal(resolveWorkspacePath("docs/guide/intro.md", "../../README.md#install"), "README.md");
  assert.equal(resolveWorkspacePath("docs/guide/intro.md", "/src/main.go?line=1"), "src/main.go");
});

test("decodes percent-encoded segments and handles malformed escapes", () => {
  assert.equal(resolveWorkspacePath("docs/intro.md", "My%20Guide.md"), "docs/My Guide.md");
  assert.equal(resolveWorkspacePath("docs/intro.md", "%E0%A4%A"), "docs/%E0%A4%A");
  assert.equal(resolveWorkspacePath("docs/intro.md", "%2e%2e/%2e%2e/etc/passwd"), null);
  assert.equal(resolveWorkspacePath("README.md", "%2E%2E/secret.txt"), null);
});

test("ignores external URLs, data URIs, anchors, and protocol-relative links", () => {
  assert.equal(resolveWorkspacePath("docs/a.md", "https://example.com/x.md"), null);
  assert.equal(resolveWorkspacePath("docs/a.md", "http://example.com/x.md"), null);
  assert.equal(resolveWorkspacePath("docs/a.md", "mailto:dev@example.com"), null);
  assert.equal(resolveWorkspacePath("docs/a.md", "data:image/png;base64,abc"), null);
  assert.equal(resolveWorkspacePath("docs/a.md", "//cdn.example.com/img.png"), null);
  assert.equal(resolveWorkspacePath("docs/a.md", "#section"), null);
});

test("rejects parent directory escapes above workspace root", () => {
  assert.equal(resolveWorkspacePath("README.md", "../secret.txt"), null);
  assert.equal(resolveWorkspacePath("docs/a.md", "../../etc/passwd"), null);
  assert.equal(resolveWorkspacePath("docs/a.md", ".."), null);
});

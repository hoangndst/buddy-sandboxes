import assert from "node:assert/strict";
import { test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MarkdownContent } from "./markdown-content";

test("renders sanitized safe HTML when allowSafeHtml is true", () => {
  const html = renderToStaticMarkup(
    createElement(MarkdownContent, {
      content: '<h1 align="left">Hello</h1><p>World</p><script>alert(1)</script><img src="https://example.com/a.png" onerror="alert(2)" alt="pic" />',
      allowSafeHtml: true,
    }),
  );

  assert.match(html, /<h1 align="left">Hello<\/h1>/);
  assert.match(html, /<p>World<\/p>/);
  assert.doesNotMatch(html, /<script/i);
  assert.doesNotMatch(html, /alert\(1\)/i);
  assert.doesNotMatch(html, /onerror=/i);
});

test("escapes raw HTML when allowSafeHtml is false (default)", () => {
  const html = renderToStaticMarkup(
    createElement(MarkdownContent, {
      content: '<h1 align="left">Hello</h1><script>alert(1)</script>',
    }),
  );

  assert.doesNotMatch(html, /<h1 align="left">/);
  assert.doesNotMatch(html, /<script/i);
});

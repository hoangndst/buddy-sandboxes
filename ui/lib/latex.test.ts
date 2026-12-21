import assert from "node:assert/strict";
import test from "node:test";
import { normalizeLatexDelimiters } from "./latex.ts";

test("converts display and inline LaTeX backslash delimiters", () => {
  const input = [
    "\\[",
    "\\text{Attention}(Q,K,V) = \\operatorname{softmax}\\left(\\frac{QK^\\top}{\\sqrt{d_k}}+M\\right)V",
    "\\]",
    "Here \\(d_k\\) is the key-vector size. Dividing by \\(\\sqrt{d_k}\\) keeps scores bounded.",
  ].join("\n");

  const output = normalizeLatexDelimiters(input);
  assert.match(output, /\$\$\n\\text\{Attention\}\(Q,K,V\) = \\operatorname\{softmax\}/);
  assert.match(output, /Here \$d_k\$ is the key-vector size\./);
  assert.match(output, /Dividing by \$\\sqrt\{d_k\}\$ keeps scores bounded\./);
});

test("preserves fenced code blocks and inline code spans", () => {
  const input = [
    "Use `\\(x\\)` in raw TeX and \\[y\\] outside.",
    "```tex",
    "\\[E = mc^2\\]",
    "```",
  ].join("\n");

  const output = normalizeLatexDelimiters(input);
  assert.ok(output.includes("`\\(x\\)`"));
  assert.ok(output.includes("$$\ny\n$$"));
  assert.ok(output.includes("\\[E = mc^2\\]"));
});

import assert from "node:assert/strict";
import test from "node:test";
import { normalizeLatexDelimiters, normalizeMath } from "./latex.ts";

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

test("keeps currency as text and inline math as math", () => {
  assert.equal(normalizeMath("Price $5 and $10"), "Price \\$5 and \\$10");
  assert.equal(normalizeMath("$5-$10 range"), "\\$5-\\$10 range");
  assert.equal(normalizeMath("Costs $5, so $x^2$ holds"), "Costs \\$5, so $x^2$ holds");
  assert.equal(normalizeMath("Use $2x + 1$ and $a$"), "Use $2x + 1$ and $a$");
  assert.equal(normalizeMath("$$\nx\n$$ and `$HOME` and \\$3"), "$$\nx\n$$ and `$HOME` and \\$3");
  assert.equal(normalizeMath("```sh\necho $HOME"), "```sh\necho $HOME");
  assert.equal(normalizeMath("\\( 2 x \\)"), "$2 x$");
});

test("keeps math that starts with a number", () => {
  for (const math of ["$1 + 2 = 3$", "$2 \\times 3$", "$3 \\text{ apples}$", "$10 = 2 * 5$"]) assert.equal(normalizeMath(math), math);
  assert.equal(normalizeMath("$5 per user, or pay-as-you-go with $x$"), "\\$5 per user, or pay-as-you-go with $x$");
});

test("leaves dollars in indented and multiline code alone", () => {
  for (const code of ["    echo $HOME", "Run:\n\n    echo $HOME\n\n    echo $PATH\n", "Use `echo\n$HOME` here", "Use ``echo `$HOME` `` here"]) {
    assert.equal(normalizeMath(code), code);
  }
  assert.equal(normalizeMath("- item\n\n    costs $5"), "- item\n\n    costs \\$5");
});

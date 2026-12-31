/**
 * Normalize LaTeX backslash delimiters (`\[...\]` and `\(...\)`) into
 * dollar-sign delimiters (`$$...$$` and `$...$`) so remark-math / KaTeX
 * plugins can parse them. Fenced code blocks and inline code spans are left
 * untouched.
 */
const CODE_SEGMENT_RE = /(```[\s\S]*?```|~~~[\s\S]*?~~~|`[^`\n]+`)/g;
const DISPLAY_MATH_RE = /\\\[([\s\S]*?)\\\]/g;
const INLINE_MATH_RE = /\\\(([\s\S]*?)\\\)/g;

export function normalizeLatexDelimiters(markdown: string): string {
  if (!markdown.includes("\\[") && !markdown.includes("\\(")) {
    return markdown;
  }

  return markdown
    .split(CODE_SEGMENT_RE)
    .map((segment, index) => {
      // Odd indices match CODE_SEGMENT_RE (code blocks or inline code).
      if (index % 2 === 1) return segment;
      return segment
        .replace(DISPLAY_MATH_RE, (_, expr: string) => {
          const trimmed = expr.trim();
          return trimmed ? `\n$$\n${trimmed}\n$$\n` : "";
        })
        .replace(INLINE_MATH_RE, (_, expr: string) => {
          const trimmed = expr.trim();
          return trimmed ? `$${trimmed}$` : "";
        });
    })
    .join("");
}

// Like CODE_SEGMENT_RE, but an unclosed fence runs to the end, as it does while text streams,
// and inline code may use several backticks or span lines within a paragraph.
const PROTECTED_RE = /(```[\s\S]*?(?:```|$)|~~~[\s\S]*?(?:~~~|$)|(?<!`)(`+)(?!`)(?:(?!\n[ \t]*\n)[\s\S])*?(?<!`)\2(?!`)|\$\$[\s\S]*?(?:\$\$|$)|\\\$)/g;
const AMOUNT_THEN_PROSE_RE = /^\d[\d.,]*[kKmMbB]?(?:[\s,;:)]|$)[\s\S]*\s/;
const LATEX_COMMAND_RE = /\\[a-zA-Z]+/;
const OPERATOR_RE = /[+\-*/=<>^_]/;
const PLAIN_WORD_RE = /[a-zA-Z]{3,}/;

// "$1 + 2 = 3" and "$2 \times 3" start like amounts but are math.
function isNumericMath(body: string) {
  return LATEX_COMMAND_RE.test(body) || (OPERATOR_RE.test(body) && !PLAIN_WORD_RE.test(body));
}

function escapeDollars(segment: string) {
  let out = "";
  let i = 0;
  while (i < segment.length) {
    const open = segment.indexOf("$", i);
    if (open < 0) break;
    out += segment.slice(i, open);
    const close = segment.indexOf("$", open + 1);
    const body = close < 0 ? "" : segment.slice(open + 1, close);
    const isMath =
      body !== "" &&
      !/^\s|\s$|\n\s*\n/.test(body) &&
      !/\d/.test(segment[close + 1] ?? "") &&
      (!AMOUNT_THEN_PROSE_RE.test(body) || isNumericMath(body));
    if (isMath) {
      out += `$${body}$`;
      i = close + 1;
    } else {
      out += "\\$";
      i = open + 1;
    }
  }
  return out + segment.slice(i);
}

const INDENTED_RE = /^(?: {4}| {0,3}\t)/;
const LIST_ITEM_RE = /^ {0,3}(?:[-*+]|\d+[.)])\s/;
const FENCE_RE = /^\s*(```|~~~)/;

// Splits out indented code blocks, which start after a blank line. Indented lines inside a list
// are list content, so they stay prose.
function splitIndentedCode(markdown: string) {
  const parts: { text: string; code: boolean }[] = [];
  let fence = "";
  let afterBlank = true;
  let inList = false;
  let inCode = false;
  for (const line of markdown.split(/(?<=\n)/)) {
    const blank = !line.trim();
    const indented = !blank && INDENTED_RE.test(line);
    if (!blank) {
      inCode = !fence && indented && (inCode || (afterBlank && !inList));
      const marker = inCode ? "" : FENCE_RE.exec(line)?.[1] ?? "";
      if (marker && (!fence || fence === marker)) fence = fence ? "" : marker;
      if (!indented) inList = LIST_ITEM_RE.test(line) || (inList && !afterBlank);
    }
    afterBlank = blank;
    const last = parts.at(-1);
    if (last?.code === inCode) last.text += line;
    else parts.push({ text: line, code: inCode });
  }
  return parts;
}

function escapeProse(prose: string) {
  let out = "";
  let i = 0;
  for (const match of prose.matchAll(PROTECTED_RE)) {
    out += escapeDollars(prose.slice(i, match.index)) + match[0];
    i = match.index + match[0].length;
  }
  return out + escapeDollars(prose.slice(i));
}

// Keeps amounts such as "$5 and $10" as text while leaving inline math such as "$x^2$" alone.
export function escapeCurrency(markdown: string): string {
  if (!markdown.includes("$")) return markdown;
  return splitIndentedCode(markdown).map((part) => (part.code ? part.text : escapeProse(part.text))).join("");
}

export function normalizeMath(markdown: string): string {
  return normalizeLatexDelimiters(escapeCurrency(markdown));
}

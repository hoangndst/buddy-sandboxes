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

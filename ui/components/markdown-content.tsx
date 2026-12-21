import { cn } from "@/lib/utils";
import { normalizeLatexDelimiters } from "@/lib/latex";
import { createMathPlugin } from "@streamdown/math";
import "katex/dist/katex.min.css";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";

const mathPlugin = createMathPlugin({ singleDollarTextMath: true });

export function MarkdownContent({
  content,
  className,
}: {
  content: string;
  className?: string;
}) {
  if (!content.trim())
    return <p className="text-sm text-muted-foreground">Nothing to preview.</p>;

  return (
    <div
      className={cn(
        "typeset typeset-markdown mx-auto w-full min-w-0 max-w-prose wrap-anywhere",
        className,
      )}
    >
      <ReactMarkdown
        remarkPlugins={[remarkGfm, mathPlugin.remarkPlugin]}
        rehypePlugins={[mathPlugin.rehypePlugin]}
        components={{
          table: ({ children }) => (
            <div className="typeset-scroll">
              <table>{children}</table>
            </div>
          ),
        }}
      >
        {normalizeLatexDelimiters(content)}
      </ReactMarkdown>
    </div>
  );
}

import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";

export function MarkdownContent({ content }: { content: string }) {
  if (!content.trim()) return <p className="text-sm text-muted-foreground">Nothing to preview.</p>;

  return <div className="typeset typeset-markdown mx-auto w-full min-w-0 max-w-prose wrap-anywhere">
    <ReactMarkdown
      remarkPlugins={[remarkGfm]}
      components={{
        table: ({ children }) => (
          <div className="typeset-scroll">
            <table>{children}</table>
          </div>
        ),
      }}
    >
      {content}
    </ReactMarkdown>
  </div>;
}

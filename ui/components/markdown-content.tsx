import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";

export function MarkdownContent({ content }: { content: string }) {
  if (!content.trim()) return <p className="text-sm text-muted-foreground">Nothing to preview.</p>;

  return <div className="typeset typeset-markdown mx-auto max-w-prose">
    <ReactMarkdown remarkPlugins={[remarkGfm]}>{content}</ReactMarkdown>
  </div>;
}

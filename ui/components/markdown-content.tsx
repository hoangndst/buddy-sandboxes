import type { ReactNode } from "react";
import { cn } from "@/lib/utils";
import { TypesetScroll } from "@/components/typeset-scroll";
import { normalizeMath } from "@/lib/latex";
import { createMathPlugin } from "@streamdown/math";
import "katex/dist/katex.min.css";
import ReactMarkdown from "react-markdown";
import rehypeRaw from "rehype-raw";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import remarkGfm from "remark-gfm";

const mathPlugin = createMathPlugin({ singleDollarTextMath: true });

const safeHtmlSchema = {
  ...defaultSchema,
  tagNames: Array.from(
    new Set([...(defaultSchema.tagNames ?? []), "details", "summary"]),
  ),
  attributes: {
    ...defaultSchema.attributes,
    "*": [...(defaultSchema.attributes?.["*"] ?? []), "align"],
    img: [...(defaultSchema.attributes?.img ?? []), "width", "height", "align"],
  },
};

export function MarkdownContent({
  content,
  className,
  allowSafeHtml = false,
  onOpenRelativeLink,
  renderRelativeImage,
}: {
  content: string;
  className?: string;
  allowSafeHtml?: boolean;
  onOpenRelativeLink?: (href: string) => void;
  renderRelativeImage?: (
    src: string,
    alt?: string,
    props?: { width?: number | string; height?: number | string },
  ) => ReactNode;
}) {
  if (!content.trim())
    return <p className="text-sm text-muted-foreground">Nothing to preview.</p>;

  return (
    <div
      className={cn(
        "typeset typeset-markdown w-full min-w-0 max-w-prose wrap-break-word",
        className,
      )}
    >
      <ReactMarkdown
        remarkPlugins={[remarkGfm, mathPlugin.remarkPlugin]}
        rehypePlugins={
          allowSafeHtml
            ? [rehypeRaw, [rehypeSanitize, safeHtmlSchema], mathPlugin.rehypePlugin]
            : [mathPlugin.rehypePlugin]
        }
        components={{
          table: ({ children }) => (
            <TypesetScroll>
              <table>{children}</table>
            </TypesetScroll>
          ),
          ...(onOpenRelativeLink
            ? {
                a: ({ href, children, ...props }) => {
                  const raw = typeof href === "string" ? href.trim() : "";
                  const isExternalOrAnchor =
                    !raw ||
                    raw.startsWith("#") ||
                    raw.startsWith("//") ||
                    /^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(raw);
                  if (isExternalOrAnchor) {
                    return (
                      <a href={href} {...props}>
                        {children}
                      </a>
                    );
                  }
                  return (
                    <button
                      type="button"
                      onClick={() => onOpenRelativeLink(raw)}
                      className="cursor-pointer text-left underline underline-offset-4 hover:text-foreground"
                    >
                      {children}
                    </button>
                  );
                },
              }
            : {}),
          ...(renderRelativeImage
            ? {
                img: ({ src, alt, width, height, ...props }) => {
                  const raw = typeof src === "string" ? src.trim() : "";
                  const isExternal =
                    !raw ||
                    raw.startsWith("//") ||
                    /^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(raw);
                  if (isExternal) {
                    // eslint-disable-next-line @next/next/no-img-element
                    return <img src={src} alt={alt ?? ""} width={width} height={height} {...props} />;
                  }
                  return <>{renderRelativeImage(raw, alt, { width, height })}</>;
                },
              }
            : {}),
        }}
      >
        {normalizeMath(content)}
      </ReactMarkdown>
    </div>
  );
}

"use client";
import {
  createContext,
  useContext,
  memo,
  type ComponentProps,
  type HTMLAttributes,
} from "react";
import type { UIMessage } from "ai";
import { Streamdown } from "streamdown";
import { createMathPlugin } from "@streamdown/math";
import "katex/dist/katex.min.css";
import {
  Message as MessageRow,
  MessageContent as RowContent,
} from "@/components/ui/message";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
import { normalizeLatexDelimiters } from "@/lib/latex";
import { cn } from "@/lib/utils";
const MessageRole = createContext<UIMessage["role"]>("assistant");
export type MessageProps = HTMLAttributes<HTMLDivElement> & {
  from: UIMessage["role"];
};
export function Message({ from, children, ...props }: MessageProps) {
  return (
    <MessageRole.Provider value={from}>
      <MessageRow align={from === "user" ? "end" : "start"} {...props}>
        {children}
      </MessageRow>
    </MessageRole.Provider>
  );
}
export type MessageContentProps = HTMLAttributes<HTMLDivElement>;
export function MessageContent({
  children,
  className,
  ...props
}: MessageContentProps) {
  const role = useContext(MessageRole);
  return (
    <RowContent {...props}>
      {role === "user" ? (
        <Bubble align="end" variant="muted">
          <BubbleContent className={className}>{children}</BubbleContent>
        </Bubble>
      ) : (
        <Bubble variant="ghost" className="w-full">
          <BubbleContent className={className}>{children}</BubbleContent>
        </Bubble>
      )}
    </RowContent>
  );
}
const streamdownPlugins = {
  math: createMathPlugin({ singleDollarTextMath: true }),
};

export type MessageResponseProps = ComponentProps<typeof Streamdown>;
export const MessageResponse = memo(
  ({
    className,
    controls,
    components,
    plugins,
    children,
    ...props
  }: MessageResponseProps) => {
    const content =
      typeof children === "string"
        ? normalizeLatexDelimiters(children)
        : children;
    return (
      <Streamdown
        plugins={{ ...streamdownPlugins, ...plugins }}
        controls={
          controls ?? {
            table: { copy: true, download: false, fullscreen: false },
            code: { copy: true, download: false },
          }
        }
        linkSafety={{ enabled: false }}
        components={{
          table: ({ children }) => (
            <div className="typeset-scroll">
              <table>{children}</table>
            </div>
          ),
          a: ({ href, children, ...linkProps }) => {
            const isWeb =
              typeof href === "string" && /^https?:\/\//i.test(href);
            if (!isWeb) {
              return <code className="font-mono text-[0.85em]">{children}</code>;
            }
            return (
              <a
                href={href}
                target="_blank"
                rel="noopener noreferrer"
                {...linkProps}
              >
                {children}
              </a>
            );
          },
          ...components,
        }}
        className={cn(
          "typeset typeset-markdown size-full min-w-0 [&>*:first-child]:mt-0 [&>*:last-child]:mb-0",
          className,
        )}
        {...props}
      >
        {content}
      </Streamdown>
    );
  },
);
MessageResponse.displayName = "MessageResponse";

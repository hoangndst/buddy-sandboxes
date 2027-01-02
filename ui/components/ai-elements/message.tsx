"use client";
import {
  createContext,
  useContext,
  memo,
  useState,
  type ComponentProps,
  type HTMLAttributes,
} from "react";
import type { UIMessage } from "ai";
import { Streamdown, type AnimateOptions, type Components, type ControlsConfig } from "streamdown";
import { useSmoothText } from "@/hooks/use-smooth-text";
import { createMathPlugin } from "@streamdown/math";
import "katex/dist/katex.min.css";
import {
  Message as MessageRow,
  MessageContent as RowContent,
} from "@/components/ui/message";
import { MarkdownCode } from "@/components/ai-elements/markdown-code-block";
import { TypesetScroll } from "@/components/typeset-scroll";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
import { normalizeMath } from "@/lib/latex";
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
const streamdownControls: ControlsConfig = {
  table: { copy: true, download: false, fullscreen: false },
  code: { copy: true, download: false },
};
const linkSafety = { enabled: false };
const remend = { linkMode: "text-only" } as const;
const fadeIn: AnimateOptions = { animation: "fadeIn", duration: 200, stagger: 0 };
// Streamdown memoizes each block on these props, so they stay stable between updates.
const streamdownComponents: Components = {
  code: MarkdownCode,
  table: ({ children }) => (
    <TypesetScroll>
      <table>{children}</table>
    </TypesetScroll>
  ),
  a: ({ href, children, ...linkProps }) => {
    delete linkProps.node;
    const isWeb = typeof href === "string" && /^https?:\/\//i.test(href);
    if (!isWeb) {
      return <code className="font-mono text-[0.85em]">{children}</code>;
    }
    return (
      <a href={href} target="_blank" rel="noopener noreferrer" {...linkProps}>
        {children}
      </a>
    );
  },
};

export type MessageResponseProps = Omit<ComponentProps<typeof Streamdown>, "plugins" | "components" | "controls">;
export const MessageResponse = memo(
  ({
    className,
    children,
    ...props
  }: MessageResponseProps) => {
    const content =
      typeof children === "string" ? normalizeMath(children) : children;
    return (
      <Streamdown
        plugins={streamdownPlugins}
        controls={streamdownControls}
        linkSafety={linkSafety}
        remend={remend}
        components={streamdownComponents}
        className={cn(
          "typeset typeset-markdown size-full max-w-full min-w-0 [&>*:first-child]:mt-0 [&>*:last-child]:mb-0",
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

// A reply that is still arriving. Only this component re-renders while words appear.
export const StreamingResponse = memo(function StreamingResponse({
  text,
  live,
  done,
}: {
  text: string;
  live: boolean;
  done: boolean;
}) {
  const { text: shown, pacing } = useSmoothText(text, { live, finishing: done });
  // Streamdown fades every word when animation starts, so replies that began as history only pace.
  const [fade] = useState(live);
  return (
    <MessageResponse animated={fade ? fadeIn : undefined} isAnimating={fade && pacing}>
      {shown}
    </MessageResponse>
  );
});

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
import {
  Message as MessageRow,
  MessageContent as RowContent,
} from "@/components/ui/message";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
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
export type MessageResponseProps = ComponentProps<typeof Streamdown>;
export const MessageResponse = memo(
  ({ className, ...props }: MessageResponseProps) => (
    <Streamdown
      className={cn(
        "size-full text-sm leading-relaxed [&>*:first-child]:mt-0 [&>*:last-child]:mb-0 [&_h1]:mt-4 [&_h1]:mb-2 [&_h1]:text-base [&_h1]:font-semibold [&_h2]:mt-3 [&_h2]:mb-1.5 [&_h2]:text-sm [&_h2]:font-semibold [&_h3]:mt-2.5 [&_h3]:mb-1 [&_h3]:text-sm [&_h3]:font-medium [&_:not(pre)>code]:rounded [&_:not(pre)>code]:bg-muted [&_:not(pre)>code]:px-1 [&_:not(pre)>code]:py-0.5 [&_:not(pre)>code]:font-mono [&_:not(pre)>code]:text-[0.85em] [&_:not(pre)>code]:font-normal",
        className,
      )}
      {...props}
    />
  ),
);
MessageResponse.displayName = "MessageResponse";

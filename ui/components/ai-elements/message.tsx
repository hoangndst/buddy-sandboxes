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
  ({ className, controls, ...props }: MessageResponseProps) => (
    <Streamdown
      controls={
        controls ?? {
          table: { copy: true, download: false, fullscreen: false },
          code: { copy: true, download: false },
        }
      }
      className={cn(
        "size-full text-sm leading-relaxed [&>*:first-child]:mt-0 [&>*:last-child]:mb-0 [&_h1]:mt-4 [&_h1]:mb-2 [&_h1]:text-base [&_h1]:font-semibold [&_h2]:mt-3 [&_h2]:mb-1.5 [&_h2]:text-sm [&_h2]:font-semibold [&_h3]:mt-2.5 [&_h3]:mb-1 [&_h3]:text-sm [&_h3]:font-medium [&_:not(pre)>code]:rounded [&_:not(pre)>code]:bg-muted [&_:not(pre)>code]:px-1 [&_:not(pre)>code]:py-0.5 [&_:not(pre)>code]:font-mono [&_:not(pre)>code]:text-[0.85em] [&_:not(pre)>code]:font-normal",
        // Keep Streamdown table and code-block toolbars compact and prevent parent wrap-anywhere from crushing table columns.
        "[&_[data-streamdown=table-wrapper]]:my-2 [&_[data-streamdown=table-wrapper]]:gap-1 [&_[data-streamdown=table-wrapper]]:overflow-x-auto [&_[data-streamdown=table-wrapper]_button]:size-6 [&_[data-streamdown=table-wrapper]_button]:p-1 [&_[data-streamdown=table-wrapper]_svg]:size-3.5",
        "[&_table]:w-full [&_table]:text-xs [&_table]:[overflow-wrap:normal] [&_th]:whitespace-nowrap [&_th]:px-3 [&_th]:py-2 [&_th]:text-left [&_th]:font-medium [&_td]:break-normal [&_td]:px-3 [&_td]:py-2 [&_td:first-child]:whitespace-nowrap [&_td_a]:whitespace-nowrap",
        "[&_[data-streamdown=code-block]]:my-2 [&_[data-streamdown=code-block]]:gap-1 [&_[data-streamdown=code-block]]:p-1.5 [&_[data-streamdown=code-block-header]]:h-6 [&_[data-streamdown=code-block-header]]:px-1.5 [&_[data-streamdown=code-block-actions]]:border-0 [&_[data-streamdown=code-block-actions]]:bg-transparent [&_[data-streamdown=code-block-actions]]:p-0 [&_[data-streamdown=code-block-actions]_button]:size-6 [&_[data-streamdown=code-block-actions]_button]:p-1 [&_[data-streamdown=code-block-actions]_svg]:size-3.5 [&_[data-streamdown=code-block-body]]:p-3 [&_[data-streamdown=code-block-body]]:text-xs",
        className,
      )}
      {...props}
    />
  ),
);
MessageResponse.displayName = "MessageResponse";

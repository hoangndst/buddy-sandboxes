"use client";
import {
  createContext,
  useContext,
  useState,
  type ComponentProps,
  type ReactNode,
} from "react";
import { BrainIcon } from "@phosphor-icons/react";
import { formatActivityDuration } from "@/lib/activity-summary";
import { MessageResponse } from "./message";
import {
  Trace,
  TraceLine,
  TraceIcon,
  TraceTitle,
  TraceDescription,
  TraceCollapsible,
  TraceCollapsibleTrigger,
  TraceCollapsibleContent,
} from "@/components/ui/trace";
const ReasoningContext = createContext<{
  isStreaming: boolean;
  duration?: number;
  collapsible: boolean;
} | null>(null);
export function useReasoning() {
  const value = useContext(ReasoningContext);
  if (!value)
    throw new Error("Reasoning components must be used within Reasoning");
  return value;
}
export type ReasoningProps = Omit<
  ComponentProps<typeof TraceCollapsible>,
  "open" | "onOpenChange"
> & {
  isStreaming?: boolean;
  duration?: number;
  text?: string;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
};
export function Reasoning({
  isStreaming = false,
  duration,
  text,
  open,
  defaultOpen,
  onOpenChange,
  children,
  ...props
}: ReasoningProps) {
  const [userOpen, setUserOpen] = useState<boolean>();
  const hasContent = text == null || text.trim().length > 0;
  const collapsible = hasContent;
  return (
    <ReasoningContext.Provider value={{ isStreaming, duration, collapsible }}>
      <Trace>
        {collapsible ? (
          <TraceCollapsible
            open={open ?? userOpen ?? defaultOpen ?? isStreaming}
            onOpenChange={(value) => {
              setUserOpen(value);
              onOpenChange?.(value);
            }}
            {...props}
          >
            {children}
          </TraceCollapsible>
        ) : (
          children
        )}
      </Trace>
    </ReasoningContext.Provider>
  );
}
export type ReasoningTriggerProps = ComponentProps<
  typeof TraceCollapsibleTrigger
> & {
  getThinkingMessage?: (streaming: boolean, duration?: number) => ReactNode;
};
export function ReasoningTrigger({
  children,
  getThinkingMessage,
  ...props
}: ReasoningTriggerProps) {
  const { isStreaming, duration, collapsible } = useReasoning();
  const seconds =
    duration != null && Number.isFinite(duration) && duration > 0
      ? duration
      : undefined;
  const line = children ?? (
    <TraceLine status={isStreaming ? "running" : undefined}>
      <TraceIcon>
        <BrainIcon />
      </TraceIcon>
      <TraceTitle>
        {getThinkingMessage
          ? getThinkingMessage(isStreaming, duration)
          : isStreaming
            ? "Thinking"
            : "Thought"}
      </TraceTitle>
      {!isStreaming && seconds != null && !getThinkingMessage ? (
        <TraceDescription>{formatActivityDuration(seconds)}</TraceDescription>
      ) : null}
    </TraceLine>
  );
  if (!collapsible) return line;
  return <TraceCollapsibleTrigger {...props}>{line}</TraceCollapsibleTrigger>;
}
export type ReasoningContentProps = ComponentProps<
  typeof TraceCollapsibleContent
> & { children: string };
export function ReasoningContent({
  children,
  ...props
}: ReasoningContentProps) {
  const { collapsible } = useReasoning();
  if (!collapsible) return null;
  return (
    <TraceCollapsibleContent keepMounted {...props}>
      <MessageResponse className="text-xs text-muted-foreground [--typeset-size:0.75rem] [--typeset-leading:1.6] [--typeset-flow:0.75em]">
        {children}
      </MessageResponse>
    </TraceCollapsibleContent>
  );
}

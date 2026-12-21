"use client";
import {
  createContext,
  useContext,
  useState,
  type ComponentProps,
  type ReactNode,
} from "react";
import { BrainIcon } from "@phosphor-icons/react";
import { MessageResponse } from "./message";
import {
  Trace,
  TraceLine,
  TraceIcon,
  TraceTitle,
  TraceCollapsible,
  TraceCollapsibleTrigger,
  TraceCollapsibleContent,
} from "@/components/ui/trace";
const ReasoningContext = createContext<{
  isStreaming: boolean;
  duration?: number;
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
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
};
export function Reasoning({
  isStreaming = false,
  duration,
  open,
  defaultOpen = true,
  onOpenChange,
  children,
  ...props
}: ReasoningProps) {
  const [localOpen, setLocalOpen] = useState(defaultOpen);
  return (
    <ReasoningContext.Provider value={{ isStreaming, duration }}>
      <Trace>
        <TraceCollapsible
          open={open ?? localOpen}
          onOpenChange={(value) => {
            setLocalOpen(value);
            onOpenChange?.(value);
          }}
          {...props}
        >
          {children}
        </TraceCollapsible>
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
  const { isStreaming, duration } = useReasoning();
  return (
    <TraceCollapsibleTrigger {...props}>
      {children ?? (
        <TraceLine status={isStreaming ? "running" : undefined}>
          <TraceIcon>
            <BrainIcon />
          </TraceIcon>
          <TraceTitle>
            {getThinkingMessage
              ? getThinkingMessage(isStreaming, duration)
              : isStreaming
                ? "Thinking..."
                : duration
                  ? `Thought for ${duration} seconds`
                  : "Reasoning"}
          </TraceTitle>
        </TraceLine>
      )}
    </TraceCollapsibleTrigger>
  );
}
export type ReasoningContentProps = ComponentProps<
  typeof TraceCollapsibleContent
> & { children: string };
export function ReasoningContent({
  children,
  ...props
}: ReasoningContentProps) {
  return (
    <TraceCollapsibleContent {...props}>
      <MessageResponse className="text-xs text-muted-foreground [--typeset-size:0.75rem] [--typeset-leading:1.6] [--typeset-flow:0.75em]">
        {children}
      </MessageResponse>
    </TraceCollapsibleContent>
  );
}

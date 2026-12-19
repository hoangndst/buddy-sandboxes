"use client";
import type { ComponentProps } from "react";
import type { ToolUIPart } from "ai";
import { WrenchIcon } from "@phosphor-icons/react";
import { StatusIcon } from "@/components/status-badge";
import { statusPresentation, traceStatus } from "@/lib/status";
import { cn } from "cn";
import {
  Trace,
  TraceLine,
  TraceIcon,
  TraceTitle,
  TraceCollapsible,
  TraceCollapsibleTrigger,
  TraceCollapsibleContent,
} from "@/components/ui/trace";
export type ToolProps = ComponentProps<typeof TraceCollapsible>;
export function Tool(props: ToolProps) {
  return (
    <Trace>
      <TraceCollapsible {...props} />
    </Trace>
  );
}
export type ToolHeaderProps = {
  title?: string;
  type: ToolUIPart["type"];
  state: ToolUIPart["state"];
  className?: string;
};
const inlineStatusTone: Record<string, string> = {
  success: "text-emerald-600 dark:text-emerald-400",
  error: "text-destructive",
  warning: "text-amber-600 dark:text-amber-400",
  running: "text-muted-foreground",
  neutral: "text-muted-foreground",
};
export function ToolHeader({ title, type, state, className }: ToolHeaderProps) {
  const presentation = statusPresentation(state);
  return (
    <TraceCollapsibleTrigger className={className}>
      <TraceLine status={traceStatus(state)}>
        <TraceIcon>
          <WrenchIcon />
        </TraceIcon>
        <TraceTitle>{title ?? type.split("-").slice(1).join("-")}</TraceTitle>
        <span
          className={cn(
            "inline-flex items-center gap-1 text-xs font-normal",
            inlineStatusTone[presentation.kind] ?? inlineStatusTone.neutral,
          )}
        >
          <StatusIcon status={state} />
          {presentation.label}
        </span>
      </TraceLine>
    </TraceCollapsibleTrigger>
  );
}
export type ToolContentProps = ComponentProps<typeof TraceCollapsibleContent>;
export const ToolContent = TraceCollapsibleContent;

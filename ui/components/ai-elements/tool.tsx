"use client";
import type { ComponentProps } from "react";
import type { ToolUIPart } from "ai";
import { WrenchIcon } from "@phosphor-icons/react";
import { Badge } from "@/components/ui/badge";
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
const labels: Record<ToolUIPart["state"], string> = {
  "input-streaming": "Pending",
  "input-available": "Running",
  "approval-requested": "Awaiting approval",
  "approval-responded": "Responded",
  "output-available": "Completed",
  "output-error": "Error",
  "output-denied": "Denied",
};
export function ToolHeader({ title, type, state, className }: ToolHeaderProps) {
  const failed = state === "output-error" || state === "output-denied";
  return (
    <TraceCollapsibleTrigger className={className}>
      <TraceLine
        status={
          failed
            ? "error"
            : state === "input-available"
              ? "running"
              : state === "input-streaming"
                ? "pending"
                : undefined
        }
      >
        <TraceIcon>
          <WrenchIcon />
        </TraceIcon>
        <TraceTitle>{title ?? type.split("-").slice(1).join("-")}</TraceTitle>
        <Badge variant={failed ? "destructive" : "secondary"}>
          {labels[state]}
        </Badge>
      </TraceLine>
    </TraceCollapsibleTrigger>
  );
}
export type ToolContentProps = ComponentProps<typeof TraceCollapsibleContent>;
export const ToolContent = TraceCollapsibleContent;

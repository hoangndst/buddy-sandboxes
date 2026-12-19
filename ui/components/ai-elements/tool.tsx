"use client";
import type { ComponentProps } from "react";
import type { ToolUIPart } from "ai";
import { WrenchIcon } from "@phosphor-icons/react";
import { StatusBadge } from "@/components/status-badge";
import { traceStatus } from "@/lib/status";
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
export function ToolHeader({ title, type, state, className }: ToolHeaderProps) {
  return (
    <TraceCollapsibleTrigger className={className}>
      <TraceLine status={traceStatus(state)}>
        <TraceIcon>
          <WrenchIcon />
        </TraceIcon>
        <TraceTitle>{title ?? type.split("-").slice(1).join("-")}</TraceTitle>
        <StatusBadge status={state} />
      </TraceLine>
    </TraceCollapsibleTrigger>
  );
}
export type ToolContentProps = ComponentProps<typeof TraceCollapsibleContent>;
export const ToolContent = TraceCollapsibleContent;

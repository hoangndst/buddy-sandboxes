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
function compactToolTitle(raw: string): string {
  const trimmed = raw.trim();
  if (trimmed.length <= 72) return trimmed;
  try {
    if (/^https?:\/\//i.test(trimmed)) {
      const u = new URL(trimmed.split(/\s+/)[0]);
      const parts = u.pathname.split("/").filter(Boolean);
      const tail = parts.length > 2 ? `…/${parts.slice(-2).join("/")}` : u.pathname;
      return `${u.host}${tail}`;
    }
  } catch {
    // Fall through to path/text truncation.
  }
  return trimmed.slice(0, 69) + "…";
}

export function ToolHeader({ title, type, state, className }: ToolHeaderProps) {
  const presentation = statusPresentation(state);
  const fullTitle = title ?? type.split("-").slice(1).join("-");
  return (
    <TraceCollapsibleTrigger className={cn("w-full min-w-0", className)}>
      <TraceLine status={traceStatus(state)} className="w-full min-w-0">
        <TraceIcon className="shrink-0">
          <WrenchIcon />
        </TraceIcon>
        <TraceTitle className="min-w-0 flex-1 truncate" title={fullTitle}>
          {compactToolTitle(fullTitle)}
        </TraceTitle>
        <span
          className={cn(
            "inline-flex shrink-0 items-center gap-1 whitespace-nowrap text-xs font-normal",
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

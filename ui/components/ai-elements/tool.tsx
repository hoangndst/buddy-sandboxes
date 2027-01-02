"use client";
import {
  createContext,
  useContext,
  useState,
  type ComponentProps,
  type ReactNode,
} from "react";
import type { ToolUIPart } from "ai";
import { WrenchIcon } from "@phosphor-icons/react";
import { StatusIcon } from "@/components/status-badge";
import { statusPresentation, traceStatus } from "@/lib/status";
import { compactToolTitle } from "@/lib/ai-elements";
import { cn } from "@/lib/utils";
import {
  Trace,
  TraceLine,
  TraceIcon,
  TraceTitle,
  TraceCollapsible,
  TraceCollapsibleTrigger,
  TraceCollapsibleContent,
} from "@/components/ui/trace";
const ToolContext = createContext<{ collapsible: boolean }>({
  collapsible: false,
});
export type ToolProps = Omit<
  ComponentProps<typeof TraceCollapsible>,
  "open" | "onOpenChange"
> & {
  hasOutput?: boolean;
  running?: boolean;
  failed?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  children?: ReactNode;
};
export function Tool({
  hasOutput = false,
  running = false,
  failed = false,
  open,
  defaultOpen,
  onOpenChange,
  children,
  ...props
}: ToolProps) {
  const [userOpen, setUserOpen] = useState<boolean>();
  if (!hasOutput) {
    return (
      <ToolContext.Provider value={{ collapsible: false }}>
        <Trace>{children}</Trace>
      </ToolContext.Provider>
    );
  }
  return (
    <ToolContext.Provider value={{ collapsible: true }}>
      <Trace>
        <TraceCollapsible
          open={open ?? userOpen ?? defaultOpen ?? (running || failed)}
          onOpenChange={(value) => {
            setUserOpen(value);
            onOpenChange?.(value);
          }}
          {...props}
        >
          {children}
        </TraceCollapsible>
      </Trace>
    </ToolContext.Provider>
  );
}
export type ToolHeaderProps = {
  title?: string;
  rawTitle?: string;
  type: ToolUIPart["type"];
  state: ToolUIPart["state"] | "cancelled";
  className?: string;
};
const inlineStatusTone: Record<string, string> = {
  success: "text-success-foreground",
  error: "text-destructive",
  warning: "text-warning-foreground",
  running: "text-muted-foreground",
  neutral: "text-muted-foreground",
};
export function ToolHeader({ title, rawTitle, type, state, className }: ToolHeaderProps) {
  const { collapsible } = useContext(ToolContext);
  const presentation = statusPresentation(state);
  const fullTitle = title ?? type.split("-").slice(1).join("-");
  const line = (
    <TraceLine status={traceStatus(state)} className="w-full min-w-0">
      <TraceIcon className="shrink-0">
        <WrenchIcon />
      </TraceIcon>
      <TraceTitle className="min-w-0 flex-1 truncate" title={rawTitle || fullTitle}>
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
  );
  if (!collapsible) return line;
  return (
    <TraceCollapsibleTrigger className={cn("w-full min-w-0", className)}>
      {line}
    </TraceCollapsibleTrigger>
  );
}
export type ToolContentProps = ComponentProps<typeof TraceCollapsibleContent>;
export function ToolContent({ children, ...props }: ToolContentProps) {
  const { collapsible } = useContext(ToolContext);
  if (!collapsible) return null;
  return (
    <TraceCollapsibleContent keepMounted {...props}>
      {children}
    </TraceCollapsibleContent>
  );
}

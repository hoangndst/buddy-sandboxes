"use client";
import { useState, type ReactNode } from "react";
import { BrainIcon, SpinnerIcon } from "@phosphor-icons/react";
import {
  Trace,
  TraceCollapsible,
  TraceCollapsibleContent,
  TraceCollapsibleTrigger,
  TraceDescription,
  TraceIcon,
  TraceLine,
  TraceTitle,
} from "@/components/ui/trace";
import { activityFailureLabel } from "@/lib/activity-summary";
import { createHistoryCache } from "@/lib/event-history";
import { onClientCacheReset } from "@/lib/gateway-client";
import { traceStatus } from "@/lib/status";

// Remembers which groups the reader opened or closed, so the choice outlives a remount.
const opened = createHistoryCache<boolean>(200);
onClientCacheReset(opened.clear);

// A group of agent steps. After it mounts, only the reader opens or closes it.
export function ChainOfThought({
  id,
  title,
  children,
  status,
  current,
  failure,
  defaultOpen = false,
}: {
  id: string;
  title: string;
  children: ReactNode;
  status?: string;
  // What the agent is doing now, shown beside the title while the group is closed.
  current?: string;
  failure?: string;
  defaultOpen?: boolean;
}) {
  const [open, setOpen] = useState(() => opened.get(id) ?? defaultOpen);
  const state = traceStatus(status);
  const running = state === "running";
  // Only the failure label is red, so the summary keeps its usual look.
  const failureLabel = failure || activityFailureLabel(0, state === "error");
  return (
    <Trace>
      <TraceCollapsible
        open={open}
        onOpenChange={(next) => {
          opened.set(id, next);
          setOpen(next);
        }}
      >
        <TraceCollapsibleTrigger>
          <TraceLine status={state === "error" ? undefined : state}>
            <TraceIcon>
              {running ? (
                <SpinnerIcon className="animate-spin motion-reduce:animate-none" />
              ) : (
                <BrainIcon />
              )}
            </TraceIcon>
            <TraceTitle className="shrink-0">{title}</TraceTitle>
            {running && current && !open && (
              <TraceDescription className="min-w-0 shrink truncate">{current}</TraceDescription>
            )}
            {failureLabel && (
              <TraceDescription className="text-destructive">{failureLabel}</TraceDescription>
            )}
          </TraceLine>
        </TraceCollapsibleTrigger>
        <TraceCollapsibleContent keepMounted>
          <Trace>{children}</Trace>
        </TraceCollapsibleContent>
      </TraceCollapsible>
    </Trace>
  );
}

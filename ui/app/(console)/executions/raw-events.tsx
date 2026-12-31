"use client";

import { useState } from "react";
import { CodeIcon } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { CodeBlock, CodeBlockActions, CodeBlockContent, CodeBlockCopyButton } from "@/components/ui/code-block";
import { TraceCollapsible, TraceCollapsibleContent, TraceCollapsibleTrigger, TraceDescription, TraceIcon, TraceLine, TraceTitle } from "@/components/ui/trace";
import type { Frame } from "@/lib/execution-events";

const pageSize = 50;

function time(value?: string) {
  const date = value ? new Date(value) : undefined;
  return date && !Number.isNaN(date.getTime()) ? date.toLocaleTimeString([], { hour12: false }) : "";
}

// Short, flat events fit on one line.
function format(data: Frame["data"]) {
  const entries = Object.entries(data);
  const line = `{ ${entries.map(([key, value]) => `${JSON.stringify(key)}: ${JSON.stringify(value)}`).join(", ")} }`;
  return line.length <= 100 ? line : JSON.stringify(data, null, 2);
}

// Events exactly as the server sent them, before the timeline merges them.
export function RawEvents({ events, bounded }: { events: Frame[]; bounded: boolean }) {
  const [limit, setLimit] = useState(pageSize);
  return (
    <TraceCollapsible className={bounded ? "shrink-0 max-h-[50%] *:data-[slot=trace-collapsible-content]:flex *:data-[slot=trace-collapsible-content]:min-h-0 *:data-[slot=trace-collapsible-content]:flex-col" : "shrink-0"}>
      <TraceCollapsibleTrigger className="shrink-0">
        <TraceLine>
          <TraceIcon><CodeIcon /></TraceIcon>
          <TraceTitle>Raw events</TraceTitle>
          <TraceDescription>{events.length}</TraceDescription>
        </TraceLine>
      </TraceCollapsibleTrigger>
      {/* The panel clips its content, so the list inside it does the scrolling. */}
      <TraceCollapsibleContent className={bounded ? "flex min-h-0 flex-col" : undefined}>
        <div
          role="region"
          aria-label="Raw events"
          tabIndex={bounded ? 0 : undefined}
          className={bounded ? "min-h-0 overflow-y-auto outline-none focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-inset" : undefined}
        >
          <ol className="flex flex-col gap-2.5">
            {events.slice(0, limit).map((event) => {
              const json = format(event.data);
              return (
                <li key={event.seq} className="flex min-w-0 flex-col gap-1">
                  <p className="flex items-center gap-2 text-xs text-muted-foreground">
                    <span className="tabular-nums">#{event.seq}</span>
                    <span className="font-mono text-foreground">{event.type}</span>
                    {event.ts && <time dateTime={event.ts} className="ml-auto tabular-nums">{time(event.ts)}</time>}
                  </p>
                  <CodeBlock size="sm">
                    <CodeBlockActions><CodeBlockCopyButton value={json} /></CodeBlockActions>
                    <CodeBlockContent wrap className="max-h-48 data-wrap:wrap-anywhere">{json}</CodeBlockContent>
                  </CodeBlock>
                </li>
              );
            })}
          </ol>
          {events.length > limit && (
            <Button variant="outline" size="sm" className="mt-3" onClick={() => setLimit(limit + pageSize)}>
              Show {Math.min(pageSize, events.length - limit)} more
            </Button>
          )}
        </div>
      </TraceCollapsibleContent>
    </TraceCollapsible>
  );
}

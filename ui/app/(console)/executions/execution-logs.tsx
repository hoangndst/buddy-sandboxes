"use client";

import { TextSkeleton } from "@/components/loading-content";
import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowClockwise, MagnifyingGlass } from "@phosphor-icons/react";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { isHtmlResponse, readGatewayError } from "@/lib/gateway-error";
import { cn } from "@/lib/utils";
import { toast } from "@/components/ui/toast";

export function ExecutionLogs({ id, className }: { id: string; className?: string }) {
  const [logs, setLogs] = useState("");
  const [refreshing, setRefreshing] = useState(true);
  const [refreshKey, setRefreshKey] = useState(0);
  const [searchTerm, setSearchTerm] = useState("");
  const logOutputRef = useRef<HTMLPreElement>(null);
  const { matchingLogs, matchingLines } = useMemo(() => {
    const query = searchTerm.trim().toLowerCase();
    if (!query) return { matchingLogs: null, matchingLines: null };

    const lines = logs.split(/\r?\n/).filter((line) => line.toLowerCase().includes(query));
    return { matchingLogs: lines, matchingLines: lines.length };
  }, [logs, searchTerm]);

  useEffect(() => {
    let current = true;
    gatewayClientFetch(`/api/gateway/executions/${encodeURIComponent(id)}/logs`, { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) {
          throw new Error(await readGatewayError(response));
        }
        const text = await response.text();
        if (isHtmlResponse(response, text)) {
          throw new Error("Unexpected HTML response from gateway");
        }
        return text;
      })
      .then((text) => {
        if (current) {
          setLogs(text);
        }
      })
      .catch((cause: unknown) => {
        if (current) {
          toast.add({ title: "Could not load execution logs", description: cause instanceof Error ? cause.message : undefined, type: "error" });
          setLogs("");
        }
      })
      .finally(() => {
        if (current) setRefreshing(false);
      });
    return () => {
      current = false;
    };
  }, [id, refreshKey]);

  useEffect(() => {
    const output = logOutputRef.current;
    if (!output) return;
    if (searchTerm.trim()) {
      output.scrollTop = 0;
      return;
    }
    output.scrollTop = output.scrollHeight;
    const style = getComputedStyle(output);
    const line = Number.parseFloat(style.lineHeight) || 20;
    const padBottom = Number.parseFloat(style.paddingBottom) || 0;
    const box = output.getBoundingClientRect();
    const walker = document.createTreeWalker(output, NodeFilter.SHOW_TEXT);
    let clipped = 0;
    let node: Node | null;
    while ((node = walker.nextNode())) {
      const range = document.createRange();
      range.selectNodeContents(node);
      for (const rect of range.getClientRects()) {
        if (rect.bottom > box.top + 1 && rect.top < box.top + 1) {
          clipped = Math.ceil(box.top - rect.top);
          break;
        }
      }
      if (clipped) break;
    }
    if (clipped > 0 && clipped <= Math.max(padBottom, line)) {
      output.scrollTop = Math.max(0, output.scrollTop - clipped);
    }
  }, [logs, refreshKey, searchTerm]);

  return (
    <Card className={cn("flex min-h-[18rem] min-w-0 flex-col", className)}>
      <CardHeader className="flex shrink-0 flex-row items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <div className="relative w-full max-w-sm">
            <MagnifyingGlass aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input
              type="search"
              aria-label="Search logs"
              placeholder="Search logs"
              value={searchTerm}
              onChange={(event) => setSearchTerm(event.target.value)}
              className="pl-8"
            />
          </div>
          {matchingLines !== null && (
            <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline" aria-live="polite">
              {matchingLines} {matchingLines === 1 ? "matching line" : "matching lines"}
            </span>
          )}
        </div>
        <Button type="button" variant="outline" size="sm" onClick={() => { setRefreshing(true); setRefreshKey((key) => key + 1); }} disabled={refreshing}>
          {refreshing ? <Spinner data-icon="inline-start" aria-hidden="true" /> : <ArrowClockwise data-icon="inline-start" aria-hidden="true" />}
          Refresh
        </Button>
      </CardHeader>
      <CardContent className="flex min-h-0 min-w-0 flex-1 flex-col">
        {refreshing && !logs ? <TextSkeleton label="Loading execution logs" /> : <pre ref={logOutputRef} className="min-h-0 w-full flex-1 overflow-auto whitespace-pre-wrap [overflow-wrap:anywhere] rounded-md bg-muted p-4 font-mono text-xs leading-5">
            {matchingLines === 0 ? "No matching log lines." : matchingLogs ? (
              matchingLogs.map((line, index) => (
                <span key={index}>
                  {highlightLogMatches(line, searchTerm.trim())}
                  {index < matchingLogs.length - 1 ? "\n" : ""}
                </span>
              ))
            ) : logs || "No logs returned."}
        </pre>}
      </CardContent>
    </Card>
  );
}

function highlightLogMatches(line: string, query: string) {
  const escapedQuery = query.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const parts = line.split(new RegExp(`(${escapedQuery})`, "gi"));
  return parts.map((part, index) =>
    part.toLowerCase() === query.toLowerCase() ? (
      <mark key={index} className="rounded-sm bg-primary/30 text-foreground">{part}</mark>
    ) : part
  );
}

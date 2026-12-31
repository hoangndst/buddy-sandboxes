"use client";

import { useEffect, useState, type ReactNode } from "react";
import Link from "next/link";
import { CaretRightIcon, XCircleIcon } from "@phosphor-icons/react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { CodeBlock, CodeBlockActions, CodeBlockContent, CodeBlockCopyButton, CodeBlockHeader, CodeBlockTitle } from "@/components/ui/code-block";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { apiGet } from "@/lib/api-client";
import { describeExecutionError } from "@/lib/execution-error";
import { isCancelledOutcome } from "@/lib/execution-events";
import { onClientCacheReset } from "@/lib/gateway-client";
import { cn } from "@/lib/utils";

const loaded = new Map<string, string>();
onClientCacheReset(() => loaded.clear());

const titles: Record<string, string> = {
  budgetexceeded: "Budget exceeded",
  testtamperingdetected: "Tampering detected",
};

export function failureTitle(outcome: string, stage?: string) {
  if (isCancelledOutcome(outcome)) return "Execution canceled";
  const title = titles[outcome.toLowerCase()];
  if (title) return title;
  return stage === "waking" || stage === "starting" ? "Execution failed to start" : "Execution failed";
}

export function ErrorDetails({ value, formatted, label = "Full error" }: { value: string; formatted?: string; label?: string }) {
  return (
    <CodeBlock size="sm" className="bg-background">
      <CodeBlockHeader>
        <CodeBlockTitle>{label}</CodeBlockTitle>
        <CodeBlockActions>
          <CodeBlockCopyButton value={value} aria-label="Copy error" />
        </CodeBlockActions>
      </CodeBlockHeader>
      <CodeBlockContent wrap className="max-h-80 data-wrap:wrap-anywhere">{formatted ?? value}</CodeBlockContent>
    </CodeBlock>
  );
}

function Disclosure({ open, onOpenChange, extra, children }: { open: boolean; onOpenChange: (open: boolean) => void; extra?: ReactNode; children: ReactNode }) {
  return (
    <Collapsible open={open} onOpenChange={onOpenChange} className="flex min-w-0 flex-col gap-2">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <CollapsibleTrigger render={<Button variant="ghost" size="sm" className="group/details -ml-2 text-muted-foreground" />}>
          <CaretRightIcon data-icon="inline-start" aria-hidden="true" className="transition-transform group-aria-expanded/details:rotate-90" />
          {open ? "Hide details" : "Show details"}
        </CollapsibleTrigger>
        {extra}
      </div>
      <CollapsibleContent className="min-w-0">{children}</CollapsibleContent>
    </Collapsible>
  );
}

// A short summary of an error, with the full text one click away.
export function ExecutionErrorSummary({ message }: { message: string }) {
  const [open, setOpen] = useState(false);
  const error = describeExecutionError(message);
  if (!error) return null;
  if (!error.details) return error.summary;
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <p>{error.summary}</p>
      <Disclosure open={open} onOpenChange={setOpen}>
        <ErrorDetails value={error.details} formatted={error.formatted} />
      </Disclosure>
    </div>
  );
}

// Explains why an execution stopped. Pass `message` when it is known. Without it, the message is
// read from the execution only after the reader asks for it.
export function ExecutionFailure({
  id,
  outcome,
  stage,
  message,
  note,
  lazy = false,
  className,
}: {
  id: string;
  outcome: string;
  stage?: string;
  message?: string;
  note?: string;
  lazy?: boolean;
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  const [fetched, setFetched] = useState(() => loaded.get(id));
  const [loadFailed, setLoadFailed] = useState(false);
  const needsLoad = lazy && !message && open && fetched === undefined && !loadFailed;

  useEffect(() => {
    if (!needsLoad) return;
    const controller = new AbortController();
    apiGet<{ errorMessage?: string }>(`executions/${encodeURIComponent(id)}`, controller.signal)
      .then((execution) => {
        const text = execution.errorMessage ?? "";
        if (loaded.size > 50) loaded.clear();
        loaded.set(id, text);
        setFetched(text);
      })
      .catch(() => { if (!controller.signal.aborted) setLoadFailed(true); });
    return () => controller.abort();
  }, [id, needsLoad]);

  const error = describeExecutionError(message || fetched);
  const cancelled = isCancelledOutcome(outcome);
  const canLoad = lazy && !message;
  const expandable = Boolean(error?.details) || canLoad;
  const link = lazy && (
    <Button nativeButton={false} variant="ghost" size="sm" className="text-muted-foreground no-underline!" render={<Link prefetch={false} href={`/executions/${encodeURIComponent(id)}?tab=activity`} />}>
      View execution
    </Button>
  );

  return (
    <Alert
      role="status"
      variant={cancelled ? "default" : "destructive"}
      className={cn("gap-1 px-3 py-2.5", !cancelled && "border-destructive/30 bg-destructive/5", className)}
    >
      <XCircleIcon aria-hidden="true" />
      <AlertTitle className="text-sm">{failureTitle(outcome, stage)}</AlertTitle>
      <AlertDescription className="flex w-full min-w-0 flex-col gap-1.5 text-sm [&_p]:mb-0! text-foreground!">
        {error && <p className="text-pretty wrap-anywhere">{error.summary}</p>}
        {note && <p className="text-pretty text-muted-foreground">{note}</p>}
        {!error && !note && !canLoad && <p className="text-muted-foreground">No error details were recorded.</p>}
        {expandable && (
          <Disclosure
            open={open}
            onOpenChange={(next) => { setOpen(next); if (next) setLoadFailed(false); }}
            extra={link}
          >
            {needsLoad ? (
              <p className="text-muted-foreground">Loading details…</p>
            ) : loadFailed ? (
              <p className="text-muted-foreground">Could not load the details. Open the execution to see them.</p>
            ) : error ? (
              <ErrorDetails value={error.details ?? (message || fetched || "")} formatted={error.formatted} />
            ) : (
              <p className="text-muted-foreground">No error details were recorded.</p>
            )}
          </Disclosure>
        )}
        {!expandable && link && <div className="-ml-2 flex">{link}</div>}
      </AlertDescription>
    </Alert>
  );
}

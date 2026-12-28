"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { OptionSelect } from "@/components/connector-controls";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { connectorGet, errorMessage } from "@/lib/connector-client";
import { connectorHref, connectorLabel, type Connector, type ConnectorAuditEvent } from "@/lib/connector-types";

const ALL = "__all__";
const decisions = [
  { value: ALL, label: "All decisions" },
  { value: "allow", label: "Allow" },
  { value: "deny", label: "Deny" },
  { value: "error", label: "Error" },
];

function DecisionBadge({ decision }: { decision: string }) {
  const variant = decision === "allow" ? "success" : decision === "deny" ? "warning" : decision === "error" ? "destructive" : "outline";
  return <Badge variant={variant}>{decisions.find((item) => item.value === decision)?.label ?? decision}</Badge>;
}

export function ConnectorAudit({ connectors = [], fixedSlug }: { connectors?: Connector[]; fixedSlug?: string }) {
  const [slug, setSlug] = useState(fixedSlug ?? ALL);
  const [taskInput, setTaskInput] = useState("");
  const [taskId, setTaskId] = useState("");
  const [decision, setDecision] = useState(ALL);
  const [events, setEvents] = useState<ConnectorAuditEvent[]>();
  const [nextCursor, setNextCursor] = useState<string>();
  const [error, setError] = useState("");
  const [loadingMore, setLoadingMore] = useState(false);
  const generation = useRef(0);

  useEffect(() => {
    const timer = window.setTimeout(() => setTaskId(taskInput.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [taskInput]);

  const load = useCallback(async (cursor?: string, signal?: AbortSignal) => {
    const current = cursor ? generation.current : ++generation.current;
    const params = new URLSearchParams({ limit: "50" });
    if (slug !== ALL) params.set("slug", slug);
    if (taskId) params.set("taskId", taskId);
    if (decision !== ALL) params.set("decision", decision);
    if (cursor) params.set("cursor", cursor);
    const body = await connectorGet<{ events: ConnectorAuditEvent[] | null; nextCursor?: string }>(`connector-audit-events?${params.toString()}`, signal);
    if (signal?.aborted || current !== generation.current) return;
    setEvents((previous) => (cursor ? [...(previous ?? []), ...(body.events ?? [])] : body.events ?? []));
    setNextCursor(body.nextCursor || undefined);
    setError("");
  }, [slug, taskId, decision]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => {
        setEvents(undefined);
        setNextCursor(undefined);
        return load(undefined, controller.signal);
      })
      .catch((cause) => { if (!controller.signal.aborted) setError(errorMessage(cause)); });
    return () => controller.abort();
  }, [load]);

  async function loadMore() {
    if (!nextCursor) return;
    setLoadingMore(true);
    try {
      await load(nextCursor);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setLoadingMore(false);
    }
  }

  const filtered = Boolean(taskId) || decision !== ALL || (!fixedSlug && slug !== ALL);

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex flex-wrap gap-2">
        {!fixedSlug && (
          <OptionSelect
            label="Filter by connector"
            className="w-full sm:w-48"
            value={slug}
            options={[{ value: ALL, label: "All connectors" }, ...connectors.map((item) => ({ value: item.slug, label: connectorLabel(item) }))]}
            onChange={setSlug}
          />
        )}
        <OptionSelect label="Filter by decision" className="w-full sm:w-40" value={decision} options={decisions} onChange={setDecision} />
        <Input aria-label="Filter by task ID" className="w-full font-mono sm:w-64" value={taskInput} onChange={(event) => setTaskInput(event.target.value)} placeholder="Filter by task ID" />
      </div>

      {error ? (
        <LoadError title="Could not load audit log" message={error} onRetry={() => void load().catch((cause) => setError(errorMessage(cause)))} />
      ) : events === undefined ? (
        <TableSkeleton label="Loading audit log" />
      ) : events.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyTitle>{filtered ? "No matching events" : "No audit events yet"}</EmptyTitle>
            <EmptyDescription>{filtered ? "Try a different filter." : "Gateway decisions appear here after a bound connector is used."}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <>
          <div className="min-w-0 overflow-x-auto border">
            <Table className="table-fixed" aria-label="Connector audit log">
              <TableHeader>
                <TableRow>
                  <TableHead className="w-full min-w-0">Request</TableHead>
                  {!fixedSlug && <TableHead className="hidden w-36 md:table-cell">Connector</TableHead>}
                  <TableHead className="w-20">Decision</TableHead>
                  <TableHead className="hidden w-16 sm:table-cell">Status</TableHead>
                  <TableHead className="hidden w-24 sm:table-cell">Time</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {events.map((event) => (
                  <TableRow key={event.id}>
                    <TableCell className="min-w-0 whitespace-normal">
                      <span className="block wrap-anywhere font-mono text-xs"><span className="text-muted-foreground">{event.method}</span> {event.path}</span>
                      {event.reason && <span className="block wrap-anywhere text-xs text-muted-foreground">{event.reason}</span>}
                      <span className="flex flex-wrap gap-x-3 text-xs text-muted-foreground">
                        {!fixedSlug && <Link className="font-mono hover:underline md:hidden" href={connectorHref(event.connectorSlug)}>{event.connectorSlug}</Link>}
                        <span className="font-mono sm:hidden">{event.statusCode}</span>
                        <RelativeTime className="sm:hidden" value={event.createdAt} />
                        {event.taskId && <Link className="max-w-full truncate font-mono hover:underline" href={`/tasks/${encodeURIComponent(event.taskId)}`}>{event.taskId}</Link>}
                        {event.executionId && <Link className="max-w-full truncate font-mono hover:underline" href={`/executions/${encodeURIComponent(event.executionId)}`}>{event.executionId}</Link>}
                      </span>
                    </TableCell>
                    {!fixedSlug && (
                      <TableCell className="hidden truncate font-mono md:table-cell" title={event.connectorSlug}>
                        <Link className="hover:underline" href={connectorHref(event.connectorSlug)}>{event.connectorSlug}</Link>
                      </TableCell>
                    )}
                    <TableCell><DecisionBadge decision={event.decision} /></TableCell>
                    <TableCell className="hidden font-mono tabular-nums sm:table-cell">{event.statusCode}</TableCell>
                    <TableCell className="hidden whitespace-nowrap text-muted-foreground sm:table-cell"><RelativeTime value={event.createdAt} /></TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          {nextCursor && (
            <Button variant="outline" className="self-center" disabled={loadingMore} onClick={() => void loadMore()}>
              {loadingMore && <Spinner data-icon="inline-start" />}
              Load more
            </Button>
          )}
        </>
      )}
    </div>
  );
}

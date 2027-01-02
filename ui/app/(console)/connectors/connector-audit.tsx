"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { ListMagnifyingGlassIcon, MagnifyingGlassIcon } from "@phosphor-icons/react";
import { OptionSelect } from "@/components/connector-controls";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useRefreshOnReturn } from "@/hooks/use-refresh-on-return";
import { apiGet, errorMessage } from "@/lib/api-client";
import { connectorHref, connectorOptionLabel, type Connector, type ConnectorAuditEvent } from "@/lib/connector-types";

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

export function ConnectorAudit({ connectors = [], fixedSlug, active = true }: { connectors?: Connector[]; fixedSlug?: string; active?: boolean }) {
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
    const body = await apiGet<{ events: ConnectorAuditEvent[] | null; nextCursor?: string }>(`connector-audit-events?${params.toString()}`, signal);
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

  const reload = () => load().catch((cause) => setError(errorMessage(cause)));
  useRefreshOnReturn(active, reload);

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
    <div className="@container flex min-w-0 flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <InputGroup className={fixedSlug ? "min-w-0 flex-1 @2xl:max-w-64" : "w-full @2xl:max-w-64"}>
          <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
          <InputGroupInput type="search" aria-label="Filter by task ID" className="font-mono" value={taskInput} onChange={(event) => setTaskInput(event.target.value)} placeholder="Task ID" />
        </InputGroup>
        {!fixedSlug && (
          <OptionSelect
            label="Filter by connector"
            className="min-w-0 flex-1 @2xl:w-48 @2xl:flex-none"
            value={slug}
            options={[{ value: ALL, label: "All connectors" }, ...connectors.map((item) => ({ value: item.slug, label: connectorOptionLabel(item) }))]}
            onChange={setSlug}
          />
        )}
        <OptionSelect label="Filter by decision" className={fixedSlug ? "w-36 shrink-0 @2xl:w-40" : "min-w-0 flex-1 @2xl:w-40 @2xl:flex-none"} value={decision} options={decisions} onChange={setDecision} />
      </div>

      {error ? (
        <LoadError title="Could not load audit log" message={error} onRetry={() => void reload()} />
      ) : events === undefined ? (
        <TableSkeleton label="Loading audit log" />
      ) : events.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon"><ListMagnifyingGlassIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>{filtered ? "No matching events" : "No audit events"}</EmptyTitle>
          </EmptyHeader>
        </Empty>
      ) : (
        <>
          <div className="min-w-0 overflow-x-auto rounded-lg border">
            <Table className="table-fixed" aria-label="Connector audit log">
              <TableHeader>
                <TableRow>
                  <TableHead className="w-full min-w-0">Request</TableHead>
                  {!fixedSlug && <TableHead className="hidden w-36 @xl:table-cell">Connector</TableHead>}
                  <TableHead className="hidden w-40 @4xl:table-cell">Task</TableHead>
                  <TableHead className="w-24">Decision</TableHead>
                  <TableHead className="hidden w-16 @lg:table-cell">Status</TableHead>
                  <TableHead className="hidden w-24 @lg:table-cell">Time</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {events.map((event) => {
                  const hasRun = Boolean(event.taskId || event.executionId);
                  const metaHidden = hasRun ? "@4xl:hidden" : fixedSlug ? "@lg:hidden" : "@xl:hidden";
                  return (
                    <TableRow key={event.id}>
                      <TableCell className="min-w-0 whitespace-normal">
                        <span className="block whitespace-normal break-all font-mono" title={`${event.method} ${event.path}`}><span className="text-muted-foreground">{event.method}</span> {event.path}</span>
                        {event.reason && <span className="block whitespace-normal break-all font-mono text-muted-foreground" title={event.reason}>{event.reason}</span>}
                        <span className={`flex min-w-0 flex-wrap items-center gap-x-3 text-muted-foreground ${metaHidden}`}>
                          {!fixedSlug && <Link className="max-w-full whitespace-normal break-all font-mono hover:underline @xl:hidden" href={connectorHref(event.connectorSlug)}>{event.connectorSlug}</Link>}
                          <span className="shrink-0 font-mono tabular-nums @lg:hidden">{event.statusCode}</span>
                          <RelativeTime className="shrink-0 whitespace-nowrap @lg:hidden" value={event.createdAt} />
                          {hasRun && (
                            <span className="flex w-full min-w-0 flex-col gap-0.5 @xl:w-auto">
                              {event.taskId && <Link prefetch={false} className="min-w-0 break-all font-mono hover:underline" title={event.taskId} href={`/tasks/${encodeURIComponent(event.taskId)}`}>{event.taskId}</Link>}
                              {event.executionId && <Link prefetch={false} className="min-w-0 break-all font-mono hover:underline" title={event.executionId} href={`/executions/${encodeURIComponent(event.executionId)}`}>{event.executionId}</Link>}
                            </span>
                          )}
                        </span>
                      </TableCell>
                      {!fixedSlug && (
                        <TableCell className="hidden min-w-0 whitespace-normal break-all font-mono @xl:table-cell" title={event.connectorSlug}>
                          <Link className="hover:underline" href={connectorHref(event.connectorSlug)}>{event.connectorSlug}</Link>
                        </TableCell>
                      )}
                      <TableCell className="hidden min-w-0 whitespace-normal font-mono text-xs text-muted-foreground @4xl:table-cell">
                        {event.taskId && <Link prefetch={false} className="block break-all hover:underline" href={`/tasks/${encodeURIComponent(event.taskId)}`} title={event.taskId}>{event.taskId}</Link>}
                        {event.executionId && <Link prefetch={false} className="block break-all hover:underline" href={`/executions/${encodeURIComponent(event.executionId)}`} title={event.executionId}>{event.executionId}</Link>}
                        {!event.taskId && !event.executionId && "-"}
                      </TableCell>
                      <TableCell><DecisionBadge decision={event.decision} /></TableCell>
                      <TableCell className="hidden font-mono tabular-nums @lg:table-cell">{event.statusCode}</TableCell>
                      <TableCell className="hidden whitespace-nowrap text-muted-foreground @lg:table-cell"><RelativeTime value={event.createdAt} /></TableCell>
                    </TableRow>
                  );
                })}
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

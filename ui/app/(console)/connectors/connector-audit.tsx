"use client";

import { useCallback, useEffect, useState } from "react";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { connectorGet } from "@/lib/connector-client";
import type { Connector, ConnectorAuditEvent } from "@/lib/connector-types";

const ALL = "__all__";
const decisionItems = { [ALL]: "All decisions", allow: "Allow", deny: "Deny", error: "Error" };

function decisionVariant(decision: string) {
  if (decision === "allow") return "success" as const;
  if (decision === "deny") return "warning" as const;
  if (decision === "error") return "destructive" as const;
  return "outline" as const;
}

export function ConnectorAudit({ connectors }: { connectors: Connector[] }) {
  const [slug, setSlug] = useState(ALL);
  const [taskId, setTaskId] = useState("");
  const [decision, setDecision] = useState(ALL);
  const [events, setEvents] = useState<ConnectorAuditEvent[]>();
  const [nextCursor, setNextCursor] = useState<string>();
  const [error, setError] = useState("");
  const [loadingMore, setLoadingMore] = useState(false);

  const load = useCallback(async (cursor?: string, append = false, signal?: AbortSignal) => {
    const params = new URLSearchParams({ limit: "50" });
    if (slug !== ALL) params.set("slug", slug);
    if (taskId.trim()) params.set("taskId", taskId.trim());
    if (decision !== ALL) params.set("decision", decision);
    if (cursor) params.set("cursor", cursor);
    const body = await connectorGet<{ events: ConnectorAuditEvent[] | null; nextCursor?: string }>(
      `connector-audit-events?${params.toString()}`,
      signal,
    );
    if (signal?.aborted) return;
    setEvents((current) => (append ? [...(current ?? []), ...(body.events ?? [])] : body.events ?? []));
    setNextCursor(body.nextCursor);
    setError("");
  }, [slug, taskId, decision]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => {
        setEvents(undefined);
        return load(undefined, false, controller.signal);
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
      });
    return () => controller.abort();
  }, [load]);

  async function loadMore() {
    if (!nextCursor) return;
    setLoadingMore(true);
    try {
      await load(nextCursor, true);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setLoadingMore(false);
    }
  }

  const slugItems = Object.fromEntries([[ALL, "All connectors"], ...connectors.map((item) => [item.slug, item.displayName || item.slug])]);

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex flex-wrap gap-3">
        <Field className="w-full sm:w-48">
          <FieldLabel htmlFor="audit-slug">Connector</FieldLabel>
          <Select items={slugItems} value={slug} onValueChange={(next) => { if (next) setSlug(next); }}>
            <SelectTrigger id="audit-slug" className="w-full"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value={ALL}>All connectors</SelectItem>
                {connectors.map((item) => (
                  <SelectItem key={item.slug} value={item.slug}>{item.displayName || item.slug}</SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </Field>
        <Field className="w-full sm:w-56">
          <FieldLabel htmlFor="audit-task">Task ID</FieldLabel>
          <Input id="audit-task" value={taskId} onChange={(event) => setTaskId(event.target.value)} placeholder="Filter by task" />
        </Field>
        <Field className="w-full sm:w-40">
          <FieldLabel htmlFor="audit-decision">Decision</FieldLabel>
          <Select items={decisionItems} value={decision} onValueChange={(next) => { if (next) setDecision(next); }}>
            <SelectTrigger id="audit-decision" className="w-full"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value={ALL}>All decisions</SelectItem>
                <SelectItem value="allow">Allow</SelectItem>
                <SelectItem value="deny">Deny</SelectItem>
                <SelectItem value="error">Error</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </Field>
      </div>

      {error ? (
        <LoadError title="Could not load connector activity" message={error} onRetry={() => void load().catch((cause) => setError(cause instanceof Error ? cause.message : String(cause)))} />
      ) : events === undefined ? (
        <TableSkeleton label="Loading connector activity" />
      ) : events.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyTitle>No connector activity</EmptyTitle>
            <EmptyDescription>Gateway decisions appear here after a bound connector is used.</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <>
          <div className="min-w-0 overflow-x-auto border">
            <Table className="table-fixed" aria-label="Connector activity">
              <TableHeader>
                <TableRow>
                  <TableHead className="w-36">Time</TableHead>
                  <TableHead className="w-32">Connector</TableHead>
                  <TableHead className="hidden w-20 sm:table-cell">Method</TableHead>
                  <TableHead className="w-full min-w-0">Path</TableHead>
                  <TableHead className="w-24">Decision</TableHead>
                  <TableHead className="hidden w-20 lg:table-cell">Status</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {events.map((event) => (
                  <TableRow key={event.id}>
                    <TableCell className="whitespace-nowrap text-muted-foreground" title={new Date(event.createdAt).toLocaleString()}>
                      {new Date(event.createdAt).toLocaleString()}
                    </TableCell>
                    <TableCell className="truncate font-mono" title={event.connectorSlug}>{event.connectorSlug}</TableCell>
                    <TableCell className="hidden font-mono sm:table-cell">{event.method}</TableCell>
                    <TableCell className="min-w-0 whitespace-normal">
                      <span className="block wrap-anywhere font-mono text-xs">{event.path}</span>
                      {event.reason && <span className="block text-xs text-muted-foreground">{event.reason}</span>}
                      {event.taskId && <span className="block truncate text-xs text-muted-foreground">Task {event.taskId}</span>}
                    </TableCell>
                    <TableCell><Badge variant={decisionVariant(event.decision)}>{event.decision}</Badge></TableCell>
                    <TableCell className="hidden font-mono tabular-nums lg:table-cell">{event.statusCode}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          {nextCursor ? (
            <Button variant="outline" disabled={loadingMore} onClick={() => void loadMore()}>
              {loadingMore ? "Loading" : "Load more"}
            </Button>
          ) : null}
        </>
      )}
    </div>
  );
}

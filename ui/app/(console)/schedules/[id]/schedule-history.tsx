"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { ClockIcon } from "@phosphor-icons/react";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { StatusBadge } from "@/components/status-badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import {
  describeCron,
  formatRunDuration,
  formatScheduleDateTime,
  resolveScheduleTimeZone,
  type Schedule,
  type ScheduleRun,
} from "@/lib/schedule";

const statusItems = {
  all: "All statuses",
  pending: "Pending",
  running: "Running",
  waiting_for_input: "Waiting for input",
  verifying: "Verifying",
  succeeded: "Succeeded",
  failed: "Failed",
  cancelled: "Cancelled",
  BudgetExceeded: "Budget exceeded",
  TestTamperingDetected: "Tampering detected",
};

type RunsPage = {
  tasks?: ScheduleRun[] | null;
  nextCursor?: string;
  total?: number;
};

function runSummary(prompt: string, fallback: string) {
  const firstLine = prompt
    .split(/\r?\n/)
    .map((line) => line.trim())
    .find(Boolean);
  return firstLine?.replace(/\s+/g, " ") || fallback;
}

export function ScheduleHistory({ schedule }: { schedule: Schedule }) {
  const [runs, setRuns] = useState<ScheduleRun[]>();
  const [total, setTotal] = useState<number>();
  const [nextCursor, setNextCursor] = useState("");
  const [cursors, setCursors] = useState<string[]>([""]);
  const [status, setStatus] = useState("all");
  const [error, setError] = useState("");
  const [agentName, setAgentName] = useState(schedule.agentId);
  const loadController = useRef<AbortController | null>(null);
  const timeZone = resolveScheduleTimeZone(schedule.timezone);

  const load = useCallback(
    async (cursor: string, statusFilter: string, signal?: AbortSignal) => {
      const query = new URLSearchParams({ limit: "50", includeTotal: "true" });
      if (cursor) query.set("cursor", cursor);
      if (statusFilter !== "all") query.set("status", statusFilter);
      const response = await gatewayClientFetch(
        `/api/gateway/schedules/${encodeURIComponent(schedule.id)}/runs?${query}`,
        { cache: "no-store", signal },
      );
      if (!response.ok) throw new Error(await readGatewayError(response));
      const body = (await response.json()) as RunsPage;
      if (signal?.aborted) return;
      setRuns(body.tasks ?? []);
      setTotal(typeof body.total === "number" ? body.total : undefined);
      setNextCursor(body.nextCursor ?? "");
      setError("");
    },
    [schedule.id],
  );

  const startLoad = useCallback(
    (cursor: string, statusFilter: string) => {
      loadController.current?.abort();
      const controller = new AbortController();
      loadController.current = controller;
      void load(cursor, statusFilter, controller.signal).catch((cause) => {
        if (!controller.signal.aborted) {
          setRuns(undefined);
          setError(cause instanceof Error ? cause.message : String(cause));
        }
      });
    },
    [load],
  );

  useEffect(() => {
    startLoad(cursors[cursors.length - 1] ?? "", status);
    return () => loadController.current?.abort();
  }, [cursors, startLoad, status]);

  useEffect(() => {
    const controller = new AbortController();
    void gatewayClientFetch("/api/gateway/agents", { cache: "no-store", signal: controller.signal })
      .then(async (response) => {
        if (!response.ok) return;
        const body = (await response.json()) as { agents?: { id: string; name: string }[]; items?: { id: string; name: string }[] };
        const agents = body.agents ?? body.items ?? [];
        const match = agents.find((agent) => agent.id === schedule.agentId);
        if (match?.name && !controller.signal.aborted) setAgentName(match.name);
      })
      .catch(() => undefined);
    return () => controller.abort();
  }, [schedule.agentId]);

  const retry = () => {
    setError("");
    setRuns(undefined);
    startLoad(cursors[cursors.length - 1] ?? "", status);
  };

  const hasFilter = status !== "all";
  const emptySchedule = Boolean(runs && runs.length === 0 && !hasFilter && cursors.length === 1);
  const emptyFilter = Boolean(runs && runs.length === 0 && hasFilter);
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <Card>
        <CardHeader>
          <CardTitle>Details</CardTitle>
        </CardHeader>
        <CardContent>
          <dl className="grid gap-3 text-xs sm:grid-cols-2 xl:grid-cols-3">
            <div className="flex items-start justify-between gap-3 sm:flex-col sm:justify-start">
              <dt className="text-muted-foreground">Status</dt>
              <dd>
                <StatusBadge
                  status={schedule.suspended ? "paused" : "active"}
                  label={schedule.suspended ? "Paused" : "Active"}
                />
              </dd>
            </div>
            <div className="flex items-start justify-between gap-3 sm:flex-col sm:justify-start">
              <dt className="text-muted-foreground">Agent</dt>
              <dd className="min-w-0 wrap-anywhere sm:text-left">
                <Link className="hover:underline" href={`/agents/${encodeURIComponent(schedule.agentId)}`}>
                  {agentName}
                </Link>
              </dd>
            </div>
            <div className="flex items-start justify-between gap-3 sm:flex-col sm:justify-start">
              <dt className="text-muted-foreground">Cadence</dt>
              <dd className="min-w-0 wrap-anywhere">{describeCron(schedule.cronExpr)}</dd>
            </div>
            <div className="flex items-start justify-between gap-3 sm:flex-col sm:justify-start">
              <dt className="text-muted-foreground">Cron</dt>
              <dd className="min-w-0 wrap-anywhere font-mono">{schedule.cronExpr}</dd>
            </div>
            <div className="flex items-start justify-between gap-3 sm:flex-col sm:justify-start">
              <dt className="text-muted-foreground">Schedule timezone</dt>
              <dd className="min-w-0 wrap-anywhere">{schedule.timezone}</dd>
            </div>
            <div className="flex items-start justify-between gap-3 sm:flex-col sm:justify-start">
              <dt className="text-muted-foreground">Next run</dt>
              <dd className="min-w-0 wrap-anywhere">
                {schedule.suspended ? "Paused" : formatScheduleDateTime(schedule.nextRunAt, timeZone) || "-"}
              </dd>
            </div>
            <div className="flex items-start justify-between gap-3 sm:flex-col sm:justify-start">
              <dt className="text-muted-foreground">Last run</dt>
              <dd className="min-w-0 wrap-anywhere">
                {schedule.lastRunAt ? formatScheduleDateTime(schedule.lastRunAt, timeZone) : "Never"}
              </dd>
            </div>
            {schedule.lastTaskId ? (
              <div className="flex items-start justify-between gap-3 sm:flex-col sm:justify-start">
                <dt className="text-muted-foreground">Last task</dt>
                <dd className="min-w-0 wrap-anywhere">
                  <Link className="font-mono hover:underline" href={`/tasks/${encodeURIComponent(schedule.lastTaskId)}`}>
                    {schedule.lastTaskId}
                  </Link>
                </dd>
              </div>
            ) : null}
            {schedule.threadId ? (
              <div className="flex items-start justify-between gap-3 sm:flex-col sm:justify-start">
                <dt className="text-muted-foreground">Thread</dt>
                <dd className="min-w-0 wrap-anywhere">
                  <Link className="font-mono hover:underline" href={`/threads/${encodeURIComponent(schedule.threadId)}`}>
                    {schedule.threadId}
                  </Link>
                </dd>
              </div>
            ) : null}
          </dl>
        </CardContent>
      </Card>

      <section className="flex min-w-0 flex-col gap-4" aria-labelledby="schedule-runs-heading">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div className="flex min-w-0 flex-col gap-1">
            <h2 id="schedule-runs-heading" className="text-sm font-medium">
              Run history
              {typeof total === "number" ? (
                <span className="ml-2 font-mono text-xs font-normal tabular-nums text-muted-foreground">{total}</span>
              ) : null}
            </h2>
            <p className="text-xs text-muted-foreground">Times shown in {timeZone}.</p>
          </div>
          <Select
            items={statusItems}
            value={status}
            onValueChange={(next) => {
              if (!next || next === status) return;
              setRuns(undefined);
              setCursors([""]);
              setStatus(next);
            }}
          >
            <SelectTrigger className="w-full sm:w-44" aria-label="Filter by status">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {Object.entries(statusItems).map(([value, label]) => (
                  <SelectItem key={value} value={value}>
                    {label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>

        {error ? (
          <LoadError title="Could not load run history" message={error} onRetry={retry} />
        ) : !runs ? (
          <TableSkeleton label="Loading run history" />
        ) : emptySchedule ? (
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <ClockIcon aria-hidden="true" />
              </EmptyMedia>
              <EmptyTitle>No runs yet</EmptyTitle>
              <EmptyDescription>Runs appear here after this schedule starts a task.</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : emptyFilter ? (
          <Empty className="border">
            <EmptyHeader>
              <EmptyTitle>No matching runs</EmptyTitle>
              <EmptyDescription>Try a different status filter.</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <>
            <div className="min-w-0 overflow-x-auto rounded-xl border bg-card">
              <Table className="table-fixed">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-full min-w-0">Run</TableHead>
                    <TableHead className="w-36">Status</TableHead>
                    <TableHead className="hidden w-40 whitespace-normal md:table-cell lg:w-64">Started</TableHead>
                    <TableHead className="hidden w-40 whitespace-normal lg:table-cell xl:w-64">Completed</TableHead>
                    <TableHead className="hidden w-24 xl:table-cell">Duration</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {runs.map((run) => {
                    const started = formatScheduleDateTime(run.createdAt, timeZone);
                    const completed = formatScheduleDateTime(run.completedAt, timeZone);
                    const duration = formatRunDuration(run.createdAt, run.completedAt, run.status);
                    const summary = runSummary(run.prompt, run.id);
                    const fullPrompt = run.prompt.trim();
                    return (
                      <TableRow key={run.id}>
                        <TableCell className="min-w-0 whitespace-normal">
                          <Link
                            className="block min-w-0 truncate font-medium hover:underline"
                            href={`/tasks/${encodeURIComponent(run.id)}`}
                            title={fullPrompt || run.id}
                          >
                            {summary}
                          </Link>
                          <span className="mt-0.5 block truncate font-mono text-xs text-muted-foreground" title={run.id}>
                            {run.id}
                          </span>
                          <span className="mt-0.5 block text-xs text-muted-foreground md:hidden">
                            {started || "-"}
                          </span>
                          {run.threadId ? (
                            <Link
                              className="mt-0.5 block truncate text-xs text-muted-foreground hover:underline"
                              href={`/threads/${encodeURIComponent(run.threadId)}`}
                            >
                              Open thread
                            </Link>
                          ) : null}
                        </TableCell>
                        <TableCell>
                          <StatusBadge status={run.status} />
                        </TableCell>
                        <TableCell className="hidden w-40 whitespace-normal text-muted-foreground md:table-cell lg:w-64">
                          {started || "-"}
                        </TableCell>
                        <TableCell className="hidden w-40 whitespace-normal text-muted-foreground lg:table-cell xl:w-64">
                          {completed || "-"}
                        </TableCell>
                        <TableCell className="hidden whitespace-nowrap font-mono text-xs tabular-nums text-muted-foreground xl:table-cell">
                          {duration || "-"}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
            {cursors.length > 1 || nextCursor ? (
              <div className="flex items-center justify-end gap-2">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={cursors.length <= 1}
                  onClick={() => {
                    setRuns(undefined);
                    setCursors((current) => current.slice(0, -1));
                  }}
                >
                  Previous
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={!nextCursor}
                  onClick={() => {
                    if (!nextCursor) return;
                    setRuns(undefined);
                    setCursors((current) => [...current, nextCursor]);
                  }}
                >
                  Next
                </Button>
              </div>
            ) : null}
          </>
        )}
      </section>
    </div>
  );
}

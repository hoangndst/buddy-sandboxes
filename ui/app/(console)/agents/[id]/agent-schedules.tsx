"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { StatusBadge } from "@/components/status-badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyContent, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { TableSkeleton } from "@/components/loading-content";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { formatRelativeTime } from "@/lib/relative-time";
import { describeCron, type Schedule } from "@/lib/schedule";

export function AgentSchedules({ agentId }: { agentId: string }) {
  const [schedules, setSchedules] = useState<Schedule[] | null>();
  const [error, setError] = useState("");

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const response = await gatewayClientFetch("/api/gateway/schedules", { cache: "no-store", signal });
    if (!response.ok) throw new Error(await readGatewayError(response));
    const body = (await response.json()) as { schedules?: Schedule[] | null };
    if (!signal?.aborted) {
      setSchedules((body.schedules ?? []).filter((schedule) => schedule.agentId === agentId));
      setError("");
    }
  }, [agentId]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => {
        if (!controller.signal.aborted) {
          setSchedules(null);
          setError(cause instanceof Error ? cause.message : String(cause));
        }
      });
    return () => controller.abort();
  }, [refresh]);

  const createHref = `/schedules/new?agent=${encodeURIComponent(agentId)}`;
  const listHref = "/schedules";
  const rows = schedules ?? [];

  return (
    <Card>
      <CardHeader className="max-sm:grid-cols-1">
        <CardTitle>
          Schedules
          {schedules ? (
            <span className="ml-2 font-mono text-xs font-normal tabular-nums text-muted-foreground">{schedules.length}</span>
          ) : null}
        </CardTitle>
        <CardAction className="flex flex-wrap items-center gap-2 max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-2 max-sm:justify-self-start">
          <Button variant="ghost" size="sm" nativeButton={false} render={<Link href={listHref} />}>
            View all schedules
          </Button>
          <Button variant="outline" size="sm" nativeButton={false} render={<Link href={createHref} />}>
            Create schedule
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        {error ? (
          <p className="text-sm text-muted-foreground">{error}</p>
        ) : schedules === undefined ? (
          <TableSkeleton label="Loading schedules" rows={2} />
        ) : !rows.length ? (
          <Empty>
            <EmptyHeader>
              <EmptyTitle>No schedules for this agent</EmptyTitle>
            </EmptyHeader>
            <EmptyContent>
              <Button variant="outline" nativeButton={false} render={<Link href={createHref} />}>
                Create schedule
              </Button>
            </EmptyContent>
          </Empty>
        ) : (
          <div className="min-w-0 overflow-x-auto rounded-lg border">
            <Table className="table-fixed">
              <TableHeader>
                <TableRow>
                  <TableHead className="w-full min-w-0">Name</TableHead>
                  <TableHead className="hidden w-44 lg:table-cell">Schedule</TableHead>
                  <TableHead className="hidden w-28 lg:table-cell">Next run</TableHead>
                  <TableHead className="w-28">Status</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((schedule) => (
                  <TableRow key={schedule.id}>
                    <TableCell className="min-w-0">
                      <Link prefetch={false}
                        className="block truncate font-medium hover:underline"
                        href={`/schedules/${encodeURIComponent(schedule.id)}`}
                        title={schedule.name}
                      >
                        {schedule.name}
                      </Link>
                      <span className="mt-0.5 block text-xs text-muted-foreground lg:hidden">
                        {describeCron(schedule.cronExpr)}
                      </span>
                      <span className="mt-0.5 block text-xs text-muted-foreground lg:hidden">
                        {schedule.suspended ? "Paused" : formatRelativeTime(schedule.nextRunAt) || "Scheduled"}
                      </span>
                    </TableCell>
                    <TableCell className="hidden lg:table-cell">
                      <span className="block truncate">{describeCron(schedule.cronExpr)}</span>
                      <span className="block truncate text-xs text-muted-foreground">{schedule.timezone}</span>
                    </TableCell>
                    <TableCell className="hidden whitespace-nowrap text-muted-foreground lg:table-cell">
                      {schedule.suspended ? "Paused" : formatRelativeTime(schedule.nextRunAt) || "-"}
                    </TableCell>
                    <TableCell>
                      <StatusBadge
                        status={schedule.suspended ? "paused" : "active"}
                        label={schedule.suspended ? "Paused" : "Active"}
                      />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

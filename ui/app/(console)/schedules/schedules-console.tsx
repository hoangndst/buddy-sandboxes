"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { useStatusState } from "@/hooks/use-query-state";
import { scheduleStatuses } from "@/lib/query-state";
import Link from "next/link";
import { ClockIcon, DotsThreeIcon, MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { StatusBadge } from "@/components/status-badge";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { formatRelativeTime } from "@/lib/relative-time";
import { describeCron, type Schedule } from "@/lib/schedule";

type StatusFilter = (typeof scheduleStatuses)[number];

export function SchedulesConsole() {
  const [schedules, setSchedules] = useState<Schedule[]>();
  const [agents, setAgents] = useState<Agent[]>([]);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [status, setStatus] = useStatusState(scheduleStatuses, "all");
  const [pending, setPending] = useState<string>();
  const [target, setTarget] = useState<Schedule>();
  const [deleting, setDeleting] = useState(false);

  // Schedule changes leave agents alone, so later refreshes skip them.
  const refresh = useCallback(async (signal?: AbortSignal, withAgents = true) => {
    const [scheduleResponse, agentResponse] = await Promise.all([
      gatewayClientFetch("/api/gateway/schedules", { cache: "no-store", signal }),
      withAgents ? gatewayClientFetch("/api/gateway/agents", { cache: "no-store", signal }) : undefined,
    ]);
    if (!scheduleResponse.ok) throw new Error(await readGatewayError(scheduleResponse));
    const body = (await scheduleResponse.json()) as { schedules?: Schedule[] | null };
    if (agentResponse?.ok) {
      const agentBody = (await agentResponse.json()) as { agents?: Agent[]; items?: Agent[] };
      if (!signal?.aborted) setAgents(agentBody.agents ?? agentBody.items ?? []);
    }
    if (!signal?.aborted) {
      setSchedules(body.schedules ?? []);
      setError("");
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => {
        if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
      });
    return () => controller.abort();
  }, [refresh]);

  const agentName = useCallback(
    (id: string) => agents.find((agent) => agent.id === id)?.name || id,
    [agents],
  );

  const counts = useMemo(() => {
    const all = schedules ?? [];
    const active = all.filter((schedule) => !schedule.suspended).length;
    return { all: all.length, active, paused: all.length - active };
  }, [schedules]);

  const visible = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return (schedules ?? [])
      .filter((schedule) => status === "all" || (status === "active" ? !schedule.suspended : schedule.suspended))
      .filter((schedule) => {
        if (!needle) return true;
        return [schedule.name, schedule.id, schedule.prompt, agentName(schedule.agentId), schedule.cronExpr]
          .join(" ")
          .toLowerCase()
          .includes(needle);
      })
      .sort((a, b) => a.name.localeCompare(b.name));
  }, [schedules, query, status, agentName]);

  async function setSuspended(schedule: Schedule, suspended: boolean) {
    setPending(schedule.id);
    setSchedules((current) =>
      current?.map((item) => (item.id === schedule.id ? { ...item, suspended } : item)),
    );
    try {
      const response = await gatewayClientFetch(`/api/gateway/schedules/${encodeURIComponent(schedule.id)}`, {
        method: "PATCH",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ suspended }),
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      await refresh(undefined, agents.length === 0);
    } catch (cause) {
      setSchedules((current) =>
        current?.map((item) => (item.id === schedule.id ? { ...item, suspended: schedule.suspended } : item)),
      );
      toast.add({
        title: "Could not update schedule",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setPending(undefined);
    }
  }

  async function runNow(schedule: Schedule) {
    setPending(schedule.id);
    try {
      const response = await gatewayClientFetch(
        `/api/gateway/schedules/${encodeURIComponent(schedule.id)}/trigger`,
        { method: "POST" },
      );
      if (!response.ok) throw new Error(await readGatewayError(response));
      toast.add({ title: "Schedule run started", type: "success" });
      await refresh(undefined, agents.length === 0);
    } catch (cause) {
      toast.add({
        title: "Could not run schedule",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setPending(undefined);
    }
  }

  async function remove() {
    if (!target) return;
    setDeleting(true);
    try {
      const response = await gatewayClientFetch(`/api/gateway/schedules/${encodeURIComponent(target.id)}`, {
        method: "DELETE",
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      toast.add({ title: "Schedule deleted", type: "success" });
      setTarget(undefined);
      await refresh(undefined, agents.length === 0);
    } catch (cause) {
      toast.add({
        title: "Could not delete schedule",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setDeleting(false);
    }
  }

  return (
    <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
      <header className="flex flex-wrap items-center justify-between gap-4">
        <h1 className="text-2xl font-medium tracking-tight">Schedules</h1>
        <Button className="max-sm:w-full" nativeButton={false} render={<Link href="/schedules/new" />}>
          <PlusIcon data-icon="inline-start" aria-hidden="true" />
          Create schedule
        </Button>
      </header>

      {error ? (
        <LoadError
          title="Could not load schedules"
          message={error}
          onRetry={() => void refresh().catch((cause) => setError(cause instanceof Error ? cause.message : String(cause)))}
        />
      ) : !schedules ? (
        <TableSkeleton label="Loading schedules" />
      ) : schedules.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ClockIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>No schedules yet</EmptyTitle>
            <EmptyDescription>
              Create a schedule to run an agent on a cron. A thread can be pre-woken before the next run.
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button variant="outline" nativeButton={false} render={<Link href="/schedules/new" />}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              Create schedule
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <InputGroup className="w-full sm:max-w-xs">
              <InputGroupAddon>
                <MagnifyingGlassIcon aria-hidden="true" />
              </InputGroupAddon>
              <InputGroupInput
                type="search"
                aria-label="Search schedules by name, agent, or prompt"
                placeholder="Search schedules"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
              />
            </InputGroup>
            <ToggleGroup
              aria-label="Filter by status"
              value={[status]}
              onValueChange={(values) => {
                const next = values[0];
                if (scheduleStatuses.some((status) => status === next)) setStatus(next as StatusFilter);
              }}
              variant="outline"
              spacing={0}
            >
              <ToggleGroupItem value="all">
                All <span className="font-mono tabular-nums text-muted-foreground">{counts.all}</span>
              </ToggleGroupItem>
              <ToggleGroupItem value="active">
                Active <span className="font-mono tabular-nums text-muted-foreground">{counts.active}</span>
              </ToggleGroupItem>
              <ToggleGroupItem value="paused">
                Paused <span className="font-mono tabular-nums text-muted-foreground">{counts.paused}</span>
              </ToggleGroupItem>
            </ToggleGroup>
          </div>

          {visible.length === 0 ? (
            <Empty className="border">
              <EmptyHeader>
                <EmptyTitle>No matching schedules</EmptyTitle>
                <EmptyDescription>Try a different search or status filter.</EmptyDescription>
              </EmptyHeader>
              <EmptyContent><Button variant="outline" onClick={() => { setQuery(""); setStatus("all"); }}>Clear filters</Button></EmptyContent>
            </Empty>
          ) : (
            <div className="min-w-0 overflow-x-auto rounded-lg border">
              <Table className="table-fixed">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-full min-w-0">Name</TableHead>
                    <TableHead className="hidden w-36 lg:table-cell">Agent</TableHead>
                    <TableHead className="hidden w-44 xl:table-cell">Schedule</TableHead>
                    <TableHead className="hidden w-28 md:table-cell">Next run</TableHead>
                    <TableHead className="hidden w-24 lg:table-cell">Last run</TableHead>
                    <TableHead className="w-18 sm:w-36"><span className="sm:hidden">Active</span><span className="max-sm:hidden">Status</span></TableHead>
                    <TableHead className="w-14 text-right">
                      <span className="sr-only">Actions</span>
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {visible.map((schedule) => {
                    const href = `/schedules/${encodeURIComponent(schedule.id)}`;
                    const editHref = `/schedules/${encodeURIComponent(schedule.id)}/edit`;
                    return (
                      <TableRow key={schedule.id}>
                        <TableCell className="min-w-0 whitespace-normal">
                          <Link prefetch={false} className="block wrap-anywhere font-medium hover:underline" href={href} title={schedule.name}>
                            {schedule.name}
                          </Link>
                          <span className="mt-0.5 block truncate font-mono text-xs text-muted-foreground" title={schedule.id}>
                            {schedule.id}
                          </span>
                          <span className="mt-0.5 block text-xs text-muted-foreground lg:hidden">
                            {agentName(schedule.agentId)}
                          </span>
                          <span className="mt-0.5 block text-xs text-muted-foreground xl:hidden">
                            {describeCron(schedule.cronExpr)}
                          </span>
                          <span className="mt-0.5 block text-xs text-muted-foreground md:hidden">
                            {schedule.suspended ? "Paused" : formatRelativeTime(schedule.nextRunAt) || "Scheduled"}
                          </span>
                        </TableCell>
                        <TableCell className="hidden truncate lg:table-cell" title={agentName(schedule.agentId)}>
                          {agentName(schedule.agentId)}
                        </TableCell>
                        <TableCell className="hidden xl:table-cell">
                          <span className="block truncate">{describeCron(schedule.cronExpr)}</span>
                          <span className="block truncate font-mono text-xs text-muted-foreground">{schedule.cronExpr}</span>
                          <span className="block truncate text-xs text-muted-foreground">{schedule.timezone}</span>
                        </TableCell>
                        <TableCell
                          className="hidden whitespace-nowrap text-muted-foreground md:table-cell"
                          title={schedule.suspended ? undefined : new Date(schedule.nextRunAt).toLocaleString()}
                        >
                          {schedule.suspended ? "Paused" : formatRelativeTime(schedule.nextRunAt) || "-"}
                        </TableCell>
                        <TableCell className="hidden whitespace-nowrap text-muted-foreground lg:table-cell">
                          {schedule.lastRunAt ? formatRelativeTime(schedule.lastRunAt) : "Never"}
                        </TableCell>
                        <TableCell className="w-16 sm:w-36">
                          <div className="flex items-center gap-2">
                            <Switch
                              aria-label={`${schedule.suspended ? "Resume" : "Pause"} ${schedule.name}`}
                              checked={!schedule.suspended}
                              disabled={pending === schedule.id}
                              onCheckedChange={(active) => void setSuspended(schedule, !active)}
                            />
                            <span className="hidden sm:inline-flex">
                              <StatusBadge
                                status={schedule.suspended ? "paused" : "active"}
                                label={schedule.suspended ? "Paused" : "Active"}
                              />
                            </span>
                          </div>
                        </TableCell>
                        <TableCell className="text-right">
                          <DropdownMenu>
                            <DropdownMenuTrigger
                              render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${schedule.name}`} />}
                            >
                              <DotsThreeIcon weight="bold" />
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                              <DropdownMenuGroup>
                                <DropdownMenuItem
                                  disabled={pending === schedule.id}
                                  onClick={() => void runNow(schedule)}
                                >
                                  Run now
                                </DropdownMenuItem>
                                <DropdownMenuItem
                                  disabled={pending === schedule.id}
                                  onClick={() => void setSuspended(schedule, !schedule.suspended)}
                                >
                                  {schedule.suspended ? "Resume" : "Pause"}
                                </DropdownMenuItem>
                                <DropdownMenuItem render={<Link prefetch={false} href={href} />}>History</DropdownMenuItem>
                                <DropdownMenuItem render={<Link prefetch={false} href={editHref} />}>Edit</DropdownMenuItem>
                              </DropdownMenuGroup>
                              <DropdownMenuSeparator />
                              <DropdownMenuGroup>
                                <DropdownMenuItem variant="destructive" onClick={() => setTarget(schedule)}>
                                  Delete
                                </DropdownMenuItem>
                              </DropdownMenuGroup>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          )}
        </>
      )}

      <AlertDialog
        open={Boolean(target)}
        onOpenChange={(open) => {
          if (!open && !deleting) setTarget(undefined);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete {target?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              This removes the schedule. Tasks it already created stay in Tasks.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={deleting} onClick={() => void remove()}>
              Delete schedule
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

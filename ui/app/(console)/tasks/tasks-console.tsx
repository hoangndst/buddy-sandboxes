"use client";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";

import { type ColumnDef, flexRender, getCoreRowModel, getPaginationRowModel, useReactTable } from "@tanstack/react-table";
import { attributionLabel, type Attribution, type CredentialBinding } from "@/lib/credential-label";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { CredentialName } from "@/components/credential-name";
import { StatusBadge } from "@/components/status-badge";
import { formatRelativeTime } from "@/lib/relative-time";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { DotsThreeIcon, ListChecksIcon, MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Progress } from "@/components/ui/progress";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";

type Task = Attribution & CredentialBinding & {
  namespace?: string;
  agentName?: string;
  id: string;
  userId?: string;
  workspaceName: string;
  prompt: string;
  modelName?: string;
  status: string;
  createdAt: string;
  agentId?: string;
  credentialId?: string;
  usedInputTokens?: number;
  usedOutputTokens?: number;
  usedCachedTokens?: number;
  usedTurns?: number;
  usedCostCents?: number;
  maxTotalTokens?: number;
  maxCostCents?: number;
  maxTurns?: number;
};
const batchSize = 100;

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

async function fetchTasks(
  offset: number,
  namespace: string,
  platform: boolean,
  cursor = "",
  userFilter = "",
  limit = "50",
  search = "",
  status = "all",
) {
  const query = new URLSearchParams({ limit: platform ? limit : String(batchSize) });
  if (!platform) query.set("offset", String(offset));
  if (cursor) query.set("cursor", cursor);
  if (platform && userFilter) query.set("user", userFilter);
  if (namespace) query.set("namespace", namespace);
  if (search) query.set("q", search);
  if (status && status !== "all") query.set("status", status);
  if (platform && !cursor) query.set("includeTotal", "true");
  const response = await gatewayClientFetch(`/api/gateway/${platform ? "admin/" : ""}tasks?${query}`, { cache: "no-store" });
  if (!response.ok) throw new Error(await readGatewayError(response));
  const data = await response.json() as { tasks?: Task[]; nextCursor?: string; total?: number };
  return {
    rows: data.tasks ?? [],
    cursor: data.nextCursor ?? "",
    total: typeof data.total === "number" ? data.total : undefined,
  };
}

const activeStatuses = new Set(["pending", "running", "queued", "waiting_for_input", "verifying"]);

const taskColumnVisibility: Record<string, string> = {
  task: "w-full min-w-0 whitespace-normal",
  status: "w-32 whitespace-nowrap",
  action: "w-14",
  namespace: "hidden w-36 lg:table-cell xl:w-44",
  agent: "hidden w-36 lg:table-cell xl:w-44",
  submitted: "hidden w-36 lg:table-cell lg:w-40",
  workspace: "hidden w-36 xl:table-cell",
  credential: "hidden w-32 2xl:table-cell",
  usage: "hidden w-28 2xl:table-cell",
};

function taskColumnClass(id: string) {
  return taskColumnVisibility[id];
}

function taskTokenTotal(task: Task): number {
  return (task.usedInputTokens ?? 0) + (task.usedOutputTokens ?? 0) + (task.usedCachedTokens ?? 0);
}

function formatTaskTokens(task: Task): string {
  const total = taskTokenTotal(task);
  if (total === 0 && !task.maxTotalTokens) return "-";
  return task.maxTotalTokens ? `${total.toLocaleString()} / ${task.maxTotalTokens.toLocaleString()}` : total.toLocaleString();
}

function formatTaskCost(task: Task): string {
  const used = task.usedCostCents ?? 0;
  const totalTokens = (task.usedInputTokens ?? 0) + (task.usedOutputTokens ?? 0) + (task.usedCachedTokens ?? 0);
  if (used === 0 && !task.maxCostCents) return totalTokens > 0 ? "Not tracked" : "-";
  const usedStr = used === 0 ? "Not tracked" : `$${(used / 100).toFixed(4)}`;
  return task.maxCostCents ? `${usedStr} / $${(task.maxCostCents / 100).toFixed(2)}` : usedStr;
}

function taskTitle(task: Task) {
  const prompt = task.prompt.trim().replace(/\s+/g, " ");
  return prompt || task.workspaceName || "Scratch workspace";
}

export function TasksConsole({ namespace, platform = false, userId = "", canManageNamespace = false, userFilter = "", limit = "50" }: { namespace: string; platform?: boolean; userId?: string; canManageNamespace?: boolean; userFilter?: string; limit?: string }) {
  const [tasks, setTasks] = useState<Task[] | null>();
  const [target, setTarget] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const requestGenRef = useRef(0);

  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 10 });
  const [hasMore, setHasMore] = useState(false);
  const [paging, setPaging] = useState(false);
  const [search, setSearch] = useState("");
  const [appliedSearch, setAppliedSearch] = useState("");
  const [statusFilter, setStatusFilter] = useState("all");
  const [total, setTotal] = useState<number | null>(null);
  const { pageIndex, pageSize } = pagination;

  useEffect(() => {
    const trimmed = search.trim();
    if (!trimmed) return;
    const timer = setTimeout(() => {
      setAppliedSearch((current) => {
        if (current !== trimmed) {
          setTasks(undefined);
          setPagination((p) => ({ ...p, pageIndex: 0 }));
        }
        return trimmed;
      });
    }, 250);
    return () => clearTimeout(timer);
  }, [search]);

  const [nextCursor, setNextCursor] = useState("");
  const resetTasks = useCallback(({ rows, cursor, total: nextTotal }: Awaited<ReturnType<typeof fetchTasks>>) => {
    setNextCursor(cursor);
    setTasks(rows);
    setTotal(typeof nextTotal === "number" ? nextTotal : null);
    setHasMore(platform ? Boolean(cursor) : rows.length === batchSize);
    setPaging(false);
    setPagination(current => ({ ...current, pageIndex: 0 }));
  }, [platform]);

  useEffect(() => {
    let current = true;
    const gen = ++requestGenRef.current;
    fetchTasks(0, namespace, platform, "", userFilter, limit, appliedSearch, statusFilter).then(rows => {
      if (current && requestGenRef.current === gen) resetTasks(rows);
    }).catch((cause: unknown) => {
      if (!current || requestGenRef.current !== gen) return;
      setPaging(false);
      setTasks(null);
      toast.add({ title: "Could not load tasks", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
    return () => {
      current = false;
      requestGenRef.current += 1;
    };
  }, [resetTasks, namespace, platform, userFilter, limit, appliedSearch, statusFilter]);

  async function cancel(id: string, method: "DELETE" | "POST") {
    setBusy(true);
    const gen = requestGenRef.current;
    try {
      const suffix = method === "POST" ? "/cancel" : "";
      const response = await fetch(`/api/gateway/tasks/${encodeURIComponent(id)}${suffix}`, { method });
      if (!response.ok) throw new Error(await readGatewayError(response));
      const refreshed = await fetchTasks(0, namespace, platform, "", userFilter, limit, appliedSearch, statusFilter);
      if (requestGenRef.current === gen) resetTasks(refreshed);
      toast.add({ title: "Task cancellation requested", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not cancel task", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    }
    finally { setBusy(false); }
  }

  const activeTasks = useMemo(
    () => (tasks ?? []).filter((task) => activeStatuses.has(task.status.toLowerCase())),
    [tasks],
  );
  const finishedTasks = useMemo(
    () => (tasks ?? []).filter((task) => !activeStatuses.has(task.status.toLowerCase())),
    [tasks],
  );
  const hasActiveFilter = Boolean(appliedSearch || search.trim() || statusFilter !== "all");
  const canCancelTask = useCallback(
    (task: Task) => canManageNamespace || (Boolean(userId) && task.userId === userId),
    [canManageNamespace, userId],
  );
  const columns = useMemo<ColumnDef<Task>[]>(() => {
    const base: ColumnDef<Task>[] = [
      {
        id: "task",
        header: "Task",
        cell: ({ row: { original: task } }) => (
          <div className="min-w-0">
            <Link prefetch={false} className="whitespace-normal wrap-anywhere font-medium hover:underline" href={`/tasks/${encodeURIComponent(task.id)}`} title={task.prompt}>{taskTitle(task)}</Link>
            <span className="block break-all font-mono text-xs text-muted-foreground" title={task.id}>{task.id}</span>
          </div>
        ),
      },
      {
        id: "status",
        header: "Status",
        cell: ({ row: { original: task } }) => <div><StatusBadge status={task.status}/></div>,
      },
      {
        id: "agent",
        header: "Agent",
        cell: ({ row: { original: task } }) => <div className="min-w-0">{task.agentId ? <Link prefetch={false} className="block whitespace-normal wrap-anywhere hover:underline" href={`/agents/${encodeURIComponent(task.agentId)}`} title={task.agentName || "Unnamed agent"}>{task.agentName || "Unnamed agent"}</Link> : <span className="block whitespace-normal wrap-anywhere">{task.agentName || "-"}</span>}{task.modelName && <span className="block break-all text-xs text-muted-foreground" title={task.modelName}>{task.modelName}</span>}</div>,
      },
      {
        id: "submitted",
        header: "Submitted",
        cell: ({ row: { original: task } }) => <div className="min-w-0 text-muted-foreground"><span className="block truncate" title={new Date(task.createdAt).toLocaleString()}>{formatRelativeTime(task.createdAt)}</span>{attributionLabel(task) && <span className="block truncate text-xs" title={attributionLabel(task)}>{attributionLabel(task)}</span>}</div>,
      },
      {
        id: "workspace",
        header: "Workspace",
        cell: ({ row: { original: task } }) => (
          task.workspaceName
            ? <span className="block break-all font-mono text-xs" title={task.workspaceName}>{task.workspaceName}</span>
            : <span className="block truncate text-muted-foreground">Scratch workspace</span>
        ),
      },
      {
        id: "credential",
        header: "Credential",
        cell: ({ row: { original: task } }) => <div><CredentialName binding={task} id={task.credentialId} fallback="-"/></div>,
      },
      {
        id: "usage",
        header: "Usage",
        cell: ({ row: { original: task } }) => <div className="whitespace-nowrap font-mono text-xs text-muted-foreground"><div>{formatTaskTokens(task)}{formatTaskTokens(task) !== "-" && " tok"}</div>{task.maxTotalTokens ? <Progress aria-label="Token budget used" className="mt-1 w-24 max-w-full" value={Math.min(100, (taskTokenTotal(task) / task.maxTotalTokens) * 100)} /> : null}{(task.usedCostCents || task.maxCostCents) ? <div>{formatTaskCost(task)}</div> : null}{task.usedTurns || task.maxTurns ? <div>{task.usedTurns ?? 0}{task.maxTurns ? `/${task.maxTurns}` : ""} {task.usedTurns === 1 && !task.maxTurns ? "turn" : "turns"}</div> : null}</div>,
      },
    ];
    if (platform) base.splice(1, 0, { accessorKey: "namespace", header: "Namespace", cell: ({ row }) => <span className="block truncate" title={row.original.namespace}>{row.original.namespace}</span> });
    return base;
  }, [platform]);
  const activeColumns = useMemo<ColumnDef<Task>[]>(
    () =>
      platform
        ? columns
        : [
            ...columns,
            {
              id: "action",
              header: () => <span className="sr-only">Actions</span>,
              cell: ({ row: { original: task } }) => {
                const canCancel = activeStatuses.has(task.status.toLowerCase()) && canCancelTask(task);
                return (
                  <div className="text-right">
                    <DropdownMenu>
                      <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${task.id}`} />}>
                        <DotsThreeIcon weight="bold" />
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuGroup>
                          <DropdownMenuItem render={<Link prefetch={false} href={`/tasks/${encodeURIComponent(task.id)}`} />}>View</DropdownMenuItem>
                          {task.agentId && <DropdownMenuItem render={<Link prefetch={false} href={`/agents/${encodeURIComponent(task.agentId)}`} />}>Agent</DropdownMenuItem>}
                        </DropdownMenuGroup>
                        {canCancel && (
                          <>
                            <DropdownMenuSeparator />
                            <DropdownMenuGroup>
                              <DropdownMenuItem variant="destructive" disabled={busy || paging} onClick={() => setTarget(task.id)}>Cancel</DropdownMenuItem>
                            </DropdownMenuGroup>
                          </>
                        )}
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </div>
                );
              },
            },
          ],
    [platform, columns, canCancelTask, busy, paging],
  );
  const historyColumns = useMemo<ColumnDef<Task>[]>(
    () =>
      platform
        ? columns
        : [
            ...columns,
            {
              id: "action",
              header: () => <span className="sr-only">Actions</span>,
              cell: ({ row: { original: task } }) => (
                <div className="text-right">
                  <DropdownMenu>
                    <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${task.id}`} />}>
                      <DotsThreeIcon weight="bold" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuGroup>
                        <DropdownMenuItem render={<Link prefetch={false} href={`/tasks/${encodeURIComponent(task.id)}`} />}>View</DropdownMenuItem>
                        {task.agentId && <DropdownMenuItem render={<Link prefetch={false} href={`/agents/${encodeURIComponent(task.agentId)}`} />}>Agent</DropdownMenuItem>}
                      </DropdownMenuGroup>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </div>
              ),
            },
          ],
    [platform, columns],
  );
  const active = useReactTable({
    data: activeTasks,
    autoResetPageIndex: false,
    columns: activeColumns,
    getRowId: task => task.id,
    getCoreRowModel: getCoreRowModel(),
  });
  const history = useReactTable({
    data: finishedTasks,
    columns: historyColumns,
    getRowId: task => task.id,
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    state: { pagination },
    onPaginationChange: setPagination,
    autoResetPageIndex: false,
  });

  async function showHistoryPage(index: number, size: number) {
    if (!tasks || paging) return;
    const gen = requestGenRef.current;
    const end = (index + 1) * size;
    if (hasMore && finishedTasks.length <= end) {
      setPaging(true);
      try {
        const rows = new Map(tasks.map(task => [task.id, task]));
        let count = finishedTasks.length;
        let offset = tasks.length;
        let cursor = nextCursor;
        let more = true;
        while (more && count <= end) {
          const {rows: batch, cursor: next} = await fetchTasks(offset, namespace, platform, cursor, userFilter, limit, appliedSearch, statusFilter);
          if (requestGenRef.current !== gen) return;
          cursor = next;
          offset += batch.length;
          more = platform ? Boolean(cursor) : batch.length === batchSize;
          const before = rows.size;
          for (const task of batch) {
            if (rows.has(task.id)) continue;
            rows.set(task.id, task);
            if (!activeStatuses.has(task.status.toLowerCase())) count++;
          }
          if (rows.size === before) more = false;
        }
        if (requestGenRef.current !== gen) return;
        setTasks([...rows.values()]);
        setNextCursor(cursor);
        setHasMore(more);
        index = Math.min(index, Math.max(0, Math.ceil(count / size) - 1));
      } catch (cause) {
        if (requestGenRef.current !== gen) return;
        toast.add({ title: "Could not load older tasks", description: cause instanceof Error ? cause.message : undefined, type: "error" });
        return;
      } finally {
        if (requestGenRef.current === gen) setPaging(false);
      }
    }
    if (requestGenRef.current !== gen) return;
    setPagination({pageIndex:index,pageSize:size});
  }

  function taskTable(table: typeof history, emptyTitle: string) {
    if (!table.getRowModel().rows.length) {
      return <Empty className="border"><EmptyHeader><EmptyTitle>{emptyTitle}</EmptyTitle></EmptyHeader></Empty>;
    }
    return (
      <div className="min-w-0 overflow-x-auto rounded-lg border">
        <Table className="table-fixed" aria-label={table === history ? "Task history" : "Active runs"}>
          <TableHeader>
            {table.getHeaderGroups().map(group => (
              <TableRow key={group.id}>
                {group.headers.map(header => (
                  <TableHead key={header.id} className={taskColumnClass(header.column.id)}>{flexRender(header.column.columnDef.header, header.getContext())}</TableHead>
                ))}
              </TableRow>
            ))}
          </TableHeader>
          <TableBody>
            {table.getRowModel().rows.map(row => (
              <TableRow key={row.id}>
                {row.getVisibleCells().map(cell => (
                  <TableCell key={cell.id} className={taskColumnClass(cell.column.id)}>{flexRender(cell.column.columnDef.cell, cell.getContext())}</TableCell>
                ))}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    );
  }

  function retryLoad() {
    const gen = ++requestGenRef.current;
    setTasks(undefined);
    void fetchTasks(0, namespace, platform, "", userFilter, limit, appliedSearch, statusFilter).then((rows) => { if (requestGenRef.current === gen) resetTasks(rows); }).catch((cause: unknown) => { if (requestGenRef.current !== gen) return; setTasks(null); toast.add({ title: "Could not load tasks", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
  }

  return <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
    <AlertDialog open={Boolean(target)} onOpenChange={(open) => { if (!open && !busy) setTarget(null); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">Cancel task {target}?</AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">This stops the run. You can&apos;t resume it.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!busy}>Keep running</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={!!busy} onClick={() => { if (target) void cancel(target, "DELETE"); setTarget(null); }}>
              Cancel task
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    {!platform && (
      <header className="flex flex-wrap items-center justify-between gap-4">
        <h1 className="text-2xl font-medium tracking-tight">Tasks</h1>
        <Button nativeButton={false} render={<Link href="/tasks/new" />}>
          <PlusIcon data-icon="inline-start" aria-hidden="true" />
          Submit task
        </Button>
      </header>
    )}
    <section className="flex min-w-0 flex-col gap-6">
      {(hasActiveFilter || (tasks && tasks.length > 0)) && (
        <form
          className="flex min-w-0 flex-wrap items-center gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            const trimmed = search.trim();
            if (trimmed !== appliedSearch) {
              setTasks(undefined);
              setPagination((current) => ({ ...current, pageIndex: 0 }));
              setAppliedSearch(trimmed);
            }
          }}
        >
          <InputGroup className="w-full sm:max-w-xs">
            <InputGroupAddon>
              <MagnifyingGlassIcon aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              type="search"
              aria-label="Search tasks"
              placeholder="Search tasks"
              value={search}
              onChange={(event) => {
                const next = event.target.value;
                setSearch(next);
                if (!next.trim() && appliedSearch) {
                  setTasks(undefined);
                  setPagination((current) => ({ ...current, pageIndex: 0 }));
                  setAppliedSearch("");
                }
              }}
            />
          </InputGroup>
          <Select
            items={statusItems}
            value={statusFilter}
            onValueChange={(next) => {
              if (next && next !== statusFilter) {
                setTasks(undefined);
                setStatusFilter(next);
                setPagination((current) => ({ ...current, pageIndex: 0 }));
              }
            }}
          >
            <SelectTrigger className="min-w-0 flex-1 sm:w-44 sm:flex-none" aria-label="Filter by status">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {Object.entries(statusItems).map(([value, label]) => <SelectItem key={value} value={value}>{label}</SelectItem>)}
              </SelectGroup>
            </SelectContent>
          </Select>
          {hasActiveFilter && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => {
                const willRefetch = Boolean(appliedSearch || statusFilter !== "all");
                setSearch("");
                setAppliedSearch("");
                setStatusFilter("all");
                if (willRefetch) setTasks(undefined);
                setPagination((current) => ({ ...current, pageIndex: 0 }));
              }}
            >
              Clear
            </Button>
          )}
          {total !== null && (
            <span className="ml-auto font-mono text-xs tabular-nums text-muted-foreground">
              {total.toLocaleString()} total
            </span>
          )}
        </form>
      )}
      {tasks === undefined ? <TableSkeleton label="Loading tasks" /> : tasks === null ? <LoadError title="Could not load tasks" message="Check your connection or retry." onRetry={retryLoad} /> : tasks.length ? <div className="grid min-w-0 gap-8">
        {activeTasks.length > 0 && <section className="min-w-0" aria-labelledby="active-tasks-heading"><div className="mb-3 flex items-center gap-2"><h2 id="active-tasks-heading" className="text-sm font-medium">Active runs</h2><span className="font-mono text-xs tabular-nums text-muted-foreground">{activeTasks.length}</span></div>{taskTable(active, "No active runs")}</section>}
        <section className="flex min-w-0 flex-col gap-3" aria-labelledby="task-history-heading">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 id="task-history-heading" className="text-sm font-medium">History<span className="ml-2 font-mono text-xs font-normal text-muted-foreground">{finishedTasks.length}{hasMore ? "+" : ""}</span></h2>
          </div>
          {taskTable(history, hasActiveFilter ? "No matching finished runs" : "No finished runs")}
          {(finishedTasks.length > 0 || hasMore) && (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-2">
                <span className="text-xs text-muted-foreground">Rows per page</span>
                <Select disabled={busy || paging} value={String(pageSize)} onValueChange={value => {
                  if (value) void showHistoryPage(0, Number(value));
                }}>
                  <SelectTrigger aria-label="Rows per page" size="sm"><SelectValue /></SelectTrigger>
                  <SelectContent><SelectGroup>
                    {[10, 25, 50, 100].map(size => <SelectItem key={size} value={String(size)}>{size}</SelectItem>)}
                  </SelectGroup></SelectContent>
                </Select>
              </div>
              <div className="flex items-center gap-2">
                <span aria-live="polite" className="mr-2 text-xs text-muted-foreground tabular-nums">
                  Page {pageIndex + 1}{!hasMore && ` of ${history.getPageCount()}`}
                </span>
                <Button variant="outline" size="sm" disabled={busy || paging || !history.getCanPreviousPage()} onClick={() => history.previousPage()}>Previous</Button>
                <Button variant="outline" size="sm" disabled={busy || paging || (!hasMore && !history.getCanNextPage())} onClick={() => void showHistoryPage(pageIndex + 1, pageSize)}>
                  {paging ? "Loading" : "Next"}
                </Button>
              </div>
            </div>
          )}
        </section>
      </div> : <Empty className="border">
        <EmptyHeader>
          <EmptyMedia variant="icon"><ListChecksIcon aria-hidden="true" /></EmptyMedia>
          <EmptyTitle>{hasActiveFilter ? "No matching tasks" : "No tasks yet"}</EmptyTitle>
        </EmptyHeader>
        {!hasActiveFilter && !platform && (
          <EmptyContent>
            <Button variant="outline" nativeButton={false} render={<Link href="/tasks/new" />}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              Submit task
            </Button>
          </EmptyContent>
        )}
      </Empty>}
    </section>
  </div>;
}

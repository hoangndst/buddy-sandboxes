"use client";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";


import { type ColumnDef, flexRender, getCoreRowModel, getPaginationRowModel, useReactTable } from "@tanstack/react-table";
import { inWorkspace } from "../agents/agent-types";
import { CredentialSelect } from "@/components/credential-select";
import { attributionLabel, credentialLabel, type Attribution, type CredentialBinding, type ProviderCredential } from "@/lib/credential-label";
import { ControlSkeleton, TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { CredentialName } from "@/components/credential-name";
import { StatusBadge } from "@/components/status-badge";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { resolveHarnessProvider } from "@/lib/harness-provider";
import { readGatewayError } from "@/lib/gateway-error";
import { PlusIcon } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress, ProgressIndicator, ProgressTrack } from "@/components/ui/progress";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { MarkdownField } from "@/components/markdown-field";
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
type Agent = CredentialBinding & { id: string; name: string; harnessId?: string; credentialId?: string | null; ownerKind?: string; ownerNamespace?: string; enabled?: boolean };
type ProviderConnectionResult = { connection: string; authentication: string; chatCompletions: string; responsesApi: string };
const batchSize = 100;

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

export function TasksConsole({ namespace, platform = false, userId = "", canManageNamespace = false, userFilter = "", limit = "50" }: { namespace: string; platform?: boolean; userId?: string; canManageNamespace?: boolean; userFilter?: string; limit?: string }) {
  const [tasks, setTasks] = useState<Task[] | null>();
  const [agents, setAgents] = useState<Agent[]>();
  const [credentials, setCredentials] = useState<ProviderCredential[]>();
  const [workspaceName, setWorkspaceName] = useState("");
  const [prompt, setPrompt] = useState("");
  const [agentId, setAgentId] = useState("");
  const [credentialId, setCredentialId] = useState("");
  const [modelName, setModelName] = useState("");
  const [targetBranch, setTargetBranch] = useState("");

  const [maxAttempts, setMaxAttempts] = useState("");
  const [maxTotalTokens, setMaxTotalTokens] = useState("");
  const [maxCostCents, setMaxCostCents] = useState("");
  const [maxTurns, setMaxTurns] = useState("");
  const [testOracle, setTestOracle] = useState("");
  const [target, setTarget] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [checkingProvider, setCheckingProvider] = useState(false);
  const submissionRef = useRef<{ payload: string; key: string } | null>(null);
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
  useEffect(() => {
    if (!createOpen) return;
    let current = true;
    gatewayClientFetch("/api/gateway/credentials", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ items?: ProviderCredential[] }>;
    }).then((data) => { if (current) setCredentials(data.items ?? []); }).catch((cause: unknown) => {
      if (!current) return; setCredentials([]); toast.add({ title: "Could not load provider credentials", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
    return () => { current = false; };
  }, [createOpen]);
  useEffect(() => {
    if (!createOpen) return;
    let current = true;
    gatewayClientFetch("/api/gateway/agents", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ agents?: Agent[]; items?: Agent[] }>;
    }).then((data) => { if (current) { const items = (data.agents ?? data.items ?? []).filter(agent => inWorkspace(agent, namespace)); setAgents(items); setAgentId((id) => id || items.find((agent) => agent.enabled !== false)?.id || ""); } }).catch((cause: unknown) => { if (!current) return; setAgents([]); toast.add({ title: "Could not load agents", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    return () => { current = false; };
  }, [createOpen, namespace]);

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!prompt.trim()) { toast.add({ title: "Prompt is required", type: "warning" }); return; }
    setBusy(true);
    try {
      const parsedOracle = testOracle
        .split(/[\n,]/)
        .map((item) => item.trim())
        .filter(Boolean);
      const payload = JSON.stringify({
        workspaceName: workspaceName.trim(),
        prompt,
        agentId,
        ...(credentialId ? { credentialId } : {}),
        ...(modelName.trim() ? { modelName: modelName.trim() } : {}),
        ...(targetBranch ? { targetBranch } : {}),
        ...(namespace ? { namespace } : {}),
        ...(maxAttempts ? { maxAttempts: Number(maxAttempts) } : {}),
        ...(maxTotalTokens ? { maxTotalTokens: Number(maxTotalTokens) } : {}),
        ...(maxCostCents ? { maxCostCents: Number(maxCostCents) } : {}),
        ...(maxTurns ? { maxTurns: Number(maxTurns) } : {}),
        ...(parsedOracle.length ? { testOracle: parsedOracle } : {}),
      });
      const key = submissionRef.current?.payload === payload ? submissionRef.current.key : crypto.randomUUID();
      submissionRef.current = { payload, key };
      const response = await fetch("/api/gateway/tasks", { method: "POST", headers: { "content-type": "application/json", "idempotency-key": key }, body: payload });
      if (!response.ok) throw new Error((await response.text()) || `Submit failed (${response.status})`);
      const created = await response.json() as Task;
      setTasks((current) => [created, ...(current ?? []).filter((task) => task.id !== created.id)]);
      submissionRef.current = null;
      setWorkspaceName(""); setPrompt(""); setAgentId(""); setCredentialId(""); setModelName(""); setTargetBranch(""); setMaxAttempts(""); setMaxTotalTokens(""); setMaxCostCents(""); setMaxTurns(""); setTestOracle(""); setCreateOpen(false); toast.add({ title: "Task submitted", type: "success" });
    } catch (cause) { toast.add({ title: "Could not submit task", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  async function cancel(id: string, method: "DELETE" | "POST") {
    setBusy(true);
    const gen = requestGenRef.current;
    try {
      const suffix = method === "POST" ? "/cancel" : "";
      const response = await fetch(`/api/gateway/tasks/${encodeURIComponent(id)}${suffix}`, { method });
      if (!response.ok) throw new Error((await response.text()) || `Cancel failed (${response.status})`);
      const refreshed = await fetchTasks(0, namespace, platform, "", userFilter, limit, appliedSearch, statusFilter);
      if (requestGenRef.current === gen) resetTasks(refreshed);
      toast.add({ title: "Task cancellation requested", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not cancel task", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    }
    finally { setBusy(false); }
  }

  const selectedAgent = agents?.find((agent) => agent.id === agentId);
  const selectedHarnessId = selectedAgent?.harnessId ?? "";
  const selectedHarness = selectedHarnessId.toLowerCase();
  const agentProvider = resolveHarnessProvider(selectedHarnessId);
  const inherited = selectedAgent?.credentialId
    ? credentials?.find((item) => item.id === selectedAgent.credentialId)
    : undefined;
  const agentCredentialLabel = selectedAgent?.credentialId
    ? ["Use agent credential", credentialLabel({
        credentialName: selectedAgent.credentialName || inherited?.name,
        credentialService: selectedAgent.credentialService || inherited?.service,
      })].filter(Boolean).join(": ")
    : undefined;
  const taskCredentials = (credentials ?? []).filter((item) => item.id !== selectedAgent?.credentialId && ["openai", "anthropic"].includes(item.service) && item.scope !== "sandbox" && (!agentProvider || item.service === agentProvider));
  const knownProviderHarness = ["codex", "claude", "claude-code", "opencode", "hermes"].includes(selectedHarness);
  const needsCredential = Boolean(selectedAgent && !selectedAgent.credentialId && knownProviderHarness);
  const effectiveCredentialId = credentialId || selectedAgent?.credentialId || "";
  async function checkProviderCompatibility() {
    if (!effectiveCredentialId || checkingProvider) return;
    setCheckingProvider(true);
    try {
      const response = await gatewayClientFetch("/api/gateway/credentials/test-connection", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ credentialId: effectiveCredentialId }),
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      const result = await response.json() as ProviderConnectionResult;
      if (result.responsesApi === "supported") {
        toast.add({ title: "Codex provider check passed", type: "success" });
      } else if (result.responsesApi === "unsupported") {
        toast.add({ title: "This provider does not support Codex", description: "Codex requires the Responses API.", type: "warning" });
      } else {
        toast.add({ title: "Could not confirm Codex support", description: "Check the credential and try again.", type: "warning" });
      }
    } catch (cause) {
      toast.add({ title: "Provider check failed", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setCheckingProvider(false);
    }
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
        cell: ({ row: { original: task } }) => <div className="min-w-44 max-w-[32rem]"><Link className="font-medium hover:underline" href={`/tasks/${encodeURIComponent(task.id)}`}>{task.workspaceName || "Scratch workspace"}</Link><span className="block truncate font-mono text-xs text-muted-foreground">{task.id}</span><span className="mt-1 line-clamp-2 whitespace-normal text-xs text-muted-foreground">{task.prompt}</span></div>,
      },
      {
        id: "agent",
        header: "Agent",
        cell: ({ row: { original: task } }) => <div>{task.agentId ? <Link className="hover:underline" href={`/agents/${encodeURIComponent(task.agentId)}`}>{task.agentName || "Unnamed agent"}</Link> : task.agentName || "-"}{task.modelName && <span className="block text-xs text-muted-foreground">{task.modelName}</span>}</div>,
      },
      {
        id: "credential",
        header: "Credential",
        cell: ({ row: { original: task } }) => <div><CredentialName binding={task} id={task.credentialId} fallback="-"/></div>,
      },
      {
        id: "usage",
        header: "Usage",
        cell: ({ row: { original: task } }) => <div className="whitespace-nowrap font-mono text-xs text-muted-foreground"><div>{formatTaskTokens(task)} tok</div>{task.maxTotalTokens ? <Progress className="mt-1 w-24" value={Math.min(100, (taskTokenTotal(task) / task.maxTotalTokens) * 100)}><ProgressTrack><ProgressIndicator /></ProgressTrack></Progress> : null}{(task.usedCostCents || task.maxCostCents) ? <div>{formatTaskCost(task)}</div> : null}{task.usedTurns || task.maxTurns ? <div>{task.usedTurns ?? 0}{task.maxTurns ? `/${task.maxTurns}` : ""} {task.usedTurns === 1 && !task.maxTurns ? "turn" : "turns"}</div> : null}</div>,
      },
      {
        id: "status",
        header: "Status",
        cell: ({ row: { original: task } }) => <div><StatusBadge status={task.status}/></div>,
      },
      {
        id: "submitted",
        header: "Submitted",
        cell: ({ row: { original: task } }) => <div className="whitespace-nowrap text-muted-foreground"><span>{new Date(task.createdAt).toLocaleString()}</span>{attributionLabel(task) && <span className="block text-xs">by {attributionLabel(task)}</span>}</div>,
      },
    ];
    if (platform) base.splice(1, 0, { accessorKey: "namespace", header: "Namespace" });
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
              header: "Action",
              cell: ({ row: { original: task } }) => (
                <div className="text-right">
                  {activeStatuses.has(task.status.toLowerCase()) && canCancelTask(task) && (
                    <Button variant="outline" size="sm" disabled={busy || paging} onClick={() => setTarget(task.id)}>
                      Cancel
                    </Button>
                  )}
                </div>
              ),
            },
          ],
    [platform, columns, canCancelTask, busy, paging],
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
    columns,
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
      return <Empty className="border-y"><EmptyHeader><EmptyTitle>{emptyTitle}</EmptyTitle></EmptyHeader></Empty>;
    }
    return (
      <div className="min-w-0 overflow-x-auto border">
        <Table aria-label={table === history ? "Task history" : "Active runs"}>
          <TableHeader>
            {table.getHeaderGroups().map(group => (
              <TableRow key={group.id}>
                {group.headers.map(header => (
                  <TableHead key={header.id}>{flexRender(header.column.columnDef.header, header.getContext())}</TableHead>
                ))}
              </TableRow>
            ))}
          </TableHeader>
          <TableBody>
            {table.getRowModel().rows.map(row => (
              <TableRow key={row.id}>
                {row.getVisibleCells().map(cell => (
                  <TableCell key={cell.id}>{flexRender(cell.column.columnDef.cell, cell.getContext())}</TableCell>
                ))}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    );
  }

  return <div className="grid min-w-0 gap-6">
    <AlertDialog open={Boolean(target)} onOpenChange={(open) => { if (!open && !busy) setTarget(null); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">Cancel task {target}?</AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">This stops the run. You can’t resume it.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!busy}>Keep running</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={!!busy} onClick={() => { if (target) void cancel(target, "DELETE"); setTarget(null); }}>
              Cancel task
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    {!platform && <>
    <header className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
      <div><h1 className="text-3xl font-medium tracking-tight">Tasks</h1></div>
      <Button className="sm:shrink-0" disabled={tasks === undefined || paging} onClick={() => { setAgents(undefined); setCredentials(undefined); setCreateOpen(true); }}><PlusIcon data-icon="inline-start" aria-hidden="true" />Submit task</Button>
    </header>
    <Dialog open={createOpen} onOpenChange={setCreateOpen}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:w-[calc(100%-2rem)] sm:max-w-2xl"><DialogHeader><DialogTitle>Submit a task</DialogTitle><DialogDescription>Choose a workspace or start with an empty one.</DialogDescription></DialogHeader><form className="flex min-h-0 flex-1 flex-col" onSubmit={create}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <Field><FieldLabel htmlFor="task-workspace">Workspace name (optional)</FieldLabel><Input id="task-workspace" value={workspaceName} onChange={(event) => setWorkspaceName(event.target.value)} placeholder="Leave blank for scratch workspace"/></Field>
      <MarkdownField id="task-prompt" label="Prompt" value={prompt} onChange={setPrompt} rows={5} required />
      <FieldSet className="min-w-0"><FieldLegend>Task options</FieldLegend><div className="grid grid-cols-1 gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="task-agent">Agent</FieldLabel>{agents === undefined ? <ControlSkeleton label="Loading agents" /> : <><Select value={agentId} onValueChange={(value) => { if (value) { setAgentId(value); setCredentialId(""); } }}><SelectTrigger id="task-agent" className="w-full"><SelectValue placeholder="Choose an agent">{(value) => (value ? selectedAgent?.name || "Unavailable agent" : "Choose an agent")}</SelectValue></SelectTrigger><SelectContent><SelectGroup>{agents.filter((agent) => agent.enabled !== false).map((agent) => <SelectItem key={agent.id} value={agent.id}>{agent.name}</SelectItem>)}</SelectGroup></SelectContent></Select><FieldDescription>{agents.length ? "Select the agent for this task." : "Create an agent before submitting a task."}</FieldDescription></>}</Field><Field><FieldLabel htmlFor="task-branch">Target branch (optional)</FieldLabel><Input id="task-branch" value={targetBranch} onChange={(event) => setTargetBranch(event.target.value)}/></Field>
      {selectedAgent && (selectedHarness !== "shell" || selectedAgent.credentialId) && <Field><FieldLabel htmlFor="task-credential">Provider credential{needsCredential ? "" : " override (optional)"}</FieldLabel>{credentials === undefined ? <ControlSkeleton label="Loading credentials" /> : (
          <CredentialSelect
            id="task-credential"
            value={credentialId}
            onChange={setCredentialId}
            credentials={taskCredentials}
            defaultLabel={agentCredentialLabel}
            defaultBinding={selectedAgent?.credentialId ? selectedAgent : undefined}
          />
        )}<FieldDescription>{needsCredential ? taskCredentials.length ? "Select a credential to run this task." : "Add a compatible provider credential under Credentials." : "Defaults to the agent’s credential."}</FieldDescription></Field>}
      {canManageNamespace && selectedHarness === "codex" && effectiveCredentialId && <Button className="w-fit" type="button" size="sm" variant="outline" disabled={checkingProvider} onClick={() => void checkProviderCompatibility()}>{checkingProvider ? "Checking…" : "Check provider support"}</Button>}
      <Field><FieldLabel htmlFor="task-model">Model override (optional)</FieldLabel><Input id="task-model" value={modelName} onChange={(event) => setModelName(event.target.value)} placeholder="Use agent or credential default"/></Field>
      <Field><FieldLabel htmlFor="task-attempts">Maximum attempts (optional)</FieldLabel><Input id="task-attempts" type="number" min="1" value={maxAttempts} onChange={(event) => setMaxAttempts(event.target.value)}/></Field></div></FieldSet>
      <FieldSet className="min-w-0"><FieldLegend>Limits &amp; test oracle (optional)</FieldLegend><div className="grid grid-cols-1 gap-4 sm:grid-cols-3"><Field><FieldLabel htmlFor="task-max-tokens">Max tokens</FieldLabel><Input id="task-max-tokens" type="number" min="1" value={maxTotalTokens} onChange={(event) => setMaxTotalTokens(event.target.value)} placeholder="Unlimited"/></Field><Field><FieldLabel htmlFor="task-max-cost">Max cost (cents)</FieldLabel><Input id="task-max-cost" type="number" min="1" value={maxCostCents} onChange={(event) => setMaxCostCents(event.target.value)} placeholder="Unlimited"/></Field><Field><FieldLabel htmlFor="task-max-turns">Max turns</FieldLabel><Input id="task-max-turns" type="number" min="1" value={maxTurns} onChange={(event) => setMaxTurns(event.target.value)} placeholder="Unlimited"/></Field></div><Field><FieldLabel htmlFor="task-test-oracle">Test oracle patterns (optional)</FieldLabel><Input id="task-test-oracle" value={testOracle} onChange={(event) => setTestOracle(event.target.value)} placeholder="tests/, *_test.go"/></Field></FieldSet>
      </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>Cancel</Button><Button type="submit" disabled={busy || !agents?.some((agent) => agent.enabled !== false) || (needsCredential && !credentialId)}>{busy ? "Submitting…" : "Submit task"}</Button></DialogFooter></form></DialogContent></Dialog>
    </>}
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
          <Input
            type="search"
            aria-label="Search tasks"
            placeholder="Filter by workspace, ID, prompt, or agent"
            className="w-full sm:max-w-sm"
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
          <Select
            items={{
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
            }}
            value={statusFilter}
            onValueChange={(next) => {
              if (next && next !== statusFilter) {
                setTasks(undefined);
                setStatusFilter(next);
                setPagination((current) => ({ ...current, pageIndex: 0 }));
              }
            }}
          >
            <SelectTrigger className="w-44" aria-label="Filter by status">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="all">All statuses</SelectItem>
                <SelectItem value="pending">Pending</SelectItem>
                <SelectItem value="running">Running</SelectItem>
                <SelectItem value="waiting_for_input">Waiting for input</SelectItem>
                <SelectItem value="verifying">Verifying</SelectItem>
                <SelectItem value="succeeded">Succeeded</SelectItem>
                <SelectItem value="failed">Failed</SelectItem>
                <SelectItem value="cancelled">Cancelled</SelectItem>
                <SelectItem value="BudgetExceeded">Budget exceeded</SelectItem>
                <SelectItem value="TestTamperingDetected">Tampering detected</SelectItem>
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
      {tasks === undefined ? <TableSkeleton label="Loading tasks" /> : tasks === null ? <LoadError title="Could not load tasks" message="Check your connection or retry." onRetry={() => { const gen = ++requestGenRef.current; setTasks(undefined); void fetchTasks(0, namespace, platform, "", userFilter, limit, appliedSearch, statusFilter).then((rows) => { if (requestGenRef.current === gen) resetTasks(rows); }).catch((cause: unknown) => { if (requestGenRef.current !== gen) return; setTasks(null); toast.add({ title: "Could not load tasks", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }); }} /> : tasks.length ? <div className="grid min-w-0 gap-8">
        {activeTasks.length > 0 && <section className="min-w-0" aria-labelledby="active-tasks-heading"><div className="mb-3 flex items-baseline justify-between gap-3"><h2 id="active-tasks-heading" className="text-sm font-medium">Active runs</h2><span className="font-mono text-xs tabular-nums text-muted-foreground">{activeTasks.length}</span></div>{taskTable(active, "No active runs")}</section>}
        <section className="flex min-w-0 flex-col gap-3" aria-labelledby="task-history-heading">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 id="task-history-heading" className="text-sm font-medium">History<span className="ml-2 font-mono text-xs font-normal text-muted-foreground">{finishedTasks.length}{hasMore ? "+" : ""}</span></h2>
          </div>
          {taskTable(history, hasActiveFilter ? "No matching finished runs" : "No finished runs")}
          {(finishedTasks.length > 0 || hasMore) && (
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-2">
                <span className="text-sm">Rows per page</span>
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
                <span aria-live="polite" className="mr-2 text-sm text-muted-foreground">
                  Page {pageIndex + 1}{!hasMore && ` of ${history.getPageCount()}`}
                </span>
                <Button variant="outline" size="sm" disabled={busy || paging || !history.getCanPreviousPage()} onClick={() => history.previousPage()}>Previous</Button>
                <Button variant="outline" size="sm" disabled={busy || paging || (!hasMore && !history.getCanNextPage())} onClick={() => void showHistoryPage(pageIndex + 1, pageSize)}>
                  {paging ? "Loading…" : "Next"}
                </Button>
              </div>
            </div>
          )}
        </section>
      </div> : <Empty className="border-y"><EmptyHeader><EmptyTitle>{hasActiveFilter ? "No matching tasks" : "No tasks yet"}</EmptyTitle>{!hasActiveFilter && !platform && <EmptyDescription>Submit a task to start an agent run.</EmptyDescription>}</EmptyHeader></Empty>}
    </section>
  </div>;
}

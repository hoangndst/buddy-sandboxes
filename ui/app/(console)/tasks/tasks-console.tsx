"use client";

import { CredentialSelect } from "@/components/credential-select";
import { attributionLabel, credentialLabel, type Attribution, type CredentialBinding, type ProviderCredential } from "@/lib/credential-label";
import { ControlSkeleton, TableSkeleton } from "@/components/loading-content";
import { CredentialName } from "@/components/credential-name";
import { StatusBadge } from "@/components/status-badge";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { resolveHarnessProvider } from "@/lib/harness-provider";
import { readGatewayError } from "@/lib/gateway-error";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { MarkdownField } from "@/components/markdown-field";
import { toast } from "@/components/ui/toast";

type Task = Attribution & CredentialBinding & {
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
type Agent = CredentialBinding & { id: string; name: string; harnessId?: string; credentialId?: string | null; ownerKind?: string; enabled?: boolean };
const activeStatuses = new Set(["pending", "running", "queued"]);

function formatTaskTokens(task: Task): string {
  const total = (task.usedInputTokens ?? 0) + (task.usedOutputTokens ?? 0) + (task.usedCachedTokens ?? 0);
  if (total === 0 && !task.maxTotalTokens) return "-";
  return task.maxTotalTokens ? `${total.toLocaleString()} / ${task.maxTotalTokens.toLocaleString()}` : total.toLocaleString();
}

function formatTaskCost(task: Task): string {
  const used = task.usedCostCents ?? 0;
  if (used === 0 && !task.maxCostCents) return "-";
  const usedStr = `$${(used / 100).toFixed(4)}`;
  return task.maxCostCents ? `${usedStr} / $${(task.maxCostCents / 100).toFixed(2)}` : usedStr;
}

export function TasksConsole({ userId = "", canManageNamespace = false }: { userId?: string; canManageNamespace?: boolean }) {
  const [tasks, setTasks] = useState<Task[] | null>();
  const [agents, setAgents] = useState<Agent[]>();
  const [credentials, setCredentials] = useState<ProviderCredential[]>();
  const [workspaceName, setWorkspaceName] = useState("");
  const [prompt, setPrompt] = useState("");
  const [agentId, setAgentId] = useState("");
  const [credentialId, setCredentialId] = useState("");
  const [modelName, setModelName] = useState("");
  const [targetBranch, setTargetBranch] = useState("");
  const [namespace, setNamespace] = useState("");
  const [maxAttempts, setMaxAttempts] = useState("");
  const [maxTotalTokens, setMaxTotalTokens] = useState("");
  const [maxCostCents, setMaxCostCents] = useState("");
  const [maxTurns, setMaxTurns] = useState("");
  const [testOracle, setTestOracle] = useState("");
  const [busy, setBusy] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const submissionRef = useRef<{ payload: string; key: string } | null>(null);

  const refresh = useCallback(async () => {
    const response = await gatewayClientFetch("/api/gateway/tasks", { cache: "no-store" });
    if (!response.ok) throw new Error(await readGatewayError(response));
    const data = await response.json() as { tasks?: Task[] };
    setTasks(data.tasks ?? []);
  }, []);

  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/tasks", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ tasks?: Task[] }>;
    }).then((data) => { if (current) setTasks(data.tasks ?? []); }).catch((cause: unknown) => { if (!current) return; setTasks(null); toast.add({ title: "Could not load tasks", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    return () => { current = false; };
  }, []);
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
    }).then((data) => { if (current) { const items = data.agents ?? data.items ?? []; setAgents(items); setAgentId((id) => id || items.find((agent) => agent.enabled !== false)?.id || ""); } }).catch((cause: unknown) => { if (!current) return; setAgents([]); toast.add({ title: "Could not load agents", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    return () => { current = false; };
  }, [createOpen]);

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
      setWorkspaceName(""); setPrompt(""); setAgentId(""); setCredentialId(""); setModelName(""); setTargetBranch(""); setNamespace(""); setMaxAttempts(""); setMaxTotalTokens(""); setMaxCostCents(""); setMaxTurns(""); setTestOracle(""); setCreateOpen(false); toast.add({ title: "Task submitted", type: "success" });
    } catch (cause) { toast.add({ title: "Could not submit task", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  async function cancel(id: string, method: "DELETE" | "POST") {
    setBusy(true);
    try {
      const suffix = method === "POST" ? "/cancel" : "";
      const response = await fetch(`/api/gateway/tasks/${encodeURIComponent(id)}${suffix}`, { method });
      if (!response.ok) throw new Error((await response.text()) || `Cancel failed (${response.status})`);
      await refresh(); toast.add({ title: "Task cancellation requested", type: "success" });
    } catch (cause) { toast.add({ title: "Could not cancel task", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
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
      })].filter(Boolean).join(" · ")
    : undefined;
  const taskCredentials = (credentials ?? []).filter((item) => item.id !== selectedAgent?.credentialId && ["openai", "anthropic"].includes(item.service) && item.scope !== "sandbox" && (!agentProvider || item.service === agentProvider));
  const knownProviderHarness = ["codex", "claude", "claude-code", "opencode", "hermes"].includes(selectedHarness);
  const needsCredential = Boolean(selectedAgent && !selectedAgent.credentialId && knownProviderHarness);
  const activeTasks = (tasks ?? []).filter((task) => activeStatuses.has(task.status.toLowerCase()));
  const finishedTasks = (tasks ?? []).filter((task) => !activeStatuses.has(task.status.toLowerCase()));
  const canCancelTask = (task: Task) => canManageNamespace || (Boolean(userId) && task.userId === userId);
  function taskTable(rows: Task[], allowCancel: boolean, emptyTitle: string, emptyDescription: string) {
    if (!rows.length) return <Empty className="border-y"><EmptyHeader><EmptyTitle>{emptyTitle}</EmptyTitle><EmptyDescription>{emptyDescription}</EmptyDescription></EmptyHeader></Empty>;
    return <div className="overflow-x-auto border-y"><Table className="min-w-[780px]"><TableHeader><TableRow><TableHead>Task</TableHead><TableHead>Agent</TableHead><TableHead>Credential</TableHead><TableHead>Usage</TableHead><TableHead>Status</TableHead><TableHead>Submitted</TableHead>{allowCancel && <TableHead className="text-right">Action</TableHead>}</TableRow></TableHeader><TableBody>{rows.map((task) => <TableRow key={task.id}><TableCell className="max-w-[32rem]"><Link className="font-medium hover:underline" href={`/tasks/${encodeURIComponent(task.id)}`}>{task.workspaceName || "Scratch workspace"}</Link><span className="block truncate font-mono text-xs text-muted-foreground">{task.id}</span><span className="mt-1 block line-clamp-2 whitespace-normal text-xs text-muted-foreground">{task.prompt}</span></TableCell><TableCell className="text-sm">{task.agentId ? <Link className="hover:underline" href={`/agents/${encodeURIComponent(task.agentId)}`}>{task.agentName || "Unnamed agent"}</Link> : task.agentName || "-"}{task.modelName && <span className="block text-xs text-muted-foreground">{task.modelName}</span>}</TableCell><TableCell><CredentialName binding={task} id={task.credentialId} fallback="-"/></TableCell><TableCell className="whitespace-nowrap font-mono text-xs text-muted-foreground"><div>{formatTaskTokens(task)} tok</div><div>{formatTaskCost(task)}{task.usedTurns || task.maxTurns ? ` · ${task.usedTurns ?? 0}${task.maxTurns ? `/${task.maxTurns}` : ""}t` : ""}</div></TableCell><TableCell><StatusBadge status={task.status}/></TableCell><TableCell className="whitespace-nowrap text-muted-foreground"><span>{new Date(task.createdAt).toLocaleString()}</span>{attributionLabel(task) && <span className="block text-xs">by {attributionLabel(task)}</span>}</TableCell>{allowCancel && <TableCell className="text-right">{activeStatuses.has(task.status.toLowerCase()) && canCancelTask(task) && <Button variant="outline" size="sm" disabled={busy} onClick={() => void cancel(task.id, "DELETE")}>Cancel</Button>}</TableCell>}</TableRow>)}</TableBody></Table></div>;
  }

  return <div className="grid min-w-0 gap-6">
    <header className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
      <div><h1 className="text-3xl font-medium tracking-tight">Tasks</h1><p className="mt-2 max-w-prose text-sm text-muted-foreground">Track active agent runs and review finished work.</p></div>
      <Button className="sm:shrink-0" disabled={tasks === undefined} onClick={() => { setAgents(undefined); setCredentials(undefined); setCreateOpen(true); }}>Submit task</Button>
    </header>
    <Dialog open={createOpen} onOpenChange={setCreateOpen}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:w-[calc(100%-2rem)] sm:max-w-2xl"><DialogHeader><DialogTitle>Submit a task</DialogTitle><DialogDescription>Submit a prompt to run in a workspace or scratch environment.</DialogDescription></DialogHeader><form className="flex min-h-0 flex-1 flex-col" onSubmit={create}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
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
        )}<FieldDescription>{needsCredential ? taskCredentials.length ? "Select a credential to run this task." : "Add a compatible provider credential under Credentials." : "Choose a different credential for this task, or keep the agent setting."}</FieldDescription></Field>}
      <Field><FieldLabel htmlFor="task-model">Model override (optional)</FieldLabel><Input id="task-model" value={modelName} onChange={(event) => setModelName(event.target.value)} placeholder="Use agent or credential default"/></Field>
      <Field><FieldLabel htmlFor="task-namespace">Namespace (optional)</FieldLabel><Input id="task-namespace" value={namespace} onChange={(event) => setNamespace(event.target.value)} placeholder="Use your current namespace"/></Field><Field><FieldLabel htmlFor="task-attempts">Maximum attempts (optional)</FieldLabel><Input id="task-attempts" type="number" min="1" value={maxAttempts} onChange={(event) => setMaxAttempts(event.target.value)}/></Field></div></FieldSet>
      <FieldSet className="min-w-0"><FieldLegend>Limits &amp; test oracle (optional)</FieldLegend><div className="grid grid-cols-1 gap-4 sm:grid-cols-3"><Field><FieldLabel htmlFor="task-max-tokens">Max tokens</FieldLabel><Input id="task-max-tokens" type="number" min="1" value={maxTotalTokens} onChange={(event) => setMaxTotalTokens(event.target.value)} placeholder="Unlimited"/></Field><Field><FieldLabel htmlFor="task-max-cost">Max cost (cents)</FieldLabel><Input id="task-max-cost" type="number" min="1" value={maxCostCents} onChange={(event) => setMaxCostCents(event.target.value)} placeholder="Unlimited"/></Field><Field><FieldLabel htmlFor="task-max-turns">Max turns</FieldLabel><Input id="task-max-turns" type="number" min="1" value={maxTurns} onChange={(event) => setMaxTurns(event.target.value)} placeholder="Unlimited"/></Field></div><Field><FieldLabel htmlFor="task-test-oracle">Test oracle patterns (optional)</FieldLabel><Input id="task-test-oracle" value={testOracle} onChange={(event) => setTestOracle(event.target.value)} placeholder="tests/, *_test.go"/></Field></FieldSet>
      </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>Cancel</Button><Button type="submit" disabled={busy || !agents?.some((agent) => agent.enabled !== false) || (needsCredential && !credentialId)}>{busy ? "Submitting…" : "Submit task"}</Button></DialogFooter></form></DialogContent></Dialog>
    <section className="min-w-0">
      {tasks === undefined ? <TableSkeleton label="Loading tasks" /> : tasks === null ? <Button variant="outline" onClick={() => window.location.reload()}>Retry loading tasks</Button> : tasks.length ? <div className="grid min-w-0 gap-8">
        <section className="min-w-0" aria-labelledby="active-tasks-heading"><div className="mb-3 flex items-baseline justify-between gap-3"><h3 id="active-tasks-heading" className="text-sm font-medium">Active runs</h3><span className="font-mono text-xs tabular-nums text-muted-foreground">{activeTasks.length}</span></div>{taskTable(activeTasks, true, "No active runs", "Submitted tasks will appear here until they finish.")}</section>
        <section className="min-w-0" aria-labelledby="task-history-heading"><div className="mb-3 flex items-baseline justify-between gap-3"><h3 id="task-history-heading" className="text-sm font-medium">History</h3><span className="font-mono text-xs tabular-nums text-muted-foreground">{finishedTasks.length}</span></div>{taskTable(finishedTasks, false, "No finished runs", "Completed, failed, or cancelled runs will appear here.")}</section>
      </div> : <Empty className="border-y"><EmptyHeader><EmptyTitle>No tasks yet</EmptyTitle><EmptyDescription>Submit a task to start an agent run.</EmptyDescription></EmptyHeader></Empty>}
    </section>
  </div>;
}

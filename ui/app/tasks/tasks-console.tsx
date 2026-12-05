"use client";

import { StatusBadge } from "@/components/status-badge";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";

type Task = { id: string; workspaceName: string; prompt: string; status: string; createdAt: string; agentId?: string };
type Agent = { id: string; name: string; enabled?: boolean };

export function TasksConsole() {
  const [tasks, setTasks] = useState<Task[]>([]);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [workspaceName, setWorkspaceName] = useState("");
  const [prompt, setPrompt] = useState("");
  const [agentId, setAgentId] = useState("");
  const [targetBranch, setTargetBranch] = useState("");
  const [namespace, setNamespace] = useState("");
  const [maxAttempts, setMaxAttempts] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const submissionRef = useRef<{ payload: string; key: string } | null>(null);

  const refresh = useCallback(async () => {
    const response = await fetch("/api/gateway/tasks", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load tasks (${response.status})`);
    const data = await response.json() as { tasks?: Task[] };
    setTasks(data.tasks ?? []);
  }, []);

  useEffect(() => {
    let current = true;
    fetch("/api/gateway/tasks", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load tasks (${response.status})`);
      return response.json() as Promise<{ tasks?: Task[] }>;
    }).then((data) => { if (current) setTasks(data.tasks ?? []); }).catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load tasks"); });
    return () => { current = false; };
  }, []);
  useEffect(() => {
    let current = true;
    fetch("/api/gateway/agents", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load agents (${response.status})`);
      return response.json() as Promise<{ agents?: Agent[]; items?: Agent[] }>;
    }).then((data) => { if (current) { const items = data.agents ?? data.items ?? []; setAgents(items); setAgentId((id) => id || items.find((agent) => agent.enabled !== false)?.id || ""); } }).catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load agents"); });
    return () => { current = false; };
  }, []);

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); setBusy(true); setError(""); setMessage("");
    try {
      const payload = JSON.stringify({ workspaceName, prompt, agentId, ...(targetBranch ? { targetBranch } : {}), ...(namespace ? { namespace } : {}), ...(maxAttempts ? { maxAttempts: Number(maxAttempts) } : {}) });
      const key = submissionRef.current?.payload === payload ? submissionRef.current.key : crypto.randomUUID();
      submissionRef.current = { payload, key };
      const response = await fetch("/api/gateway/tasks", { method: "POST", headers: { "content-type": "application/json", "idempotency-key": key }, body: payload });
      if (!response.ok) throw new Error((await response.text()) || `Submit failed (${response.status})`);
      submissionRef.current = null;
      setWorkspaceName(""); setPrompt(""); setAgentId(""); setTargetBranch(""); setNamespace(""); setMaxAttempts(""); setCreateOpen(false); setMessage("Task submitted."); await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not submit task"); }
    finally { setBusy(false); }
  }

  async function cancel(id: string, method: "DELETE" | "POST") {
    setBusy(true); setError(""); setMessage("");
    try {
      const suffix = method === "POST" ? "/cancel" : "";
      const response = await fetch(`/api/gateway/tasks/${encodeURIComponent(id)}${suffix}`, { method });
      if (!response.ok) throw new Error((await response.text()) || `Cancel failed (${response.status})`);
      setMessage("Task cancellation requested."); await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not cancel task"); }
    finally { setBusy(false); }
  }

  return <div className="grid gap-6">
    <div className="flex justify-end"><Button onClick={() => setCreateOpen(true)}>Submit task</Button></div>
    <Dialog open={createOpen} onOpenChange={setCreateOpen}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:max-w-2xl"><DialogHeader><DialogTitle>Submit a task</DialogTitle><DialogDescription>Send a prompt to the task runner for the named workspace.</DialogDescription></DialogHeader><form className="flex min-h-0 flex-1 flex-col" onSubmit={create}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <Field><FieldLabel htmlFor="task-workspace">Workspace name</FieldLabel><Input id="task-workspace" value={workspaceName} onChange={(event) => setWorkspaceName(event.target.value)} required/></Field>
      <Field><FieldLabel htmlFor="task-prompt">Prompt</FieldLabel><Textarea id="task-prompt" value={prompt} onChange={(event) => setPrompt(event.target.value)} rows={5} required/></Field>
      <FieldSet><FieldLegend>Task options</FieldLegend><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="task-agent">Agent</FieldLabel><Select value={agentId} onValueChange={(value) => { if (value) setAgentId(value); }}><SelectTrigger id="task-agent" className="w-full"><SelectValue placeholder="Choose an agent"/></SelectTrigger><SelectContent>{agents.filter((agent) => agent.enabled !== false).map((agent) => <SelectItem key={agent.id} value={agent.id}>{agent.name} ({agent.id})</SelectItem>)}</SelectContent></Select><FieldDescription>{agents.length ? "Select the agent for this task." : "Create an agent before submitting a task."}</FieldDescription></Field><Field><FieldLabel htmlFor="task-branch">Target branch (optional)</FieldLabel><Input id="task-branch" value={targetBranch} onChange={(event) => setTargetBranch(event.target.value)}/></Field>
      <Field><FieldLabel htmlFor="task-namespace">Namespace (optional)</FieldLabel><Input id="task-namespace" value={namespace} onChange={(event) => setNamespace(event.target.value)} placeholder="Use your current namespace"/></Field><Field><FieldLabel htmlFor="task-attempts">Maximum attempts (optional)</FieldLabel><Input id="task-attempts" type="number" min="1" value={maxAttempts} onChange={(event) => setMaxAttempts(event.target.value)}/></Field></div></FieldSet>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>Cancel</Button><Button type="submit" disabled={busy || !agents.some((agent) => agent.enabled !== false)}>{busy ? "Submitting…" : "Submit task"}</Button></DialogFooter></form></DialogContent></Dialog>
    <Card><CardHeader><CardTitle>Tasks</CardTitle><CardDescription>Inspect task metadata and execution attempts.</CardDescription></CardHeader><CardContent>{tasks.length ? <div className="overflow-x-auto"><Table className="min-w-[640px]"><TableHeader><TableRow><TableHead>Workspace</TableHead><TableHead>Status</TableHead><TableHead>Prompt</TableHead><TableHead>Created</TableHead><TableHead className="text-right">Actions</TableHead></TableRow></TableHeader><TableBody>{tasks.map((task) => <TableRow key={task.id}><TableCell><Link className="font-medium hover:underline" href={`/tasks/${encodeURIComponent(task.id)}`}>{task.workspaceName}</Link><span className="block font-mono text-xs text-muted-foreground">{task.id}</span></TableCell><TableCell><StatusBadge status={task.status}/></TableCell><TableCell className="max-w-96 truncate">{task.prompt}</TableCell><TableCell className="text-muted-foreground">{new Date(task.createdAt).toLocaleString()}</TableCell><TableCell className="text-right">{["pending", "running", "queued"].includes(task.status.toLowerCase()) && <Button variant="outline" size="sm" disabled={busy} onClick={() => void cancel(task.id, "DELETE")}>Cancel</Button>}</TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No tasks yet</EmptyTitle><EmptyDescription>Submit a task to start an agent run.</EmptyDescription></EmptyHeader></Empty>}</CardContent></Card>
    {message && <p role="status" className="text-sm text-muted-foreground">{message}</p>}{error && <p role="alert" className="text-sm text-destructive">{error}</p>}
  </div>;
}

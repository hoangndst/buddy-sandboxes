"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { HarnessesConsole, type Harness } from "@/app/agents/harnesses-console";
import type { Agent } from "@/app/agents/agent-types";
import { HarnessIcon } from "@/app/agents/harness-icon";
import { harnessNames } from "@/app/agents/harness-names";
import { StatusBadge } from "@/components/status-badge";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

export function AgentsConsole({ canManage = false, namespace = "" }: { canManage?: boolean; namespace?: string }) {
  const [agents, setAgents] = useState<Agent[]>([]);
  const [harnesses, setHarnesses] = useState<Harness[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<Agent | null>(null);
  const refresh = useCallback(async () => {
    const response = await fetch("/api/gateway/agents", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load agents (${response.status})`);
    const data = await response.json() as { agents?: Agent[]; items?: Agent[] };
    setAgents(data.agents ?? data.items ?? []);
  }, []);
  const refreshHarnesses = useCallback(async () => {
    const response = await fetch("/api/gateway/admin/harnesses", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load harnesses (${response.status})`);
    const data = await response.json() as { items?: Harness[] };
    setHarnesses(data.items ?? []);
  }, []);
  useEffect(() => {
    let current = true;
    fetch("/api/gateway/agents", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load agents (${response.status})`);
      return response.json() as Promise<{ agents?: Agent[]; items?: Agent[] }>;
    }).then((data) => { if (current) setAgents(data.agents ?? data.items ?? []); }).catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load agents"); });
    return () => { current = false; };
  }, []);
  useEffect(() => {
    if (!canManage) return;
    let current = true;
    fetch("/api/gateway/admin/harnesses", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load harnesses (${response.status})`);
      return response.json() as Promise<{ items?: Harness[] }>;
    }).then((data) => { if (current) setHarnesses(data.items ?? []); }).catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load harnesses"); });
    return () => { current = false; };
  }, [canManage]);
  async function remove() {
    if (!deleteTarget) return;
    setBusy(true); setError("");
    try {
      const response = await fetch(`/api/gateway/agents/${encodeURIComponent(deleteTarget.id)}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || `Delete failed (${response.status})`);
      setDeleteTarget(null); setMessage("Agent removed or disabled."); await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not delete agent"); }
    finally { setBusy(false); }
  }
  const canManageAgent = (agent: Agent) => canManage || (agent.ownerKind !== "platform" && Boolean(namespace) && agent.ownerNamespace === namespace);
  return <div className="grid gap-6">
    <div className="flex justify-end"><Button nativeButton={false} render={<Link href="/agents/new"/>} disabled={canManage && !harnesses.some((item) => item.enabled)}>Create agent</Button></div>
    {canManage && <HarnessesConsole harnesses={harnesses} refresh={refreshHarnesses}/>}
    <Card><CardHeader><CardTitle>Available agents</CardTitle><CardDescription>Agent IDs can be selected when submitting a task.</CardDescription></CardHeader><CardContent>{agents.length ? <div className="overflow-x-auto"><Table className="min-w-[900px]"><TableHeader><TableRow><TableHead>Name</TableHead><TableHead>Harness</TableHead><TableHead>Model</TableHead><TableHead>Status</TableHead><TableHead>Limits</TableHead><TableHead>Actions</TableHead></TableRow></TableHeader><TableBody>{agents.map((agent) => <TableRow key={agent.id}><TableCell><Link className="font-medium hover:underline" href={`/agents/${encodeURIComponent(agent.id)}`}>{agent.name}</Link><span className="block font-mono text-xs text-muted-foreground">{agent.id}</span></TableCell><TableCell><span className="inline-flex items-center gap-2"><HarnessIcon id={agent.harnessId}/>{harnessNames[agent.harnessId] || agent.harnessId}</span></TableCell><TableCell>{agent.modelName}</TableCell><TableCell><StatusBadge status={agent.enabled === false ? "disabled" : "enabled"} label={agent.enabled === false ? "Disabled" : "Enabled"}/></TableCell><TableCell className="text-muted-foreground">{agent.maxSteps ?? "—"} steps · {agent.timeoutSeconds ?? "—"} sec</TableCell><TableCell><div className="flex items-center gap-2"><Button variant="outline" size="sm" nativeButton={false} render={<Link href={`/agents/${encodeURIComponent(agent.id)}`}/>}>View</Button>{canManageAgent(agent) && <><Button variant="outline" size="sm" nativeButton={false} render={<Link href={`/agents/${encodeURIComponent(agent.id)}/edit`}/>}>Edit</Button><AlertDialog open={deleteTarget?.id === agent.id} onOpenChange={(open) => setDeleteTarget(open ? agent : null)}><AlertDialogTrigger render={<Button variant="destructive" size="sm" disabled={busy}/>}>Delete</AlertDialogTrigger><AlertDialogContent><AlertDialogHeader><AlertDialogTitle>Remove {agent.name}?</AlertDialogTitle><AlertDialogDescription>If this agent has task history, it will be disabled instead of removed.</AlertDialogDescription></AlertDialogHeader><AlertDialogFooter><AlertDialogCancel>Keep agent</AlertDialogCancel><AlertDialogAction onClick={() => void remove()}>Remove agent</AlertDialogAction></AlertDialogFooter></AlertDialogContent></AlertDialog></>}</div></TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No agents</EmptyTitle><EmptyDescription>Create an agent to configure task runs.</EmptyDescription></EmptyHeader></Empty>}</CardContent></Card>
    {message && <p role="status" className="text-sm text-muted-foreground">{message}</p>}{error && <p role="alert" className="text-sm text-destructive">{error}</p>}
  </div>;
}

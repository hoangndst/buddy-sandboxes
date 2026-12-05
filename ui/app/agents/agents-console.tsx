"use client";

import { useCallback, useEffect, useState } from "react";
import { HarnessesConsole, type Harness } from "@/app/agents/harnesses-console";
import { HarnessIcon, harnessNames } from "@/app/agents/harness-icon";
import { StatusBadge } from "@/components/status-badge";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";

type Agent = { id: string; name: string; harnessId: string; ownerKind?: string; ownerNamespace?: string; enabled?: boolean; modelName: string; description?: string; maxSteps?: number; timeoutSeconds?: number; systemPrompt?: string; verificationCommand?: string; verificationTimeoutSeconds?: number };

export function AgentsConsole({ canManage = false, namespace = "" }: { canManage?: boolean; namespace?: string }) {
  const [agents, setAgents] = useState<Agent[]>([]);
  const [harnesses, setHarnesses] = useState<Harness[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [selected, setSelected] = useState<Agent | null>(null);
  const [editing, setEditing] = useState<Agent | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Agent | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [harnessId, setHarnessId] = useState("codex");
  const [enabled, setEnabled] = useState("true");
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
    setHarnessId((current) => data.items?.some((item) => item.id === current && item.enabled) ? current : data.items?.find((item) => item.enabled)?.id ?? "");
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
    }).then((data) => { if (current) { const items = data.items ?? []; setHarnesses(items); setHarnessId(items.find((item) => item.enabled)?.id ?? ""); } }).catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load harnesses"); });
    return () => { current = false; };
  }, [canManage]);

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); setBusy(true); setError(""); setMessage("");
    const formElement = event.currentTarget;
    const form = new FormData(formElement);
    const optional = (key: string) => String(form.get(key) ?? "").trim();
    const payload = {
      ...(!editing && optional("id") ? { id: optional("id") } : {}),
      name: optional("name"),
      harnessId,
      ...(!editing && canManage ? { ownerKind: "platform" } : {}),
      modelName: optional("modelName"),
      description: optional("description"),
      systemPrompt: optional("systemPrompt"),
      verificationCommand: optional("verificationCommand"),
      enabled: enabled === "true",
      ...(optional("maxSteps") ? { maxSteps: Number(optional("maxSteps")) } : {}),
      ...(optional("timeoutSeconds") ? { timeoutSeconds: Number(optional("timeoutSeconds")) } : {}),
      ...(optional("verificationTimeoutSeconds") ? { verificationTimeoutSeconds: Number(optional("verificationTimeoutSeconds")) } : {}),
    };
    try {
      const response = await fetch(editing ? `/api/gateway/agents/${encodeURIComponent(editing.id)}` : "/api/gateway/agents", { method: editing ? "PATCH" : "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(payload) });
      if (!response.ok) throw new Error((await response.text()) || `${editing ? "Save" : "Create"} failed (${response.status})`);
      formElement.reset(); setHarnessId(harnesses.find((item) => item.enabled)?.id ?? "codex"); setEnabled("true"); setCreateOpen(false); setMessage(editing ? "Agent updated." : "Agent created."); setEditing(null); await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : `Could not ${editing ? "update" : "create"} agent`); }
    finally { setBusy(false); }
  }

  function edit(agent: Agent) {
    setEditing(agent); setHarnessId(agent.harnessId); setEnabled(String(agent.enabled !== false)); setError(""); setCreateOpen(true);
  }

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

  function canManageAgent(agent: Agent) {
    return canManage || (agent.ownerKind !== "platform" && Boolean(namespace) && agent.ownerNamespace === namespace);
  }

  const limitFields: [string, string, number | undefined][] = [
    ["maxSteps", "Max steps", editing?.maxSteps],
    ["timeoutSeconds", "Timeout (sec)", editing?.timeoutSeconds],
    ["verificationTimeoutSeconds", "Verify timeout (sec)", editing?.verificationTimeoutSeconds],
  ];

  async function inspect(id: string) {
    setError("");
    try {
      const response = await fetch(`/api/gateway/agents/${encodeURIComponent(id)}`, { cache: "no-store" });
      if (!response.ok) throw new Error(`Could not inspect agent (${response.status})`);
      setSelected(await response.json() as Agent);
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not inspect agent"); }
  }

  return <div className="grid gap-6">
    <div className="flex justify-end"><Button onClick={() => { setEditing(null); setEnabled("true"); setError(""); setCreateOpen(true); }} disabled={canManage && !harnesses.some((item) => item.enabled)}>Create agent</Button></div>
    {canManage && <HarnessesConsole harnesses={harnesses} refresh={refreshHarnesses}/>}
    <Card><CardHeader><CardTitle>Available agents</CardTitle><CardDescription>Agent IDs can be selected when submitting a task.</CardDescription></CardHeader><CardContent>{agents.length ? <div className="overflow-x-auto"><Table className="min-w-[900px]"><TableHeader><TableRow><TableHead>Name</TableHead><TableHead>Harness</TableHead><TableHead>Model</TableHead><TableHead>Status</TableHead><TableHead>Limits</TableHead><TableHead>Actions</TableHead></TableRow></TableHeader><TableBody>{agents.map((agent) => <TableRow key={agent.id}><TableCell><span className="font-medium">{agent.name}</span><span className="block font-mono text-xs text-muted-foreground">{agent.id}</span></TableCell><TableCell><span className="inline-flex items-center gap-2"><HarnessIcon id={agent.harnessId}/>{harnessNames[agent.harnessId] || agent.harnessId}</span></TableCell><TableCell>{agent.modelName}</TableCell><TableCell><StatusBadge status={agent.enabled === false ? "disabled" : "enabled"} label={agent.enabled === false ? "Disabled" : "Enabled"}/></TableCell><TableCell className="text-muted-foreground">{agent.maxSteps ?? "—"} steps · {agent.timeoutSeconds ?? "—"} sec</TableCell><TableCell><div className="flex items-center gap-2"><Button variant="outline" size="sm" disabled={busy} onClick={() => void inspect(agent.id)}>Inspect</Button>{canManageAgent(agent) && <><Button variant="outline" size="sm" disabled={busy} onClick={() => edit(agent)}>Edit</Button><AlertDialog open={deleteTarget?.id === agent.id} onOpenChange={(open) => setDeleteTarget(open ? agent : null)}><AlertDialogTrigger render={<Button variant="destructive" size="sm" disabled={busy}/>}>Delete</AlertDialogTrigger><AlertDialogContent><AlertDialogHeader><AlertDialogTitle>Remove {agent.name}?</AlertDialogTitle><AlertDialogDescription>If this agent has task history, it will be disabled instead of removed.</AlertDialogDescription></AlertDialogHeader><AlertDialogFooter><AlertDialogCancel>Keep agent</AlertDialogCancel><AlertDialogAction onClick={() => void remove()}>Remove agent</AlertDialogAction></AlertDialogFooter></AlertDialogContent></AlertDialog></>}</div></TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No agents</EmptyTitle><EmptyDescription>Create an agent to configure task runs.</EmptyDescription></EmptyHeader></Empty>}</CardContent></Card>
    <Dialog open={createOpen} onOpenChange={(open) => { setCreateOpen(open); if (!open) setEditing(null); }}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:max-w-3xl"><DialogHeader><DialogTitle>{editing ? `Edit ${editing.name}` : "Create agent"}</DialogTitle><DialogDescription>{editing ? "Update this agent configuration." : canManage ? "Register a platform agent configuration." : "Create an agent for your account."}</DialogDescription></DialogHeader><form key={editing?.id ?? "new-agent"} className="flex min-h-0 flex-1 flex-col" onSubmit={create}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <FieldSet><FieldLegend>Agent</FieldLegend><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="agent-name">Name</FieldLabel><Input id="agent-name" name="name" defaultValue={editing?.name} required/></Field>{!editing && <Field><FieldLabel htmlFor="agent-id">ID (optional)</FieldLabel><Input id="agent-id" name="id"/></Field>}</div></FieldSet>
      <FieldSet><FieldLegend>Runtime</FieldLegend><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="agent-harness">Harness</FieldLabel><Select value={harnessId} onValueChange={(value) => { if (value) setHarnessId(value); }}><SelectTrigger id="agent-harness" className="w-full"><SelectValue placeholder="Choose a harness"><HarnessIcon id={harnessId}/>{canManage ? harnesses.find((item) => item.id === harnessId)?.name || harnessNames[harnessId] || harnessId : harnessNames[harnessId] || harnessId}</SelectValue></SelectTrigger><SelectContent><SelectGroup>{canManage ? harnesses.filter((item) => item.enabled).map((item) => <SelectItem key={item.id} value={item.id}><HarnessIcon id={item.id}/>{item.name || harnessNames[item.id] || item.id}</SelectItem>) : Object.entries(harnessNames).filter(([id]) => id !== "claude").map(([id, name]) => <SelectItem key={id} value={id}><HarnessIcon id={id}/>{name}</SelectItem>)}</SelectGroup></SelectContent></Select></Field><Field><FieldLabel htmlFor="agent-model">Model name</FieldLabel><Input id="agent-model" name="modelName" required/></Field></div></FieldSet>
      <FieldSet><FieldLegend>Instructions</FieldLegend><Field><FieldLabel htmlFor="agent-description">Description</FieldLabel><Input id="agent-description" name="description" defaultValue={editing?.description}/></Field><Field><FieldLabel htmlFor="agent-system-prompt">System prompt</FieldLabel><Textarea id="agent-system-prompt" name="systemPrompt" rows={4} defaultValue={editing?.systemPrompt}/></Field></FieldSet>
      <FieldSet><FieldLegend>Execution</FieldLegend><Field><FieldLabel htmlFor="agent-verification">Verification command</FieldLabel><Input id="agent-verification" name="verificationCommand" defaultValue={editing?.verificationCommand}/></Field><div className="grid gap-4 sm:grid-cols-3">{limitFields.map(([key, label, value]) => <Field key={key}><FieldLabel htmlFor={`agent-${key}`}>{label}</FieldLabel><Input id={`agent-${key}`} name={key} type="number" min="1" defaultValue={value}/></Field>)}</div></FieldSet>
      {editing && <Field><FieldLabel htmlFor="agent-enabled">Status</FieldLabel><Select value={enabled} onValueChange={(value) => { if (value) setEnabled(value); }}><SelectTrigger id="agent-enabled" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectItem value="true">Enabled</SelectItem><SelectItem value="false">Disabled</SelectItem></SelectContent></Select></Field>}
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? editing ? "Saving…" : "Creating…" : editing ? "Save changes" : "Create agent"}</Button></DialogFooter></form></DialogContent></Dialog>
    <Dialog open={selected !== null} onOpenChange={(open) => { if (!open) setSelected(null); }}><DialogContent className="min-w-0 max-h-[85dvh] w-[min(48rem,calc(100vw-2rem))] max-w-none overflow-y-auto"><DialogHeader><DialogTitle>{selected?.name ?? "Agent"}</DialogTitle><DialogDescription>{selected?.id}</DialogDescription></DialogHeader>{selected && <div className="grid min-w-0 gap-3 text-sm"><p>Harness: {selected.harnessId} · Model: {selected.modelName}</p><p className="break-words">{selected.description ?? "No description."}</p><p>Maximum steps: {selected.maxSteps ?? "—"} · Timeout: {selected.timeoutSeconds ?? "—"} seconds · Verification timeout: {selected.verificationTimeoutSeconds ?? "—"} seconds</p>{selected.systemPrompt && <div className="min-w-0"><h3 className="mb-1 font-medium">System prompt</h3><pre className="max-h-64 max-w-full overflow-auto whitespace-pre-wrap break-all bg-muted p-3 font-mono text-xs leading-5">{selected.systemPrompt}</pre></div>}{selected.verificationCommand && <p className="break-all">Verification command: <code>{selected.verificationCommand}</code></p>}</div>}</DialogContent></Dialog>
    {message && <p role="status" className="text-sm text-muted-foreground">{message}</p>}{error && <p role="alert" className="text-sm text-destructive">{error}</p>}
  </div>;
}

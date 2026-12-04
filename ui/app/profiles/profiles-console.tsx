"use client";

import { useCallback, useEffect, useState } from "react";
import Image from "next/image";
import { Cube } from "@phosphor-icons/react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";

type Profile = { id: string; name: string; harnessId: string; ownerKind?: string; ownerNamespace?: string; enabled?: boolean; modelName: string; description?: string; maxSteps?: number; timeoutSeconds?: number; systemPrompt?: string; verificationCommand?: string; verificationTimeoutSeconds?: number };

export function ProfilesConsole({ canManage = false }: { canManage?: boolean }) {
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [selected, setSelected] = useState<Profile | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [harnessId, setHarnessId] = useState("codex");
  const refresh = useCallback(async () => {
    const response = await fetch("/api/gateway/agents", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load agents (${response.status})`);
    const data = await response.json() as { agents?: Profile[]; items?: Profile[] };
    setProfiles(data.agents ?? data.items ?? []);
  }, []);
  useEffect(() => {
    let current = true;
    fetch("/api/gateway/agents", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load agents (${response.status})`);
      return response.json() as Promise<{ agents?: Profile[]; items?: Profile[] }>;
    }).then((data) => { if (current) setProfiles(data.agents ?? data.items ?? []); }).catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load agents"); });
    return () => { current = false; };
  }, []);

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); setBusy(true); setError(""); setMessage("");
    const formElement = event.currentTarget;
    const form = new FormData(formElement);
    const optional = (key: string) => String(form.get(key) ?? "").trim();
    const payload = {
      ...(optional("id") ? { id: optional("id") } : {}),
      name: optional("name"),
      harnessId,
      ...(canManage ? { ownerKind: "platform" } : {}),
      modelName: optional("modelName"),
      ...(optional("description") ? { description: optional("description") } : {}),
      ...(optional("systemPrompt") ? { systemPrompt: optional("systemPrompt") } : {}),
      ...(optional("verificationCommand") ? { verificationCommand: optional("verificationCommand") } : {}),
      ...(optional("maxSteps") ? { maxSteps: Number(optional("maxSteps")) } : {}),
      ...(optional("timeoutSeconds") ? { timeoutSeconds: Number(optional("timeoutSeconds")) } : {}),
      ...(optional("verificationTimeoutSeconds") ? { verificationTimeoutSeconds: Number(optional("verificationTimeoutSeconds")) } : {}),
    };
    try {
      const response = await fetch("/api/gateway/agents", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(payload) });
      if (!response.ok) throw new Error((await response.text()) || `Create failed (${response.status})`);
      formElement.reset(); setHarnessId("codex"); setCreateOpen(false); setMessage("Agent created."); await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not create agent"); }
    finally { setBusy(false); }
  }

  async function inspect(id: string) {
    setError("");
    try {
      const response = await fetch(`/api/gateway/agents/${encodeURIComponent(id)}`, { cache: "no-store" });
      if (!response.ok) throw new Error(`Could not inspect agent (${response.status})`);
      setSelected(await response.json() as Profile);
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not inspect agent"); }
  }

  return <div className="grid gap-6">
    {canManage && <div className="flex justify-end"><Button onClick={() => setCreateOpen(true)}>Create agent</Button></div>}
    <Card><CardHeader><CardTitle>Available agents</CardTitle><CardDescription>Agent IDs can be selected when submitting a task.</CardDescription></CardHeader><CardContent>{profiles.length ? <div className="overflow-x-auto"><Table className="min-w-[720px]"><TableHeader><TableRow><TableHead>Name</TableHead><TableHead>Harness</TableHead><TableHead>Model</TableHead><TableHead>Limits</TableHead><TableHead/></TableRow></TableHeader><TableBody>{profiles.map((profile) => <TableRow key={profile.id}><TableCell><span className="font-medium">{profile.name}</span><span className="block font-mono text-xs text-muted-foreground">{profile.id}</span></TableCell><TableCell><Badge variant="outline">{profile.harnessId}</Badge></TableCell><TableCell>{profile.modelName}</TableCell><TableCell className="text-muted-foreground">{profile.maxSteps ?? "—"} steps · {profile.timeoutSeconds ?? "—"} sec</TableCell><TableCell><Button variant="outline" size="sm" onClick={() => void inspect(profile.id)}>Inspect</Button></TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No agents</EmptyTitle><EmptyDescription>{canManage ? "Create an agent to configure task runs." : "Ask an administrator to create an agent."}</EmptyDescription></EmptyHeader></Empty>}</CardContent></Card>
    {canManage && <Dialog open={createOpen} onOpenChange={setCreateOpen}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:max-w-3xl"><DialogHeader><DialogTitle>Create agent</DialogTitle><DialogDescription>Register a platform agent configuration.</DialogDescription></DialogHeader><form className="flex min-h-0 flex-1 flex-col" onSubmit={create}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <FieldSet><FieldLegend>Agent</FieldLegend><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="profile-name">Name</FieldLabel><Input id="profile-name" name="name" required/></Field><Field><FieldLabel htmlFor="profile-id">ID (optional)</FieldLabel><Input id="profile-id" name="id"/></Field></div></FieldSet>
      <FieldSet><FieldLegend>Runtime</FieldLegend><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="profile-harness">Harness</FieldLabel><Select value={harnessId} onValueChange={(value) => { if (value) setHarnessId(value); }}><SelectTrigger id="profile-harness" className="w-full"><SelectValue>{harnessId === "codex" ? <><Image className="dark:invert" src="/codex.svg" alt="" width={16} height={16} unoptimized/>Codex</> : harnessId === "claude-code" ? <><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Claude Code</> : <><Cube aria-hidden="true"/>Shell</>}</SelectValue></SelectTrigger><SelectContent><SelectGroup><SelectItem value="codex"><Image className="dark:invert" src="/codex.svg" alt="" width={16} height={16} unoptimized/>Codex · OpenAI</SelectItem><SelectItem value="claude-code"><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Claude Code · Anthropic</SelectItem><SelectItem value="shell"><Cube aria-hidden="true"/>Custom / Shell</SelectItem></SelectGroup></SelectContent></Select></Field><Field><FieldLabel htmlFor="profile-model">Model name</FieldLabel><Input id="profile-model" name="modelName" required/></Field></div></FieldSet>
      <FieldSet><FieldLegend>Instructions</FieldLegend><Field><FieldLabel htmlFor="profile-description">Description</FieldLabel><Input id="profile-description" name="description"/></Field><Field><FieldLabel htmlFor="profile-system-prompt">System prompt</FieldLabel><Textarea id="profile-system-prompt" name="systemPrompt" rows={4}/></Field></FieldSet>
      <FieldSet><FieldLegend>Execution</FieldLegend><Field><FieldLabel htmlFor="profile-verification">Verification command</FieldLabel><Input id="profile-verification" name="verificationCommand"/></Field><div className="grid gap-4 sm:grid-cols-3">{[["maxSteps", "Max steps"], ["timeoutSeconds", "Timeout (sec)"], ["verificationTimeoutSeconds", "Verify timeout (sec)"]].map(([key, label]) => <Field key={key}><FieldLabel htmlFor={`profile-${key}`}>{label}</FieldLabel><Input id={`profile-${key}`} name={key} type="number" min="1"/></Field>)}</div></FieldSet>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Creating…" : "Create agent"}</Button></DialogFooter></form></DialogContent></Dialog>}
    <Dialog open={selected !== null} onOpenChange={(open) => { if (!open) setSelected(null); }}><DialogContent><DialogHeader><DialogTitle>{selected?.name ?? "Agent"}</DialogTitle><DialogDescription>{selected?.id}</DialogDescription></DialogHeader>{selected && <div className="grid gap-3 text-sm"><p>Harness: {selected.harnessId} · Model: {selected.modelName}</p><p>{selected.description ?? "No description."}</p><p>Maximum steps: {selected.maxSteps ?? "—"} · Timeout: {selected.timeoutSeconds ?? "—"} seconds · Verification timeout: {selected.verificationTimeoutSeconds ?? "—"} seconds</p>{selected.systemPrompt && <div><h3 className="mb-1 font-medium">System prompt</h3><pre className="max-h-48 overflow-auto bg-muted p-3 font-mono text-xs leading-5">{selected.systemPrompt}</pre></div>}{selected.verificationCommand && <p>Verification command: <code>{selected.verificationCommand}</code></p>}</div>}</DialogContent></Dialog>
    {message && <p role="status" className="text-sm text-muted-foreground">{message}</p>}{error && <p role="alert" className="text-sm text-destructive">{error}</p>}
  </div>;
}

"use client";

import { useCallback, useEffect, useState } from "react";
import Image from "next/image";
import { Cube, TerminalWindow } from "@phosphor-icons/react";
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

type Profile = { id: string; name: string; harnessType: string; modelName: string; description?: string; maxSteps?: number; timeoutSeconds?: number; systemPrompt?: string; verificationCommand?: string; verificationTimeoutSeconds?: number };

export function ProfilesConsole({ canManage = false }: { canManage?: boolean }) {
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [selected, setSelected] = useState<Profile | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [harnessType, setHarnessType] = useState("codex");
  const refresh = useCallback(async () => {
    const response = await fetch("/api/gateway/agent-profiles", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load agent profiles (${response.status})`);
    const data = await response.json() as { items?: Profile[]; profiles?: Profile[] };
    setProfiles(data.items ?? data.profiles ?? []);
  }, []);
  useEffect(() => {
    let current = true;
    fetch("/api/gateway/agent-profiles", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load agent profiles (${response.status})`);
      return response.json() as Promise<{ items?: Profile[]; profiles?: Profile[] }>;
    }).then((data) => { if (current) setProfiles(data.items ?? data.profiles ?? []); }).catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load agent profiles"); });
    return () => { current = false; };
  }, []);

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); setBusy(true); setError(""); setMessage("");
    const formElement = event.currentTarget;
    const form = new FormData(formElement);
    const optional = (key: string) => String(form.get(key) ?? "").trim();
    const payload = {
      id: optional("id"), name: optional("name"), harnessType, modelName: optional("modelName"),
      ...(optional("description") ? { description: optional("description") } : {}),
      ...(optional("systemPrompt") ? { systemPrompt: optional("systemPrompt") } : {}),
      ...(optional("verificationCommand") ? { verificationCommand: optional("verificationCommand") } : {}),
      ...(optional("maxSteps") ? { maxSteps: Number(optional("maxSteps")) } : {}),
      ...(optional("timeoutSeconds") ? { timeoutSeconds: Number(optional("timeoutSeconds")) } : {}),
      ...(optional("verificationTimeoutSeconds") ? { verificationTimeoutSeconds: Number(optional("verificationTimeoutSeconds")) } : {}),
    };
    try {
      const response = await fetch("/api/gateway/agent-profiles", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(payload) });
      if (!response.ok) throw new Error((await response.text()) || `Create failed (${response.status})`);
      formElement.reset(); setHarnessType("codex"); setCreateOpen(false); setMessage("Agent profile created."); await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not create agent profile"); }
    finally { setBusy(false); }
  }

  async function inspect(id: string) {
    setError("");
    try {
      const response = await fetch(`/api/gateway/agent-profiles/${encodeURIComponent(id)}`, { cache: "no-store" });
      if (!response.ok) throw new Error(`Could not inspect profile (${response.status})`);
      setSelected(await response.json() as Profile);
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not inspect profile"); }
  }

  return <div className="grid gap-6">
    {canManage && <div className="flex justify-end"><Button onClick={() => setCreateOpen(true)}>Create profile</Button></div>}
    <Card><CardHeader><CardTitle>Available profiles</CardTitle><CardDescription>Profile IDs can be selected when submitting a task.</CardDescription></CardHeader><CardContent>{profiles.length ? <div className="overflow-x-auto"><Table className="min-w-[720px]"><TableHeader><TableRow><TableHead>Name</TableHead><TableHead>Harness</TableHead><TableHead>Model</TableHead><TableHead>Limits</TableHead><TableHead/></TableRow></TableHeader><TableBody>{profiles.map((profile) => <TableRow key={profile.id}><TableCell><span className="font-medium">{profile.name}</span><span className="block font-mono text-xs text-muted-foreground">{profile.id}</span></TableCell><TableCell><Badge variant="outline">{profile.harnessType}</Badge></TableCell><TableCell>{profile.modelName}</TableCell><TableCell className="text-muted-foreground">{profile.maxSteps ?? "—"} steps · {profile.timeoutSeconds ?? "—"} sec</TableCell><TableCell><Button variant="outline" size="sm" onClick={() => void inspect(profile.id)}>Inspect</Button></TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No agent profiles</EmptyTitle><EmptyDescription>{canManage ? "Create a profile to configure agent runs." : "Ask an administrator to create an agent profile."}</EmptyDescription></EmptyHeader></Empty>}</CardContent></Card>
    {canManage && <Dialog open={createOpen} onOpenChange={setCreateOpen}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:max-w-3xl"><DialogHeader><DialogTitle>Create agent profile</DialogTitle><DialogDescription>Profile creation requires administrator access.</DialogDescription></DialogHeader><form className="flex min-h-0 flex-1 flex-col" onSubmit={create}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <FieldSet><FieldLegend>Profile</FieldLegend><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="profile-name">Name</FieldLabel><Input id="profile-name" name="name" required/></Field><Field><FieldLabel htmlFor="profile-id">ID</FieldLabel><Input id="profile-id" name="id" required/></Field></div></FieldSet>
      <FieldSet><FieldLegend>Agent</FieldLegend><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="profile-harness">Harness type</FieldLabel><Select value={harnessType} onValueChange={(value) => { if (value) setHarnessType(value); }}><SelectTrigger id="profile-harness" className="w-full"><SelectValue>{harnessType === "codex" ? <><Image className="dark:invert" src="/codex.svg" alt="" width={16} height={16} unoptimized/>Codex</> : harnessType === "claude-code" ? <><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Claude Code</> : harnessType === "shell" ? <><TerminalWindow aria-hidden="true"/>Shell</> : <><Cube aria-hidden="true"/>Custom</>}</SelectValue></SelectTrigger><SelectContent><SelectGroup><SelectItem value="codex"><Image className="dark:invert" src="/codex.svg" alt="" width={16} height={16} unoptimized/>Codex · OpenAI</SelectItem><SelectItem value="claude-code"><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Claude Code · Anthropic</SelectItem><SelectItem value="shell"><TerminalWindow aria-hidden="true"/>Shell</SelectItem><SelectItem value="custom"><Cube aria-hidden="true"/>Custom</SelectItem></SelectGroup></SelectContent></Select></Field><Field><FieldLabel htmlFor="profile-model">Model name</FieldLabel><Input id="profile-model" name="modelName" required/></Field></div></FieldSet>
      <FieldSet><FieldLegend>Instructions</FieldLegend><Field><FieldLabel htmlFor="profile-description">Description</FieldLabel><Input id="profile-description" name="description"/></Field><Field><FieldLabel htmlFor="profile-system-prompt">System prompt</FieldLabel><Textarea id="profile-system-prompt" name="systemPrompt" rows={4}/></Field></FieldSet>
      <FieldSet><FieldLegend>Execution</FieldLegend><Field><FieldLabel htmlFor="profile-verification">Verification command</FieldLabel><Input id="profile-verification" name="verificationCommand"/></Field><div className="grid gap-4 sm:grid-cols-3">{[["maxSteps", "Max steps"], ["timeoutSeconds", "Timeout (sec)"], ["verificationTimeoutSeconds", "Verify timeout (sec)"]].map(([key, label]) => <Field key={key}><FieldLabel htmlFor={`profile-${key}`}>{label}</FieldLabel><Input id={`profile-${key}`} name={key} type="number" min="1"/></Field>)}</div></FieldSet>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setCreateOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Creating…" : "Create profile"}</Button></DialogFooter></form></DialogContent></Dialog>}
    <Dialog open={selected !== null} onOpenChange={(open) => { if (!open) setSelected(null); }}><DialogContent><DialogHeader><DialogTitle>{selected?.name ?? "Agent profile"}</DialogTitle><DialogDescription>{selected?.id}</DialogDescription></DialogHeader>{selected && <div className="grid gap-3 text-sm"><p>Harness: {selected.harnessType} · Model: {selected.modelName}</p><p>{selected.description ?? "No description."}</p><p>Maximum steps: {selected.maxSteps ?? "—"} · Timeout: {selected.timeoutSeconds ?? "—"} seconds · Verification timeout: {selected.verificationTimeoutSeconds ?? "—"} seconds</p>{selected.systemPrompt && <div><h3 className="mb-1 font-medium">System prompt</h3><pre className="max-h-48 overflow-auto bg-muted p-3 font-mono text-xs leading-5">{selected.systemPrompt}</pre></div>}{selected.verificationCommand && <p>Verification command: <code>{selected.verificationCommand}</code></p>}</div>}</DialogContent></Dialog>
    {message && <p role="status" className="text-sm text-muted-foreground">{message}</p>}{error && <p role="alert" className="text-sm text-destructive">{error}</p>}
  </div>;
}

"use client";

import { useCallback, useEffect, useState } from "react";
import Image from "next/image";
import { GithubLogo } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

type Credential = { service: string; name?: string; scope: string; sandboxName?: string; repository?: string; baseUrl?: string; defaultModel?: string; authType?: string; requestsPerMinute?: number; tokensPerMinute?: number; maxConcurrent?: number; updatedAt: string };

export function CredentialsConsole() {
  const [items, setItems] = useState<Credential[]>([]);
  const [service, setService] = useState("openai");
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const [defaultModel, setDefaultModel] = useState("");
  const [authType, setAuthType] = useState("");
  const [requestsPerMinute, setRequestsPerMinute] = useState("");
  const [tokensPerMinute, setTokensPerMinute] = useState("");
  const [maxConcurrent, setMaxConcurrent] = useState("");
  const [repository, setRepository] = useState("");
  const [sandbox, setSandbox] = useState("");
  const [gitSandbox, setGitSandbox] = useState("");
  const [gitValue, setGitValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [providerOpen, setProviderOpen] = useState(false);
  const [gitOpen, setGitOpen] = useState(false);

  const refresh = useCallback(async () => {
    const response = await fetch("/api/gateway/credentials", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load credentials (${response.status})`);
    const data = await response.json() as { items?: Credential[] };
    setItems(data.items ?? []);
  }, []);

  useEffect(() => {
    let current = true;
    fetch("/api/gateway/credentials", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load credentials (${response.status})`);
      return response.json() as Promise<{ items?: Credential[] }>;
    }).then((data) => { if (current) setItems(data.items ?? []); }).catch((cause: unknown) => { if (current) setError(cause instanceof Error ? cause.message : "Could not load credentials"); });
    return () => { current = false; };
  }, []);

  async function saveProvider(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); setBusy(true); setError(""); setMessage("");
    try {
      const query = sandbox.trim() ? `?sandbox=${encodeURIComponent(sandbox.trim())}` : "";
      const response = await fetch(`/api/gateway/credentials/${encodeURIComponent(service.trim())}${query}`, { method: "PUT", headers: { "content-type": "application/json" }, body: JSON.stringify({ ...(name.trim() ? { name: name.trim() } : {}), value, ...(baseUrl ? { baseUrl } : {}), ...(defaultModel ? { defaultModel } : {}), ...(authType ? { authType } : {}), ...(requestsPerMinute ? { requestsPerMinute: Number(requestsPerMinute) } : {}), ...(tokensPerMinute ? { tokensPerMinute: Number(tokensPerMinute) } : {}), ...(maxConcurrent ? { maxConcurrent: Number(maxConcurrent) } : {}) }) });
      if (!response.ok) throw new Error((await response.text()) || `Save failed (${response.status})`);
      setName(""); setValue(""); setProviderOpen(false); setMessage("Provider credential saved."); await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not save credential"); }
    finally { setBusy(false); }
  }

  async function saveGit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); setBusy(true); setError(""); setMessage("");
    try {
      const query = new URLSearchParams({ repository: repository.trim() });
      if (gitSandbox.trim()) query.set("sandbox", gitSandbox.trim());
      const response = await fetch(`/api/gateway/git-credentials?${query}`, { method: "PUT", headers: { "content-type": "application/json" }, body: JSON.stringify({ value: gitValue }) });
      if (!response.ok) throw new Error((await response.text()) || `Save failed (${response.status})`);
      setGitValue(""); setRepository(""); setGitSandbox(""); setGitOpen(false); setMessage("Git credential saved."); await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not save Git credential"); }
    finally { setBusy(false); }
  }

  async function remove(item: Credential) {
    setBusy(true); setError(""); setMessage("");
    try {
      const isGit = Boolean(item.repository);
      const query = new URLSearchParams(isGit ? { repository: item.repository! } : {});
      if (!isGit && item.name) query.set("name", item.name);
      if (item.sandboxName) query.set("sandbox", item.sandboxName);
      const suffix = query.size ? `?${query}` : "";
      const path = isGit ? "/api/gateway/git-credentials" : `/api/gateway/credentials/${encodeURIComponent(item.service)}`;
      const response = await fetch(`${path}${suffix}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || `Remove failed (${response.status})`);
      setMessage("Credential removed."); await refresh();
    } catch (cause) { setError(cause instanceof Error ? cause.message : "Could not remove credential"); }
    finally { setBusy(false); }
  }

  return <div className="grid gap-6">
    <Dialog open={providerOpen} onOpenChange={setProviderOpen}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:max-w-2xl"><DialogHeader><DialogTitle>Provider credentials</DialogTitle><DialogDescription>Add a named model provider credential. The secret is never returned by the API.</DialogDescription></DialogHeader><form className="flex min-h-0 flex-1 flex-col" onSubmit={saveProvider}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <Field><FieldLabel htmlFor="provider-service">Provider service</FieldLabel><Select value={service} onValueChange={(next) => { if (next) setService(next); }}><SelectTrigger id="provider-service" className="w-full"><SelectValue>{service === "anthropic" ? <><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</> : <><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>OpenAI</>}</SelectValue></SelectTrigger><SelectContent><SelectGroup><SelectItem value="openai"><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>OpenAI</SelectItem><SelectItem value="anthropic"><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</SelectItem></SelectGroup></SelectContent></Select></Field>
      <Field><FieldLabel htmlFor="provider-name">Credential name</FieldLabel><Input id="provider-name" value={name} onChange={(event) => setName(event.target.value)} maxLength={63} placeholder="xai"/></Field>
      <Field><FieldLabel htmlFor="provider-value">Credential value</FieldLabel><Input id="provider-value" type="password" autoComplete="new-password" value={value} onChange={(event) => setValue(event.target.value)} required/></Field>
      <div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="provider-base-url">Base URL (optional)</FieldLabel><Input id="provider-base-url" type="url" value={baseUrl} onChange={(event) => setBaseUrl(event.target.value)}/></Field>
      <Field><FieldLabel htmlFor="provider-model">Default model (optional)</FieldLabel><Input id="provider-model" value={defaultModel} onChange={(event) => setDefaultModel(event.target.value)}/></Field>
      <Field><FieldLabel htmlFor="provider-auth-type">Authentication type (optional)</FieldLabel><Input id="provider-auth-type" value={authType} onChange={(event) => setAuthType(event.target.value)} placeholder="For compatible providers"/></Field></div>
      <div className="grid gap-4 sm:grid-cols-3">{[["provider-rpm", "Requests / min", requestsPerMinute, setRequestsPerMinute], ["provider-tpm", "Tokens / min", tokensPerMinute, setTokensPerMinute], ["provider-concurrent", "Concurrent jobs", maxConcurrent, setMaxConcurrent]].map(([id, label, value, setValue] ) => <Field key={String(id)}><FieldLabel htmlFor={String(id)}>{String(label)}</FieldLabel><Input id={String(id)} type="number" min="1" value={String(value)} onChange={(event) => (setValue as (value: string) => void)(event.target.value)}/></Field>)}</div>
      <Field><FieldLabel htmlFor="credential-sandbox">Sandbox scope (optional)</FieldLabel><Input id="credential-sandbox" value={sandbox} onChange={(event) => setSandbox(event.target.value)} placeholder="Leave empty for account scope"/><FieldDescription>Some providers support a per-sandbox credential scope.</FieldDescription></Field>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setProviderOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Saving…" : "Save provider credential"}</Button></DialogFooter></form></DialogContent></Dialog>
    <Dialog open={gitOpen} onOpenChange={setGitOpen}><DialogContent className="sm:max-w-lg"><DialogHeader><DialogTitle>Git repository credentials</DialogTitle><DialogDescription>Store a token for a Git repository URL, optionally scoped to one sandbox.</DialogDescription></DialogHeader><form onSubmit={saveGit}><FieldGroup>
      <Field><FieldLabel htmlFor="git-repository">Repository URL</FieldLabel><Input id="git-repository" type="url" value={repository} onChange={(event) => setRepository(event.target.value)} placeholder="https://github.com/owner/repository" required/></Field>
      <Field><FieldLabel htmlFor="git-value">Git credential</FieldLabel><Input id="git-value" type="password" autoComplete="new-password" value={gitValue} onChange={(event) => setGitValue(event.target.value)} required/></Field>
      <Field><FieldLabel htmlFor="git-sandbox">Sandbox scope (optional)</FieldLabel><Input id="git-sandbox" value={gitSandbox} onChange={(event) => setGitSandbox(event.target.value)} placeholder="Leave empty for account scope"/></Field>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      <DialogFooter><Button type="button" variant="outline" onClick={() => setGitOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Saving…" : "Save Git credential"}</Button></DialogFooter>
    </FieldGroup></form></DialogContent></Dialog>
    <Card><CardHeader className="flex flex-col items-start justify-between gap-3 sm:flex-row sm:items-center"><div><CardTitle>Configured credentials</CardTitle><CardDescription>Credential metadata only. Secret values are not shown.</CardDescription></div><div className="flex w-full flex-col gap-2 sm:w-auto sm:flex-row"><Button className="w-full sm:w-auto" variant="outline" onClick={() => setGitOpen(true)}>Add Git credential</Button><Button className="w-full sm:w-auto" onClick={() => setProviderOpen(true)}>Add provider credential</Button></div></CardHeader><CardContent>{items.length ? <div className="overflow-x-auto"><Table className="min-w-[760px]"><TableHeader><TableRow><TableHead>Service</TableHead><TableHead>Name</TableHead><TableHead>Scope</TableHead><TableHead>Repository, model, or endpoint</TableHead><TableHead>Updated</TableHead><TableHead className="text-right">Action</TableHead></TableRow></TableHeader><TableBody>{items.map((item) => <TableRow key={`${item.service}:${item.name === undefined ? "legacy" : `named:${item.name}`}:${item.scope}:${item.sandboxName ?? ""}:${item.repository ?? ""}`}><TableCell><span className="inline-flex items-center gap-1.5">{item.service === "openai" ? <Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/> : item.service === "anthropic" ? <Image src="/claude.svg" alt="" width={16} height={16} unoptimized/> : item.service === "github" ? <GithubLogo aria-hidden="true"/> : null}{item.service === "openai" ? "OpenAI" : item.service === "anthropic" ? "Anthropic" : item.service === "github" ? "GitHub" : item.service}</span></TableCell><TableCell>{item.name || (item.repository ? "-" : "Default")}</TableCell><TableCell>{item.scope}{item.sandboxName ? ` · ${item.sandboxName}` : ""}</TableCell><TableCell className="max-w-72 text-muted-foreground"><span className="block truncate">{item.repository ?? item.defaultModel ?? "-"}</span>{item.baseUrl && <span className="block truncate text-xs">{item.baseUrl}</span>}</TableCell><TableCell>{new Date(item.updatedAt).toLocaleString()}</TableCell><TableCell className="text-right"><Button size="sm" variant="outline" disabled={busy} onClick={() => void remove(item)}>Remove</Button></TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No credentials configured</EmptyTitle><EmptyDescription>Provider keys and repository credentials will appear here as metadata.</EmptyDescription></EmptyHeader></Empty>}</CardContent></Card>
    {message && <p role="status" className="text-sm text-muted-foreground">{message}</p>}{error && <p role="alert" className="text-sm text-destructive">{error}</p>}
  </div>;
}

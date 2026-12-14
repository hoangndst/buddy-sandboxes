"use client";

import { ControlSkeleton, TableSkeleton } from "@/components/loading-content";
import { useCallback, useEffect, useState } from "react";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import Image from "next/image";
import { GithubMark } from "@/components/icons/github-mark";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";

type Credential = { id: string; service: string; name?: string; scope: string; sandboxName?: string; repository?: string; baseUrl?: string; defaultModel?: string; authType?: string; requestsPerMinute?: number; tokensPerMinute?: number; maxConcurrent?: number; updatedAt: string };
type Sandbox = { name: string };
type CredentialErrors = Partial<Record<"name" | "value" | "baseUrl" | "defaultModel" | "requestsPerMinute" | "tokensPerMinute" | "maxConcurrent" | "sandbox" | "repository" | "gitValue", string>>;

const MAX_CREDENTIAL_BYTES = 8192;
const ACCOUNT_SCOPE = "__account__";
const BLOCKED_HOST_SUFFIXES = [".cluster.local", ".svc", ".internal", ".local", ".onion", ".test", ".example", ".invalid"];

function utf8Length(value: string) {
  return new TextEncoder().encode(value).length;
}

function validateSecret(value: string, git = false) {
  if (!value) return "Enter a credential value.";
  if (utf8Length(value) > MAX_CREDENTIAL_BYTES) return "Use 8,192 bytes or fewer.";
  if (/\p{Cc}/u.test(value)) return "Control characters are not allowed.";
  if (value.trim() !== value) return "Remove leading or trailing whitespace.";
  if (git && /\p{White_Space}/u.test(value)) return "Whitespace is not allowed in a Git credential.";
  return "";
}

function validateBaseUrl(value: string) {
  const raw = value.trim();
  if (!raw) return "";
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return "Enter a valid absolute URL.";
  }

  const hostname = url.hostname.toLowerCase().replace(/^\[|\]$/g, "");
  const isIPv4 = /^(?:\d{1,3}\.){3}\d{1,3}$/.test(hostname);
  const isIPv6 = hostname.includes(":");
  const isIP = isIPv4 || isIPv6;
  const isLoopback = hostname === "localhost" || /^127\./.test(hostname) || hostname === "::1";
  const localHttp = url.protocol === "http:" && (hostname === "localhost" || hostname === "127.0.0.1");

  if (url.protocol !== "https:" && !localHttp) return "Use HTTPS. HTTP is allowed only for localhost or 127.0.0.1.";
  if (!hostname) return "The URL must include a host.";
  if (isIP && !isLoopback) return "Use a hostname instead of a public IP address.";
  if (url.port && url.port !== "443" && !isLoopback) return "Use the standard HTTPS port 443.";
  if (BLOCKED_HOST_SUFFIXES.some((suffix) => hostname.endsWith(suffix))) return "This hostname cannot be used as a provider endpoint.";
  if (!isIP && hostname !== "localhost" && (!hostname.includes(".") || hostname.endsWith(".") || hostname.length > 253 || hostname.split(".").some((label) => label.length > 63 || !/^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(label)))) {
    return "Use a fully qualified hostname.";
  }
  return "";
}

function validateModel(value: string) {
  const model = value.trim();
  if (!model) return "";
  if (model.length > 128 || !/^[a-zA-Z0-9_.:/-]+$/.test(model) || model.startsWith("-") || model.startsWith("/") || model.endsWith("/") || model.includes("..")) {
    return "Use up to 128 letters, numbers, _, -, ., :, or /. Do not start with - or /, end with /, or include ..";
  }
  return "";
}

function validateRepository(value: string) {
  const raw = value;
  if (!raw) return "Enter a GitHub repository URL.";
  if (raw.trim() !== raw) return "Remove leading or trailing whitespace.";
  const prefix = "https://github.com/";
  if (!raw.startsWith(prefix)) return "Use https://github.com/owner/repository.";
  const path = raw.slice(prefix.length);
  const parts = path.split("/");
  if (parts.length !== 2 || parts.some((part) => !part || part === "." || part === "..") || /[%\\\x00-\x20\x7f?#]/.test(path)) {
    return "Enter exactly one owner and repository path, without query or fragment.";
  }
  try {
    const url = new URL(raw);
    if (url.host !== "github.com" || url.username || url.password || url.port || url.search || url.hash || url.pathname.includes("//") || url.pathname.endsWith("/")) {
      return "Use a canonical HTTPS GitHub repository URL without credentials, port, query, or fragment.";
    }
  } catch {
    return "Enter a valid GitHub repository URL.";
  }
  return "";
}

function validateLimit(value: string) {
  if (!value) return "";
  if (!/^\d+$/.test(value)) return "Enter a whole number greater than or equal to 0.";
  if (!Number.isSafeInteger(Number(value))) return "Enter a smaller whole number.";
  return "";
}

export function CredentialsConsole({ canManageNamespace = false }: { canManageNamespace?: boolean }) {
  const [items, setItems] = useState<Credential[] | null>();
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
  const [providerScope, setProviderScope] = useState("user");
  const [gitScope, setGitScope] = useState("user");
  const [gitSandbox, setGitSandbox] = useState("");
  const [gitValue, setGitValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [providerOpen, setProviderOpen] = useState(false);
  const [gitOpen, setGitOpen] = useState(false);
  const [editing, setEditing] = useState<Credential | null>(null);
  const [editName, setEditName] = useState("");
  const [editValue, setEditValue] = useState("");
  const [editBaseUrl, setEditBaseUrl] = useState("");
  const [editDefaultModel, setEditDefaultModel] = useState("");
  const [editAuthType, setEditAuthType] = useState("");
  const [editRpm, setEditRpm] = useState("");
  const [editTpm, setEditTpm] = useState("");
  const [editMaxConcurrent, setEditMaxConcurrent] = useState("");
  const [editErrors, setEditErrors] = useState<CredentialErrors>({});
  const [providerErrors, setProviderErrors] = useState<CredentialErrors>({});
  const [gitErrors, setGitErrors] = useState<CredentialErrors>({});
  const [sandboxes, setSandboxes] = useState<Sandbox[]>([]);
  const [sandboxLoading, setSandboxLoading] = useState(true);
  const [sandboxLoadError, setSandboxLoadError] = useState(false);

  const refresh = useCallback(async () => {
    const response = await gatewayClientFetch("/api/gateway/credentials", { cache: "no-store" });
    if (!response.ok) throw new Error(await readGatewayError(response));
    const data = await response.json() as { items?: Credential[] };
    setItems(data.items ?? []);
  }, []);

  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/credentials", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ items?: Credential[] }>;
    }).then((data) => { if (current) setItems(data.items ?? []); }).catch((cause: unknown) => { if (!current) return; setItems(null); toast.add({ title: "Could not load credentials", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    return () => { current = false; };
  }, []);

  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/sandboxes", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error("Could not load sandboxes");
      return response.json() as Promise<{ items?: Sandbox[] }>;
    }).then((data) => {
      if (current) setSandboxes(data.items ?? []);
    }).catch(() => {
      if (current) setSandboxLoadError(true);
    }).finally(() => {
      if (current) setSandboxLoading(false);
    });
    return () => { current = false; };
  }, []);

  function clearProviderError(key: keyof CredentialErrors) {
    setProviderErrors((current) => {
      if (!current[key]) return current;
      const next = { ...current };
      delete next[key];
      return next;
    });
  }

  function clearGitError(key: keyof CredentialErrors) {
    setGitErrors((current) => {
      if (!current[key]) return current;
      const next = { ...current };
      delete next[key];
      return next;
    });
  }

  function clearEditError(key: keyof CredentialErrors) {
    setEditErrors((current) => {
      if (!current[key]) return current;
      const next = { ...current };
      delete next[key];
      return next;
    });
  }

  function openEdit(item: Credential) {
    setEditing(item);
    setEditName(item.name ?? "");
    setEditValue("");
    setEditBaseUrl(item.baseUrl ?? "");
    setEditDefaultModel(item.defaultModel ?? "");
    setEditAuthType(item.authType ?? "");
    setEditRpm(item.requestsPerMinute ? String(item.requestsPerMinute) : "");
    setEditTpm(item.tokensPerMinute ? String(item.tokensPerMinute) : "");
    setEditMaxConcurrent(item.maxConcurrent ? String(item.maxConcurrent) : "");
    setEditErrors({});
  }

  async function updateProvider(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!editing) return;
    const trimmedName = editName.trim();
    const nextErrors: CredentialErrors = {};
    if (!trimmedName) {
      nextErrors.name = "Enter a credential name.";
    } else if (trimmedName.length > 63 || !/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/.test(trimmedName) || trimmedName.includes("..")) {
      nextErrors.name = "Use up to 63 letters, numbers, ., _, or -. Begin with a letter or number and avoid ..";
    }
    if (editValue) {
      const valueError = validateSecret(editValue);
      if (valueError) nextErrors.value = valueError;
    }
    if (editing.service === "openai") {
      const baseUrlError = validateBaseUrl(editBaseUrl);
      if (baseUrlError) nextErrors.baseUrl = baseUrlError;
      const modelError = validateModel(editDefaultModel);
      if (modelError) nextErrors.defaultModel = modelError;
    }
    const rpmError = validateLimit(editRpm);
    const tpmError = validateLimit(editTpm);
    const concurrentError = validateLimit(editMaxConcurrent);
    if (rpmError) nextErrors.requestsPerMinute = rpmError;
    if (tpmError) nextErrors.tokensPerMinute = tpmError;
    if (concurrentError) nextErrors.maxConcurrent = concurrentError;
    setEditErrors(nextErrors);
    if (Object.keys(nextErrors).length) return;

    setBusy(true);
    try {
      const payload: Record<string, unknown> = {
        name: trimmedName,
        authType: editAuthType.trim(),
        requestsPerMinute: editRpm ? Number(editRpm) : 0,
        tokensPerMinute: editTpm ? Number(editTpm) : 0,
        maxConcurrent: editMaxConcurrent ? Number(editMaxConcurrent) : 0,
      };
      if (editValue) payload.value = editValue;
      if (editing.service === "openai") {
        payload.baseUrl = editBaseUrl.trim();
        payload.defaultModel = editDefaultModel.trim();
      }
      const response = await gatewayClientFetch(`/api/gateway/credentials?id=${encodeURIComponent(editing.id)}`, {
        method: "PATCH",
        headers: { "content-type": "application/json" },
        body: JSON.stringify(payload),
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      setEditing(null);
      setEditValue("");
      setEditErrors({});
      await refresh();
      toast.add({ title: "Provider credential updated", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not update credential", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setBusy(false);
    }
  }

  async function saveProvider(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const nextErrors: CredentialErrors = {};
    if (!name) {
      nextErrors.name = "Enter a credential name.";
    } else if (name.trim() !== name || name.length > 63 || !/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/.test(name) || name.includes("..")) {
      nextErrors.name = "Use up to 63 letters, numbers, ., _, or -. Begin with a letter or number and avoid ..";
    }
    const valueError = validateSecret(value);
    if (valueError) nextErrors.value = valueError;
    if (service === "openai") {
      const baseUrlError = validateBaseUrl(baseUrl);
      if (baseUrlError) nextErrors.baseUrl = baseUrlError;
      const modelError = validateModel(defaultModel);
      if (modelError) nextErrors.defaultModel = modelError;
    }
    const rpmError = validateLimit(requestsPerMinute);
    const tpmError = validateLimit(tokensPerMinute);
    const concurrentError = validateLimit(maxConcurrent);
    if (rpmError) nextErrors.requestsPerMinute = rpmError;
    if (tpmError) nextErrors.tokensPerMinute = tpmError;
    if (concurrentError) nextErrors.maxConcurrent = concurrentError;
    if (sandbox && !sandboxes.some((item) => item.name === sandbox)) nextErrors.sandbox = "Choose a sandbox in your namespace.";
    setProviderErrors(nextErrors);
    if (Object.keys(nextErrors).length) return;

    setBusy(true);
    try {
      const query = new URLSearchParams();
      if (providerScope === "namespace") query.set("scope", "namespace");
      else if (sandbox.trim()) query.set("sandbox", sandbox.trim());
      const suffix = query.size ? `?${query}` : "";
      const response = await fetch(`/api/gateway/credentials/${encodeURIComponent(service)}${suffix}`, { method: "PUT", headers: { "content-type": "application/json" }, body: JSON.stringify({ name, value, ...(service === "openai" && baseUrl.trim() ? { baseUrl: baseUrl.trim() } : {}), ...(service === "openai" && defaultModel.trim() ? { defaultModel: defaultModel.trim() } : {}), ...(authType.trim() ? { authType: authType.trim() } : {}), ...(requestsPerMinute ? { requestsPerMinute: Number(requestsPerMinute) } : {}), ...(tokensPerMinute ? { tokensPerMinute: Number(tokensPerMinute) } : {}), ...(maxConcurrent ? { maxConcurrent: Number(maxConcurrent) } : {}) }) });
      if (!response.ok) throw new Error((await response.text()) || `Save failed (${response.status})`);
      setName(""); setValue(""); setBaseUrl(""); setDefaultModel(""); setAuthType(""); setRequestsPerMinute(""); setTokensPerMinute(""); setMaxConcurrent(""); setSandbox(""); setProviderErrors({}); setProviderOpen(false); await refresh(); toast.add({ title: "Provider credential saved", type: "success" });
    } catch (cause) { toast.add({ title: "Could not save credential", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  async function saveGit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const nextErrors: CredentialErrors = {};
    const repositoryError = validateRepository(repository);
    const valueError = validateSecret(gitValue, true);
    if (repositoryError) nextErrors.repository = repositoryError;
    if (valueError) nextErrors.gitValue = valueError;
    if (gitSandbox && !sandboxes.some((item) => item.name === gitSandbox)) nextErrors.sandbox = "Choose a sandbox in your namespace.";
    setGitErrors(nextErrors);
    if (Object.keys(nextErrors).length) return;

    setBusy(true);
    try {
      const query = new URLSearchParams({ repository: repository.trim() });
      if (gitScope === "namespace") query.set("scope", "namespace");
      else if (gitSandbox.trim()) query.set("sandbox", gitSandbox.trim());
      const response = await fetch(`/api/gateway/git-credentials?${query}`, { method: "PUT", headers: { "content-type": "application/json" }, body: JSON.stringify({ value: gitValue }) });
      if (!response.ok) throw new Error((await response.text()) || `Save failed (${response.status})`);
      setGitValue(""); setRepository(""); setGitSandbox(""); setGitErrors({}); setGitOpen(false); await refresh(); toast.add({ title: "Git credential saved", type: "success" });
    } catch (cause) { toast.add({ title: "Could not save Git credential", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  async function remove(item: Credential) {
    setBusy(true);
    try {
      const isGit = Boolean(item.repository);
      const query = new URLSearchParams(isGit ? { repository: item.repository! } : { id: item.id });
      if (isGit && item.scope === "namespace") query.set("scope", "namespace");
      else if (isGit && item.sandboxName) query.set("sandbox", item.sandboxName);
      const suffix = query.size ? `?${query}` : "";
      const path = isGit ? "/api/gateway/git-credentials" : "/api/gateway/credentials";
      const response = await fetch(`${path}${suffix}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || `Remove failed (${response.status})`);
      await refresh(); toast.add({ title: "Credential removed", type: "success" });
    } catch (cause) { toast.add({ title: "Could not remove credential", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  return <div className="grid gap-6">
    <Dialog open={providerOpen} onOpenChange={(open) => { setProviderOpen(open); if (!open) setProviderErrors({}); }}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:max-w-2xl"><DialogHeader><DialogTitle>Provider credentials</DialogTitle><DialogDescription>Add a named model provider credential. The secret is never returned by the API.</DialogDescription></DialogHeader><form noValidate className="flex min-h-0 flex-1 flex-col" onSubmit={saveProvider}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <Field><FieldLabel htmlFor="provider-service">Provider service</FieldLabel><Select value={service} onValueChange={(next) => { if (next) setService(next); }}><SelectTrigger id="provider-service" className="w-full"><SelectValue>{service === "anthropic" ? <><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</> : <><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>OpenAI</>}</SelectValue></SelectTrigger><SelectContent><SelectGroup><SelectItem value="openai"><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>OpenAI</SelectItem><SelectItem value="anthropic"><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</SelectItem></SelectGroup></SelectContent></Select></Field>
      <Field data-invalid={Boolean(providerErrors.name)}><FieldLabel htmlFor="provider-name">Credential name</FieldLabel><Input id="provider-name" value={name} onChange={(event) => { setName(event.target.value); clearProviderError("name"); }} maxLength={63} placeholder="openai-primary" required aria-invalid={Boolean(providerErrors.name)}/>{providerErrors.name && <FieldDescription className="text-destructive">{providerErrors.name}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(providerErrors.value)}><FieldLabel htmlFor="provider-value">Credential value</FieldLabel><Input id="provider-value" type="password" autoComplete="new-password" value={value} onChange={(event) => { setValue(event.target.value); clearProviderError("value"); }} required aria-invalid={Boolean(providerErrors.value)}/>{providerErrors.value && <FieldDescription className="text-destructive">{providerErrors.value}</FieldDescription>}</Field>
      {service === "openai" && <div className="grid gap-4 sm:grid-cols-2"><Field data-invalid={Boolean(providerErrors.baseUrl)}><FieldLabel htmlFor="provider-base-url">Base URL (optional)</FieldLabel><Input id="provider-base-url" type="text" inputMode="url" value={baseUrl} onChange={(event) => { setBaseUrl(event.target.value); clearProviderError("baseUrl"); }} aria-invalid={Boolean(providerErrors.baseUrl)}/>{providerErrors.baseUrl && <FieldDescription className="text-destructive">{providerErrors.baseUrl}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(providerErrors.defaultModel)}><FieldLabel htmlFor="provider-model">Default model (optional)</FieldLabel><Input id="provider-model" value={defaultModel} onChange={(event) => { setDefaultModel(event.target.value); clearProviderError("defaultModel"); }} aria-invalid={Boolean(providerErrors.defaultModel)}/>{providerErrors.defaultModel && <FieldDescription className="text-destructive">{providerErrors.defaultModel}</FieldDescription>}</Field></div>}
      <Field><FieldLabel htmlFor="provider-auth-type">Authentication type (optional)</FieldLabel><Input id="provider-auth-type" value={authType} onChange={(event) => setAuthType(event.target.value)} placeholder="For compatible providers"/></Field>
      <div className="grid gap-4 sm:grid-cols-3">{[["provider-rpm", "Requests / min", requestsPerMinute, setRequestsPerMinute, "requestsPerMinute"], ["provider-tpm", "Tokens / min", tokensPerMinute, setTokensPerMinute, "tokensPerMinute"], ["provider-concurrent", "Concurrent jobs", maxConcurrent, setMaxConcurrent, "maxConcurrent"]].map(([id, label, fieldValue, setFieldValue, errorKey]) => { const key = String(errorKey) as "requestsPerMinute" | "tokensPerMinute" | "maxConcurrent"; return <Field key={String(id)} data-invalid={Boolean(providerErrors[key])}><FieldLabel htmlFor={String(id)}>{String(label)}</FieldLabel><Input id={String(id)} type="number" min="0" step="1" value={String(fieldValue)} onChange={(event) => { (setFieldValue as (value: string) => void)(event.target.value); clearProviderError(key); }} aria-invalid={Boolean(providerErrors[key])}/>{providerErrors[key] && <FieldDescription className="text-destructive">{providerErrors[key]}</FieldDescription>}</Field>; })}</div>
      {canManageNamespace && <Field><FieldLabel htmlFor="provider-scope">Credential scope</FieldLabel><Select items={{ user: "Account", namespace: "Namespace" }} value={providerScope} onValueChange={(next) => { if (next) { setProviderScope(next); setSandbox(""); } }}><SelectTrigger id="provider-scope" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="user">Account</SelectItem><SelectItem value="namespace">Namespace</SelectItem></SelectGroup></SelectContent></Select><FieldDescription>Namespace credentials can be assigned to namespace-owned agents.</FieldDescription></Field>}
      {providerScope === "user" && <Field data-invalid={Boolean(providerErrors.sandbox)}><FieldLabel htmlFor="credential-sandbox">Sandbox scope (optional)</FieldLabel>{sandboxLoading ? <ControlSkeleton label="Loading sandboxes" /> : <><Select value={sandbox || ACCOUNT_SCOPE} onValueChange={(next) => { if (next) { setSandbox(next === ACCOUNT_SCOPE ? "" : next); clearProviderError("sandbox"); } }}><SelectTrigger id="credential-sandbox" className="w-full" aria-invalid={Boolean(providerErrors.sandbox)}><SelectValue>{sandbox || "Account scope"}</SelectValue></SelectTrigger><SelectContent><SelectGroup><SelectItem value={ACCOUNT_SCOPE}>Account scope</SelectItem>{sandboxes.map((item) => <SelectItem key={item.name} value={item.name}>{item.name}</SelectItem>)}</SelectGroup></SelectContent></Select></>}{sandboxLoadError ? <FieldDescription>Could not load sandboxes. Only account scope is available.</FieldDescription> : <FieldDescription>Limit this credential to one sandbox, or use account scope.</FieldDescription>}{providerErrors.sandbox && <FieldDescription>{providerErrors.sandbox}</FieldDescription>}</Field>}
      </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setProviderOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Saving…" : "Save provider credential"}</Button></DialogFooter></form></DialogContent></Dialog>
    <Dialog open={gitOpen} onOpenChange={(open) => { setGitOpen(open); if (!open) setGitErrors({}); }}><DialogContent className="sm:max-w-lg"><DialogHeader><DialogTitle>Git repository credentials</DialogTitle><DialogDescription>Store a token for a Git repository URL, optionally scoped to one sandbox.</DialogDescription></DialogHeader><form noValidate onSubmit={saveGit}><FieldGroup>
      <Field data-invalid={Boolean(gitErrors.repository)}><FieldLabel htmlFor="git-repository">Repository URL</FieldLabel><Input id="git-repository" type="text" inputMode="url" value={repository} onChange={(event) => { setRepository(event.target.value); clearGitError("repository"); }} placeholder="https://github.com/owner/repository" required aria-invalid={Boolean(gitErrors.repository)}/>{gitErrors.repository && <FieldDescription className="text-destructive">{gitErrors.repository}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(gitErrors.gitValue)}><FieldLabel htmlFor="git-value">Git credential</FieldLabel><Input id="git-value" type="password" autoComplete="new-password" value={gitValue} onChange={(event) => { setGitValue(event.target.value); clearGitError("gitValue"); }} required aria-invalid={Boolean(gitErrors.gitValue)}/>{gitErrors.gitValue && <FieldDescription className="text-destructive">{gitErrors.gitValue}</FieldDescription>}</Field>
      {canManageNamespace && <Field><FieldLabel htmlFor="git-scope">Credential scope</FieldLabel><Select items={{ user: "Account", namespace: "Namespace" }} value={gitScope} onValueChange={(next) => { if (next) { setGitScope(next); setGitSandbox(""); } }}><SelectTrigger id="git-scope" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="user">Account</SelectItem><SelectItem value="namespace">Namespace</SelectItem></SelectGroup></SelectContent></Select></Field>}
      {gitScope === "user" && <Field data-invalid={Boolean(gitErrors.sandbox)}><FieldLabel htmlFor="git-sandbox">Sandbox scope (optional)</FieldLabel>{sandboxLoading ? <ControlSkeleton label="Loading sandboxes" /> : <><Select value={gitSandbox || ACCOUNT_SCOPE} onValueChange={(next) => { if (next) { setGitSandbox(next === ACCOUNT_SCOPE ? "" : next); clearGitError("sandbox"); } }}><SelectTrigger id="git-sandbox" className="w-full" aria-invalid={Boolean(gitErrors.sandbox)}><SelectValue>{gitSandbox || "Account scope"}</SelectValue></SelectTrigger><SelectContent><SelectGroup><SelectItem value={ACCOUNT_SCOPE}>Account scope</SelectItem>{sandboxes.map((item) => <SelectItem key={item.name} value={item.name}>{item.name}</SelectItem>)}</SelectGroup></SelectContent></Select></>}{sandboxLoadError ? <FieldDescription>Could not load sandboxes. Only account scope is available.</FieldDescription> : <FieldDescription>Limit this credential to one sandbox, or use account scope.</FieldDescription>}{gitErrors.sandbox && <FieldDescription>{gitErrors.sandbox}</FieldDescription>}</Field>}
      <DialogFooter><Button type="button" variant="outline" onClick={() => setGitOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Saving…" : "Save Git credential"}</Button></DialogFooter>
    </FieldGroup></form></DialogContent></Dialog>
    <Dialog open={Boolean(editing)} onOpenChange={(open) => { if (!open) { setEditing(null); setEditValue(""); setEditErrors({}); } }}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:max-w-2xl"><DialogHeader><DialogTitle>Edit provider credential</DialogTitle><DialogDescription>Update credential metadata or rotate the secret key while preserving existing bindings.</DialogDescription></DialogHeader>{editing && <form noValidate className="flex min-h-0 flex-1 flex-col" onSubmit={updateProvider}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <Field><FieldLabel>Provider service</FieldLabel><div className="flex h-9 items-center gap-2 rounded-md border bg-muted/40 px-3 text-sm">{editing.service === "anthropic" ? <><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</> : <><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>OpenAI</>}</div></Field>
      <Field data-invalid={Boolean(editErrors.name)}><FieldLabel htmlFor="edit-provider-name">Credential name</FieldLabel><Input id="edit-provider-name" value={editName} onChange={(event) => { setEditName(event.target.value); clearEditError("name"); }} maxLength={63} required aria-invalid={Boolean(editErrors.name)}/>{editErrors.name && <FieldDescription className="text-destructive">{editErrors.name}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(editErrors.value)}><FieldLabel htmlFor="edit-provider-value">Rotate secret key (optional)</FieldLabel><Input id="edit-provider-value" type="password" autoComplete="new-password" value={editValue} onChange={(event) => { setEditValue(event.target.value); clearEditError("value"); }} placeholder="Leave blank to keep the current key" aria-invalid={Boolean(editErrors.value)}/>{editErrors.value && <FieldDescription className="text-destructive">{editErrors.value}</FieldDescription>}</Field>
      {editing.service === "openai" && <div className="grid gap-4 sm:grid-cols-2"><Field data-invalid={Boolean(editErrors.baseUrl)}><FieldLabel htmlFor="edit-provider-base-url">Base URL (optional)</FieldLabel><Input id="edit-provider-base-url" type="text" inputMode="url" value={editBaseUrl} onChange={(event) => { setEditBaseUrl(event.target.value); clearEditError("baseUrl"); }} placeholder="Leave blank to clear" aria-invalid={Boolean(editErrors.baseUrl)}/>{editErrors.baseUrl && <FieldDescription className="text-destructive">{editErrors.baseUrl}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(editErrors.defaultModel)}><FieldLabel htmlFor="edit-provider-model">Default model (optional)</FieldLabel><Input id="edit-provider-model" value={editDefaultModel} onChange={(event) => { setEditDefaultModel(event.target.value); clearEditError("defaultModel"); }} placeholder="Leave blank to clear" aria-invalid={Boolean(editErrors.defaultModel)}/>{editErrors.defaultModel && <FieldDescription className="text-destructive">{editErrors.defaultModel}</FieldDescription>}</Field></div>}
      <Field><FieldLabel htmlFor="edit-provider-auth-type">Authentication type (optional)</FieldLabel><Input id="edit-provider-auth-type" value={editAuthType} onChange={(event) => setEditAuthType(event.target.value)} placeholder="Leave blank to clear"/></Field>
      <div className="grid gap-4 sm:grid-cols-3">{[["edit-provider-rpm", "Requests / min", editRpm, setEditRpm, "requestsPerMinute"], ["edit-provider-tpm", "Tokens / min", editTpm, setEditTpm, "tokensPerMinute"], ["edit-provider-concurrent", "Concurrent jobs", editMaxConcurrent, setEditMaxConcurrent, "maxConcurrent"]].map(([id, label, fieldValue, setFieldValue, errorKey]) => { const key = String(errorKey) as "requestsPerMinute" | "tokensPerMinute" | "maxConcurrent"; return <Field key={String(id)} data-invalid={Boolean(editErrors[key])}><FieldLabel htmlFor={String(id)}>{String(label)}</FieldLabel><Input id={String(id)} type="number" min="0" step="1" value={String(fieldValue)} onChange={(event) => { (setFieldValue as (value: string) => void)(event.target.value); clearEditError(key); }} placeholder="0" aria-invalid={Boolean(editErrors[key])}/>{editErrors[key] && <FieldDescription className="text-destructive">{editErrors[key]}</FieldDescription>}</Field>; })}</div>
    </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setEditing(null)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Saving…" : "Save changes"}</Button></DialogFooter></form>}</DialogContent></Dialog>
    <Card><CardHeader className="flex flex-col items-start justify-between gap-3 sm:flex-row sm:items-center"><div><CardTitle>Configured credentials</CardTitle><CardDescription>Credential metadata only. Secret values are not shown.</CardDescription></div><div className="flex w-full flex-col gap-2 sm:w-auto sm:flex-row"><Button className="w-full sm:w-auto" variant="outline" onClick={() => setGitOpen(true)}>Add Git credential</Button><Button className="w-full sm:w-auto" onClick={() => setProviderOpen(true)}>Add provider credential</Button></div></CardHeader><CardContent>{items === undefined ? <TableSkeleton label="Loading credentials" /> : items === null ? <Button variant="outline" onClick={() => window.location.reload()}>Retry loading credentials</Button> : items.length ? <div className="overflow-x-auto"><Table className="min-w-[760px]"><TableHeader><TableRow><TableHead>Service</TableHead><TableHead>Name</TableHead><TableHead>Scope</TableHead><TableHead>Repository, model, or endpoint</TableHead><TableHead>Updated</TableHead><TableHead className="text-right">Action</TableHead></TableRow></TableHeader><TableBody>{items.map((item) => <TableRow key={item.id}><TableCell><span className="inline-flex items-center gap-1.5">{item.service === "openai" ? <Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/> : item.service === "anthropic" ? <Image src="/claude.svg" alt="" width={16} height={16} unoptimized/> : item.service === "github" ? <GithubMark className="size-4 shrink-0" aria-hidden="true"/> : null}{item.service === "openai" ? "OpenAI" : item.service === "anthropic" ? "Anthropic" : item.service === "github" ? "GitHub" : item.service}</span></TableCell><TableCell>{item.name ?? "-"}</TableCell><TableCell>{item.scope}{item.sandboxName ? ` · ${item.sandboxName}` : ""}</TableCell><TableCell className="max-w-72 text-muted-foreground"><span className="block truncate">{item.repository ?? item.defaultModel ?? "-"}</span>{item.baseUrl && <span className="block truncate text-xs">{item.baseUrl}</span>}</TableCell><TableCell>{new Date(item.updatedAt).toLocaleString()}</TableCell><TableCell className="text-right"><div className="inline-flex items-center justify-end gap-2">{!item.repository && (item.scope !== "namespace" || canManageNamespace) && <Button size="sm" variant="outline" disabled={busy} onClick={() => openEdit(item)}>Edit</Button>}<Button size="sm" variant="outline" disabled={busy} onClick={() => void remove(item)}>Remove</Button></div></TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No credentials configured</EmptyTitle><EmptyDescription>Provider keys and repository credentials will appear here as metadata.</EmptyDescription></EmptyHeader></Empty>}</CardContent></Card>
  </div>;
}

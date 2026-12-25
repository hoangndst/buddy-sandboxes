"use client";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";


import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { useCallback, useEffect, useMemo, useState } from "react";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { attributionLabel, type Attribution } from "@/lib/credential-label";
import { formatApiModeLabel, type DiscoveredCapabilities } from "@/lib/api-mode-compat";
import Image from "next/image";
import { DotsThreeIcon, EyeIcon, EyeSlashIcon, MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";
import { GithubMark } from "@/components/icons/github-mark";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Separator } from "@/components/ui/separator";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { formatRelativeTime } from "@/lib/relative-time";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { CopyButton } from "@/components/copy-button";

type Credential = Attribution & { id: string; service: string; name?: string; scope: string; repository?: string; baseUrl?: string; defaultModel?: string; authType?: string; apiMode?: string; discoveredCapabilities?: DiscoveredCapabilities; requestsPerMinute?: number; tokensPerMinute?: number; maxConcurrent?: number; lastUsedAt?: string | null; expiresAt?: string | null; updatedAt: string };
type CredentialErrors = Partial<Record<"name" | "value" | "baseUrl" | "defaultModel" | "requestsPerMinute" | "tokensPerMinute" | "maxConcurrent" | "repository" | "gitValue", string>>;
type ProviderConnectionResult = { connection: string; authentication: string; chatCompletions: string; responsesApi: string };

const MAX_CREDENTIAL_BYTES = 8192;
const BLOCKED_HOST_SUFFIXES = [".cluster.local", ".svc", ".internal", ".local", ".onion", ".test", ".example", ".invalid"];

function isCustomOpenAIBaseURL(baseUrl?: string): boolean {
  if (!baseUrl?.trim()) return false;
  try {
    return new URL(baseUrl.trim()).hostname.toLowerCase() !== "api.openai.com";
  } catch {
    return true;
  }
}

function credentialTypeLabel(item: Credential): string {
  if (item.service === "openai") return isCustomOpenAIBaseURL(item.baseUrl) ? "OpenAI-compatible" : "OpenAI";
  if (item.service === "anthropic") return "Anthropic";
  if (item.service === "github") return "GitHub";
  return item.service;
}

// expiryBadge flags credentials that have expired or will expire within two weeks.
function expiryBadge(expiresAt: string) {
  const time = Date.parse(expiresAt);
  if (!Number.isFinite(time)) return null;
  const remainingDays = Math.ceil((time - Date.now()) / (24 * 60 * 60 * 1000));
  if (remainingDays <= 0) return <Badge variant="destructive">Expired</Badge>;
  if (remainingDays <= 14) return <Badge variant="outline">{`In ${remainingDays}d`}</Badge>;
  return null;
}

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

function providerStatusLabel(status: string) {
  switch (status) {
    case "accepted": return "Accepted";
    case "rejected": return "Rejected";
    case "reachable": return "Reachable";
    case "unreachable": return "Unreachable";
    case "supported": return "Supported";
    case "unsupported": return "Unsupported";
    default: return "Unknown";
  }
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
  const [agentUsage, setAgentUsage] = useState<Record<string, number>>({});
  const [kind, setKind] = useState<"provider" | "git">("provider");
  const [service, setService] = useState("openai");
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const [defaultModel, setDefaultModel] = useState("");
  const [authType, setAuthType] = useState("");
  const [apiMode, setApiMode] = useState("auto");
  const [requestsPerMinute, setRequestsPerMinute] = useState("");
  const [tokensPerMinute, setTokensPerMinute] = useState("");
  const [maxConcurrent, setMaxConcurrent] = useState("");
  const [repository, setRepository] = useState("");
  const [gitValue, setGitValue] = useState("");
  const [target, setTarget] = useState<Credential | null>(null);
  const [busy, setBusy] = useState(false);
  const [providerOpen, setProviderOpen] = useState(false);
  const [gitOpen, setGitOpen] = useState(false);
  const [editing, setEditing] = useState<Credential | null>(null);
  const [editName, setEditName] = useState("");
  const [editValue, setEditValue] = useState("");
  const [editBaseUrl, setEditBaseUrl] = useState("");
  const [editDefaultModel, setEditDefaultModel] = useState("");
  const [editAuthType, setEditAuthType] = useState("");
  const [editApiMode, setEditApiMode] = useState("auto");
  const [editRpm, setEditRpm] = useState("");
  const [editTpm, setEditTpm] = useState("");
  const [editMaxConcurrent, setEditMaxConcurrent] = useState("");
  const [providerTest, setProviderTest] = useState<ProviderConnectionResult | null>(null);
  const [testingProvider, setTestingProvider] = useState(false);
  const [editErrors, setEditErrors] = useState<CredentialErrors>({});
  const [providerErrors, setProviderErrors] = useState<CredentialErrors>({});
  const [gitErrors, setGitErrors] = useState<CredentialErrors>({});
  const [showProviderValue, setShowProviderValue] = useState(false);
  const [showGitValue, setShowGitValue] = useState(false);
  const [showEditValue, setShowEditValue] = useState(false);
  const [search, setSearch] = useState("");
  const [serviceFilter, setServiceFilter] = useState("all");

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

  const retryLoad = () => {
    setItems(undefined);
    void refresh().catch((cause: unknown) => {
      setItems(null);
      toast.add({ title: "Could not load credentials", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
  };

  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/agents", { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) return;
        const data = (await response.json()) as { agents?: { credentialId?: string | null }[] };
        if (!current) return;
        const counts: Record<string, number> = {};
        for (const agent of data.agents ?? []) {
          if (agent.credentialId) counts[agent.credentialId] = (counts[agent.credentialId] ?? 0) + 1;
        }
        setAgentUsage(counts);
      })
      .catch(() => {});
    return () => { current = false; };
  }, []);

  const providerCount = useMemo(() => (items ?? []).filter((item) => !item.repository).length, [items]);
  const gitCount = useMemo(() => (items ?? []).filter((item) => Boolean(item.repository)).length, [items]);

  const filteredItems = useMemo(() => {
    if (!items) return items;
    const term = search.trim().toLowerCase();
    return items.filter((item) => {
      if (kind === "git" ? !item.repository : item.repository) return false;
      if (serviceFilter !== "all" && item.service !== serviceFilter) return false;
      if (!term) return true;
      return [item.name, item.id, item.service, item.defaultModel, item.baseUrl, item.repository]
        .filter(Boolean)
        .join(" ")
        .toLowerCase()
        .includes(term);
    });
  }, [items, search, serviceFilter, kind]);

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
    setEditApiMode(item.apiMode || "auto");
    setEditRpm(item.requestsPerMinute ? String(item.requestsPerMinute) : "");
    setEditTpm(item.tokensPerMinute ? String(item.tokensPerMinute) : "");
    setEditMaxConcurrent(item.maxConcurrent ? String(item.maxConcurrent) : "");
    setEditErrors({});
    setProviderTest(null);
  }

  async function testProvider() {
    if (!editing) return;
    setTestingProvider(true);
    setProviderTest(null);
    try {
      const response = await gatewayClientFetch("/api/gateway/credentials/test-connection", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ credentialId: editing.id }),
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      setProviderTest(await response.json() as ProviderConnectionResult);
      await refresh();
    } catch (cause) {
      toast.add({ title: "Connection test failed", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setTestingProvider(false);
    }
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
        payload.baseUrl = editBaseUrl;
        payload.defaultModel = editDefaultModel.trim();
        payload.apiMode = editApiMode || "auto";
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
    setProviderErrors(nextErrors);
    if (Object.keys(nextErrors).length) return;

    setBusy(true);
    try {
      const response = await fetch(`/api/gateway/credentials/${encodeURIComponent(service)}?scope=namespace`, { method: "PUT", headers: { "content-type": "application/json" }, body: JSON.stringify({ name, value, ...(service === "openai" && baseUrl.trim() ? { baseUrl } : {}), ...(service === "openai" && defaultModel.trim() ? { defaultModel: defaultModel.trim() } : {}), ...(service === "openai" ? { apiMode: apiMode || "auto" } : {}), ...(authType.trim() ? { authType: authType.trim() } : {}), ...(requestsPerMinute ? { requestsPerMinute: Number(requestsPerMinute) } : {}), ...(tokensPerMinute ? { tokensPerMinute: Number(tokensPerMinute) } : {}), ...(maxConcurrent ? { maxConcurrent: Number(maxConcurrent) } : {}) }) });
      if (!response.ok) throw new Error((await response.text()) || `Save failed (${response.status})`);
      setName(""); setValue(""); setBaseUrl(""); setDefaultModel(""); setApiMode("auto"); setAuthType(""); setRequestsPerMinute(""); setTokensPerMinute(""); setMaxConcurrent(""); setProviderErrors({}); setProviderOpen(false); await refresh(); toast.add({ title: "Provider credential saved", type: "success" });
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
    setGitErrors(nextErrors);
    if (Object.keys(nextErrors).length) return;

    setBusy(true);
    try {
      const query = new URLSearchParams({ repository: repository.trim(), scope: "namespace" });
      const response = await fetch(`/api/gateway/git-credentials?${query}`, { method: "PUT", headers: { "content-type": "application/json" }, body: JSON.stringify({ value: gitValue }) });
      if (!response.ok) throw new Error((await response.text()) || `Save failed (${response.status})`);
      setGitValue(""); setRepository(""); setGitErrors({}); setGitOpen(false); await refresh(); toast.add({ title: "Git credential saved", type: "success" });
    } catch (cause) { toast.add({ title: "Could not save Git credential", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  async function remove(item: Credential) {
    setBusy(true);
    try {
      const isGit = Boolean(item.repository);
      const query = new URLSearchParams(isGit ? { repository: item.repository!, scope: "namespace" } : { id: item.id });
      const path = isGit ? "/api/gateway/git-credentials" : "/api/gateway/credentials";
      const response = await fetch(`${path}?${query}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || `Remove failed (${response.status})`);
      await refresh(); toast.add({ title: "Credential removed", type: "success" });
    } catch (cause) { toast.add({ title: "Could not remove credential", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  return <div className="flex min-w-0 flex-col gap-4">
    <AlertDialog open={Boolean(target)} onOpenChange={(open) => { if (!open && !busy) setTarget(null); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">Remove {target?.repository || target?.name || target?.id}?</AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">Tasks that use this credential may fail until you replace it.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={!!busy} onClick={() => { if (target) void remove(target); setTarget(null); }}>
              Remove credential
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    <Dialog open={providerOpen} onOpenChange={(open) => { setProviderOpen(open); if (!open) { setProviderErrors({}); setShowProviderValue(false); } }}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:w-[calc(100%-2rem)] sm:max-w-2xl"><DialogHeader><DialogTitle>Provider credentials</DialogTitle><DialogDescription>Stored encrypted; never shown again after saving.</DialogDescription></DialogHeader><form noValidate className="flex min-h-0 flex-1 flex-col" onSubmit={saveProvider}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <Field><FieldLabel htmlFor="provider-service">API type</FieldLabel><Select value={service} onValueChange={(next) => { if (next) setService(next); }}><SelectTrigger id="provider-service" className="w-full"><SelectValue>{service === "anthropic" ? <><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</> : <><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>OpenAI-compatible</>}</SelectValue></SelectTrigger><SelectContent><SelectGroup><SelectItem value="openai"><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>OpenAI-compatible</SelectItem><SelectItem value="anthropic"><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</SelectItem></SelectGroup></SelectContent></Select></Field>
      <Field data-invalid={Boolean(providerErrors.name)}><FieldLabel htmlFor="provider-name">Credential name *</FieldLabel><Input id="provider-name" value={name} onChange={(event) => { setName(event.target.value); clearProviderError("name"); }} maxLength={63} placeholder="openai-primary" required aria-invalid={Boolean(providerErrors.name)}/>{providerErrors.name && <FieldDescription className="text-destructive">{providerErrors.name}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(providerErrors.value)}><FieldLabel htmlFor="provider-value">API key *</FieldLabel><div className="relative"><Input id="provider-value" className="pr-9" type={showProviderValue ? "text" : "password"} autoComplete="new-password" value={value} onChange={(event) => { setValue(event.target.value); clearProviderError("value"); }} required aria-invalid={Boolean(providerErrors.value)}/><Button type="button" variant="ghost" size="icon-xs" className="absolute right-1.5 top-1/2 -translate-y-1/2 text-muted-foreground" aria-label={showProviderValue ? "Hide API key" : "Show API key"} onClick={() => setShowProviderValue((v) => !v)}>{showProviderValue ? <EyeSlashIcon className="size-3.5" /> : <EyeIcon className="size-3.5" />}</Button></div><FieldDescription className={providerErrors.value ? "text-destructive" : undefined}>{providerErrors.value || "Stored encrypted; never shown again."}</FieldDescription></Field>
      {service === "openai" && <div className="grid gap-4 sm:grid-cols-2"><Field data-invalid={Boolean(providerErrors.baseUrl)}><FieldLabel htmlFor="provider-base-url">Base URL (optional)</FieldLabel><Input id="provider-base-url" type="text" inputMode="url" value={baseUrl} onChange={(event) => { setBaseUrl(event.target.value); clearProviderError("baseUrl"); }} placeholder="https://api.openai.com/v1" aria-invalid={Boolean(providerErrors.baseUrl)}/>{providerErrors.baseUrl && <FieldDescription className="text-destructive">{providerErrors.baseUrl}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(providerErrors.defaultModel)}><FieldLabel htmlFor="provider-model">Default model (optional)</FieldLabel><Input id="provider-model" value={defaultModel} onChange={(event) => { setDefaultModel(event.target.value); clearProviderError("defaultModel"); }} aria-invalid={Boolean(providerErrors.defaultModel)}/>{providerErrors.defaultModel && <FieldDescription className="text-destructive">{providerErrors.defaultModel}</FieldDescription>}</Field></div>}
      {service === "openai" && <Field><FieldLabel htmlFor="provider-api-mode">API mode</FieldLabel><Select items={{ auto: "Auto (recommended)", responses: "Responses API", chat_completions: "Chat Completions" }} value={apiMode} onValueChange={(next) => { if (next) setApiMode(next); }}><SelectTrigger id="provider-api-mode" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="auto">Auto (recommended)</SelectItem><SelectItem value="responses">Responses API</SelectItem><SelectItem value="chat_completions">Chat Completions</SelectItem></SelectGroup></SelectContent></Select><FieldDescription>Auto discovers endpoint support in the background and selects the best mode per runtime.</FieldDescription></Field>}
      <Field><FieldLabel htmlFor="provider-auth-type">Authentication type (optional)</FieldLabel><Input id="provider-auth-type" value={authType} onChange={(event) => setAuthType(event.target.value)} placeholder="For compatible providers"/></Field>
      <div className="grid gap-4 sm:grid-cols-3">{[["provider-rpm", "Requests / min", requestsPerMinute, setRequestsPerMinute, "requestsPerMinute"], ["provider-tpm", "Tokens / min", tokensPerMinute, setTokensPerMinute, "tokensPerMinute"], ["provider-concurrent", "Concurrent jobs", maxConcurrent, setMaxConcurrent, "maxConcurrent"]].map(([id, label, fieldValue, setFieldValue, errorKey]) => { const key = String(errorKey) as "requestsPerMinute" | "tokensPerMinute" | "maxConcurrent"; return <Field key={String(id)} data-invalid={Boolean(providerErrors[key])}><FieldLabel htmlFor={String(id)}>{String(label)}</FieldLabel><Input id={String(id)} type="number" min="0" step="1" value={String(fieldValue)} onChange={(event) => { (setFieldValue as (value: string) => void)(event.target.value); clearProviderError(key); }} aria-invalid={Boolean(providerErrors[key])}/>{providerErrors[key] && <FieldDescription className="text-destructive">{providerErrors[key]}</FieldDescription>}</Field>; })}</div>
      </FieldGroup></div><Separator /><DialogFooter className="pt-4"><Button type="button" variant="outline" onClick={() => setProviderOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Saving" : "Save provider key"}</Button></DialogFooter></form></DialogContent></Dialog>
    <Dialog open={gitOpen} onOpenChange={(open) => { setGitOpen(open); if (!open) { setGitErrors({}); setShowGitValue(false); } }}><DialogContent className="max-h-[min(90dvh,40rem)] overflow-y-auto sm:max-w-lg"><DialogHeader><DialogTitle>Git token</DialogTitle><DialogDescription>Use a token with access to this repository. Stored encrypted; never shown again.</DialogDescription></DialogHeader><form noValidate onSubmit={saveGit}><FieldGroup>
      <Field data-invalid={Boolean(gitErrors.repository)}><FieldLabel htmlFor="git-repository">Repository URL *</FieldLabel><Input id="git-repository" type="text" inputMode="url" value={repository} onChange={(event) => { setRepository(event.target.value); clearGitError("repository"); }} placeholder="https://github.com/owner/repository" required aria-invalid={Boolean(gitErrors.repository)}/>{gitErrors.repository && <FieldDescription className="text-destructive">{gitErrors.repository}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(gitErrors.gitValue)}><FieldLabel htmlFor="git-value">Git credential *</FieldLabel><div className="relative"><Input id="git-value" className="pr-9" type={showGitValue ? "text" : "password"} autoComplete="new-password" value={gitValue} onChange={(event) => { setGitValue(event.target.value); clearGitError("gitValue"); }} required aria-invalid={Boolean(gitErrors.gitValue)}/><Button type="button" variant="ghost" size="icon-xs" className="absolute right-1.5 top-1/2 -translate-y-1/2 text-muted-foreground" aria-label={showGitValue ? "Hide Git credential" : "Show Git credential"} onClick={() => setShowGitValue((v) => !v)}>{showGitValue ? <EyeSlashIcon className="size-3.5" /> : <EyeIcon className="size-3.5" />}</Button></div><FieldDescription className={gitErrors.gitValue ? "text-destructive" : undefined}>{gitErrors.gitValue || "Stored encrypted; never shown again."}</FieldDescription></Field>
      <DialogFooter><Button type="button" variant="outline" onClick={() => setGitOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Saving" : "Save Git credential"}</Button></DialogFooter>
    </FieldGroup></form></DialogContent></Dialog>
    <Dialog open={Boolean(editing)} onOpenChange={(open) => { if (!open) { setEditing(null); setEditValue(""); setEditErrors({}); setShowEditValue(false); } }}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:w-[calc(100%-2rem)] sm:max-w-2xl"><DialogHeader><DialogTitle>Edit provider credential</DialogTitle><DialogDescription>Leave the key blank to keep the current one.</DialogDescription></DialogHeader>{editing && <form noValidate className="flex min-h-0 flex-1 flex-col" onSubmit={updateProvider}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      <Field><FieldLabel>API type</FieldLabel><div className="flex h-9 items-center gap-2 border bg-muted/40 px-3 text-sm">{editing.service === "anthropic" ? <><Image src="/claude.svg" alt="" width={16} height={16} unoptimized/>Anthropic</> : <><Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/>{credentialTypeLabel(editing)}</>}</div></Field>
      <Field data-invalid={Boolean(editErrors.name)}><FieldLabel htmlFor="edit-provider-name">Credential name *</FieldLabel><Input id="edit-provider-name" value={editName} onChange={(event) => { setEditName(event.target.value); clearEditError("name"); }} maxLength={63} required aria-invalid={Boolean(editErrors.name)}/>{editErrors.name && <FieldDescription className="text-destructive">{editErrors.name}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(editErrors.value)}><FieldLabel htmlFor="edit-provider-value">Rotate secret key (optional)</FieldLabel><div className="relative"><Input id="edit-provider-value" className="pr-9" type={showEditValue ? "text" : "password"} autoComplete="new-password" value={editValue} onChange={(event) => { setEditValue(event.target.value); clearEditError("value"); }} placeholder="Leave blank to keep the current key" aria-invalid={Boolean(editErrors.value)}/><Button type="button" variant="ghost" size="icon-xs" className="absolute right-1.5 top-1/2 -translate-y-1/2 text-muted-foreground" aria-label={showEditValue ? "Hide secret key" : "Show secret key"} onClick={() => setShowEditValue((v) => !v)}>{showEditValue ? <EyeSlashIcon className="size-3.5" /> : <EyeIcon className="size-3.5" />}</Button></div>{editErrors.value && <FieldDescription className="text-destructive">{editErrors.value}</FieldDescription>}</Field>
      {editing.service === "openai" && <div className="grid gap-4 sm:grid-cols-2"><Field data-invalid={Boolean(editErrors.baseUrl)}><FieldLabel htmlFor="edit-provider-base-url">Base URL (optional)</FieldLabel><Input id="edit-provider-base-url" type="text" inputMode="url" value={editBaseUrl} onChange={(event) => { setEditBaseUrl(event.target.value); clearEditError("baseUrl"); }} placeholder="https://api.openai.com/v1" aria-invalid={Boolean(editErrors.baseUrl)}/>{editErrors.baseUrl && <FieldDescription className="text-destructive">{editErrors.baseUrl}</FieldDescription>}</Field>
      <Field data-invalid={Boolean(editErrors.defaultModel)}><FieldLabel htmlFor="edit-provider-model">Default model (optional)</FieldLabel><Input id="edit-provider-model" value={editDefaultModel} onChange={(event) => { setEditDefaultModel(event.target.value); clearEditError("defaultModel"); }} placeholder="Leave blank to clear" aria-invalid={Boolean(editErrors.defaultModel)}/>{editErrors.defaultModel && <FieldDescription className="text-destructive">{editErrors.defaultModel}</FieldDescription>}</Field></div>}
      {editing.service === "openai" && <Field><FieldLabel htmlFor="edit-provider-api-mode">API mode</FieldLabel><Select items={{ auto: "Auto (recommended)", responses: "Responses API", chat_completions: "Chat Completions" }} value={editApiMode} onValueChange={(next) => { if (next) setEditApiMode(next); }}><SelectTrigger id="edit-provider-api-mode" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="auto">Auto (recommended)</SelectItem><SelectItem value="responses">Responses API</SelectItem><SelectItem value="chat_completions">Chat Completions</SelectItem></SelectGroup></SelectContent></Select><FieldDescription>Auto picks the best supported wire protocol for each runtime.</FieldDescription></Field>}
      {editing.service === "openai" && <div className="flex flex-wrap items-center gap-2"><Button type="button" size="sm" variant="outline" disabled={testingProvider || busy} onClick={() => void testProvider()}>{testingProvider ? "Testing…" : "Test saved connection"}</Button>{providerTest ? <><Badge variant={providerTest.connection === "reachable" ? "outline" : "destructive"}>Connection: {providerStatusLabel(providerTest.connection)}</Badge><Badge variant={providerTest.authentication === "rejected" ? "destructive" : "outline"}>Key: {providerStatusLabel(providerTest.authentication)}</Badge><Badge variant={providerTest.chatCompletions === "unsupported" ? "destructive" : "outline"}>Chat: {providerStatusLabel(providerTest.chatCompletions)}</Badge><Badge variant={providerTest.responsesApi === "unsupported" ? "destructive" : "outline"}>Responses: {providerStatusLabel(providerTest.responsesApi)}</Badge></> : editing.discoveredCapabilities && <><Badge variant={editing.discoveredCapabilities.chatCompletions === "unsupported" ? "destructive" : "outline"}>Chat: {providerStatusLabel(editing.discoveredCapabilities.chatCompletions ?? "unknown")}</Badge><Badge variant={editing.discoveredCapabilities.responsesApi === "unsupported" ? "destructive" : "outline"}>Responses: {providerStatusLabel(editing.discoveredCapabilities.responsesApi ?? "unknown")}</Badge></>}</div>}
      <Field><FieldLabel htmlFor="edit-provider-auth-type">Authentication type (optional)</FieldLabel><Input id="edit-provider-auth-type" value={editAuthType} onChange={(event) => setEditAuthType(event.target.value)} placeholder="Leave blank to clear"/></Field>
      <div className="grid gap-4 sm:grid-cols-3">{[["edit-provider-rpm", "Requests / min", editRpm, setEditRpm, "requestsPerMinute"], ["edit-provider-tpm", "Tokens / min", editTpm, setEditTpm, "tokensPerMinute"], ["edit-provider-concurrent", "Concurrent jobs", editMaxConcurrent, setEditMaxConcurrent, "maxConcurrent"]].map(([id, label, fieldValue, setFieldValue, errorKey]) => { const key = String(errorKey) as "requestsPerMinute" | "tokensPerMinute" | "maxConcurrent"; return <Field key={String(id)} data-invalid={Boolean(editErrors[key])}><FieldLabel htmlFor={String(id)}>{String(label)}</FieldLabel><Input id={String(id)} type="number" min="0" step="1" value={String(fieldValue)} onChange={(event) => { (setFieldValue as (value: string) => void)(event.target.value); clearEditError(key); }} placeholder="0" aria-invalid={Boolean(editErrors[key])}/>{editErrors[key] && <FieldDescription className="text-destructive">{editErrors[key]}</FieldDescription>}</Field>; })}</div>
    </FieldGroup></div><Separator /><DialogFooter className="pt-4"><Button type="button" variant="outline" onClick={() => setEditing(null)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Saving" : "Save changes"}</Button></DialogFooter></form>}</DialogContent></Dialog>
<Tabs value={kind} onValueChange={(next) => { if (next === "provider" || next === "git") { setKind(next); setServiceFilter("all"); } }}>
  <TabsList>
    <TabsTrigger value="provider">Provider keys <span className="ml-1.5 font-mono text-xs tabular-nums text-muted-foreground">{providerCount}</span></TabsTrigger>
    <TabsTrigger value="git">Git tokens <span className="ml-1.5 font-mono text-xs tabular-nums text-muted-foreground">{gitCount}</span></TabsTrigger>
  </TabsList>
</Tabs>
<div className="flex flex-wrap items-center justify-between gap-2">
  {items && items.length > 0 ? (
    <div className="flex min-w-0 flex-1 flex-wrap gap-2">
      <InputGroup className="w-full min-w-0 sm:max-w-xs sm:flex-1">
        <InputGroupAddon>
          <MagnifyingGlassIcon aria-hidden="true" />
        </InputGroupAddon>
        <InputGroupInput
          type="search"
          aria-label="Search credentials"
          placeholder="Search credentials"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
      </InputGroup>
      <Select
        items={kind === "git" ? { all: "All types", github: "GitHub" } : { all: "All types", openai: "OpenAI", anthropic: "Anthropic" }}
        value={serviceFilter}
        onValueChange={(next) => { if (next) setServiceFilter(next); }}
      >
        <SelectTrigger className="w-full sm:w-36" aria-label="Filter by API type">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value="all">All types</SelectItem>
            {kind === "git" ? (
              <SelectItem value="github">GitHub</SelectItem>
            ) : (
              <>
                <SelectItem value="openai">OpenAI</SelectItem>
                <SelectItem value="anthropic">Anthropic</SelectItem>
              </>
            )}
          </SelectGroup>
        </SelectContent>
      </Select>
    </div>
  ) : <div />}
  {canManageNamespace && <div className="flex w-full flex-col gap-2 sm:w-auto sm:flex-row sm:justify-end"><Button className="w-full sm:w-auto" variant="outline" onClick={() => setGitOpen(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add Git token</Button><Button className="w-full sm:w-auto" onClick={() => setProviderOpen(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add provider key</Button></div>}
</div>
{items === undefined ? <TableSkeleton label="Loading credentials" /> : items === null ? <LoadError title="Could not load credentials" message="Check your connection or retry." onRetry={retryLoad} /> : filteredItems && filteredItems.length ? <div className="min-w-0 overflow-x-auto border"><Table className="table-fixed" aria-label="Credentials"><TableHeader><TableRow><TableHead className="w-16 whitespace-nowrap sm:w-44">API type</TableHead><TableHead className="w-full min-w-0">Name</TableHead><TableHead className="hidden w-56 lg:table-cell">Details</TableHead><TableHead className="hidden w-28 xl:table-cell">Used by</TableHead><TableHead className="w-20">Expires</TableHead><TableHead className="hidden w-40 xl:table-cell">Updated</TableHead>{canManageNamespace && <TableHead className="w-12 text-right"><span className="sr-only">Actions</span></TableHead>}</TableRow></TableHeader><TableBody>{filteredItems.map((item) => <TableRow key={item.id}><TableCell className="pr-2 sm:pr-6"><span className="inline-flex items-center gap-1.5" title={credentialTypeLabel(item)}>{item.service === "openai" ? <Image className="dark:invert" src="/openai.svg" alt="" width={16} height={16} unoptimized/> : item.service === "anthropic" ? <Image src="/claude.svg" alt="" width={16} height={16} unoptimized/> : item.service === "github" ? <GithubMark className="size-4 shrink-0" aria-hidden="true"/> : null}<span className="sr-only sm:hidden">{credentialTypeLabel(item)}</span><span className="hidden sm:inline">{credentialTypeLabel(item)}</span></span></TableCell><TableCell className="min-w-0 truncate" title={item.name ?? undefined}>{item.name ?? "-"}</TableCell><TableCell className="hidden min-w-0 whitespace-normal wrap-anywhere text-muted-foreground lg:table-cell"><span className="block">{item.repository ?? item.defaultModel ?? "-"}</span>{item.baseUrl && <span className="flex min-w-0 items-center gap-1"><span className="block truncate text-xs">{item.baseUrl}</span><CopyButton value={item.baseUrl} label="Endpoint" /></span>}{item.service === "openai" && item.discoveredCapabilities?.supportedApiModes?.length ? <span className="mt-1 flex flex-wrap gap-1">{item.discoveredCapabilities.supportedApiModes.map((mode) => <Badge key={mode} variant="outline" className="text-[10px] font-normal">{formatApiModeLabel(mode)}</Badge>)}</span> : null}</TableCell><TableCell className="hidden whitespace-nowrap xl:table-cell"><span className="block">{(agentUsage[item.id] ?? 0).toLocaleString()} {(agentUsage[item.id] ?? 0) === 1 ? "agent" : "agents"}</span>{item.lastUsedAt ? <span className="block text-xs text-muted-foreground" title={new Date(item.lastUsedAt).toLocaleString()}>Used {formatRelativeTime(item.lastUsedAt)}</span> : <span className="block text-xs text-muted-foreground">Never used</span>}</TableCell><TableCell className="whitespace-nowrap">{item.expiresAt ? <span className="inline-flex flex-wrap items-center gap-2"><span title={new Date(item.expiresAt).toLocaleString()}>{new Date(item.expiresAt).toLocaleDateString()}</span>{expiryBadge(item.expiresAt)}</span> : <span className="text-muted-foreground">Never</span>}</TableCell><TableCell className="hidden xl:table-cell"><span>{new Date(item.updatedAt).toLocaleString()}</span>{attributionLabel(item) && <span className="block text-xs text-muted-foreground">by {attributionLabel(item)}</span>}</TableCell>{canManageNamespace && <TableCell className="text-right"><DropdownMenu><DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${item.repository || item.name || item.id}`} />}><DotsThreeIcon weight="bold" /></DropdownMenuTrigger><DropdownMenuContent align="end">{!item.repository && <><DropdownMenuItem disabled={busy} onClick={() => openEdit(item)}>Edit</DropdownMenuItem><DropdownMenuSeparator /></>}<DropdownMenuItem variant="destructive" disabled={busy} onClick={() => setTarget(item)}>Remove</DropdownMenuItem></DropdownMenuContent></DropdownMenu></TableCell>}</TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>{search.trim() || serviceFilter !== "all" ? "No matching credentials" : "No credentials configured"}</EmptyTitle>{!search.trim() && serviceFilter === "all" && <EmptyDescription>Add a provider key or Git token.</EmptyDescription>}</EmptyHeader></Empty>}
  </div>;
}

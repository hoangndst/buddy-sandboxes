"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useTabState } from "@/hooks/use-query-state";
import { connectorDetailTabs, updateQuery } from "@/lib/query-state";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { LinkSimpleIcon, FolderSimpleIcon, GlobeIcon, HashIcon, PencilSimpleIcon, PlusIcon, TrashIcon } from "@phosphor-icons/react";
import { BindingDialog, targetHref, targetLabel, useBindingTargets } from "@/components/connector-bindings";
import { OAuthStatusBadge, OptionSelect } from "@/components/connector-controls";
import { ConnectorIcon } from "@/components/connector-icon";
import { SlashWrap } from "@/components/slash-wrap";
import { OAuthActions, OAuthScopes } from "@/components/connector-oauth";
import { DetailMeta } from "@/components/detail-meta";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { RelativeTime } from "@/components/local-time";
import { StatusBadge } from "@/components/status-badge";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { apiGet, apiSend, errorMessage, errorStatus } from "@/lib/api-client";
import {
  authTypeLabel,
  catalogSkills,
  connectorLabel,
  credentialDetail,
  kindLabel,
  oauthReasonMessage,
  policySummary,
  targetTypeLabel,
  upstreamError,
  type Connector,
  type ConnectorBinding,
  type ConnectorCatalogItem,
  type ConnectorCredential,
} from "@/lib/connector-types";
import { ConnectorAudit } from "../connector-audit";
import { ConnectorPolicyTab } from "./connector-policy-tab";
import { ConnectorSkillsTab, useConnectorSkills, type TemplateState } from "./connector-skills-tab";

function Rows({ rows }: { rows: [string, React.ReactNode][] }) {
  return (
    <dl className="flex flex-col gap-3 text-xs">
      {rows.map(([label, value]) => (
        <div key={label} className="flex items-start justify-between gap-3">
          <dt className="shrink-0 text-muted-foreground">{label}</dt>
          <dd className="min-w-0 break-words text-right">{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function EditConnectorDialog({ connector, credentials, onClose, onSaved }: { connector: Connector; credentials: ConnectorCredential[]; onClose: () => void; onSaved: (next: Connector) => void }) {
  const [displayName, setDisplayName] = useState(connector.displayName ?? "");
  const [description, setDescription] = useState(connector.description ?? "");
  const [upstreamUrl, setUpstreamUrl] = useState(connector.upstreamUrl);
  const [credentialId, setCredentialId] = useState(connector.credentialId);
  const [rate, setRate] = useState(connector.rateLimitRps ? String(connector.rateLimitRps) : "");
  const [busy, setBusy] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const options = credentials.filter((item) => connector.kind === "mcp" || item.authType !== "oauth2" || item.id === connector.credentialId);
  const credential = credentials.find((item) => item.id === credentialId);
  const urlError = upstreamError(upstreamUrl, credential?.authType);
  const rateLimitRps = rate.trim() ? Number(rate) : 0;
  const rateError = Number.isInteger(rateLimitRps) && rateLimitRps >= 0 ? "" : "Enter a whole number of 0 or more for the rate limit.";

  async function save(event: React.FormEvent) {
    event.preventDefault();
    setSubmitted(true);
    if (urlError || rateError) return;
    setBusy(true);
    try {
      const body: Record<string, unknown> = { displayName: displayName.trim(), description: description.trim(), rateLimitRps };
      if (upstreamUrl.trim() !== connector.upstreamUrl) body.upstreamUrl = upstreamUrl.trim();
      if (credentialId !== connector.credentialId) body.credentialId = credentialId;
      const next = await apiSend<Connector>(`connectors/${encodeURIComponent(connector.slug)}`, "PATCH", body);
      if (next) onSaved(next);
      toast.add({ title: "Connector updated", type: "success" });
      onClose();
    } catch (cause) {
      toast.add({ title: "Could not update connector", description: errorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <DialogContent className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Edit connector</DialogTitle>
        </DialogHeader>
        <form onSubmit={(event) => void save(event)} className="flex flex-col gap-4">
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="edit-name">Display name</FieldLabel>
              <Input id="edit-name" value={displayName} disabled={busy} onChange={(event) => setDisplayName(event.target.value)} />
            </Field>
            <Field>
              <FieldLabel htmlFor="edit-description">Description</FieldLabel>
              <Textarea id="edit-description" value={description} disabled={busy} onChange={(event) => setDescription(event.target.value)} />
            </Field>
            <Field data-invalid={submitted && urlError ? true : undefined}>
              <FieldLabel htmlFor="edit-url">Upstream URL</FieldLabel>
              <Input id="edit-url" className="font-mono" required value={upstreamUrl} disabled={busy} aria-invalid={submitted && urlError ? true : undefined} onChange={(event) => setUpstreamUrl(event.target.value)} />
              {submitted && urlError && <FieldError>{urlError}</FieldError>}
            </Field>
            <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_9rem]">
              <Field className="min-w-0">
                <FieldLabel htmlFor="edit-credential">Credential</FieldLabel>
                <OptionSelect id="edit-credential" value={credentialId} disabled={busy} options={options.map((item) => ({ value: item.id, label: `${item.name} (${authTypeLabel(item.authType)})` }))} onChange={setCredentialId} />
              </Field>
              <Field data-invalid={submitted && rateError ? true : undefined}>
                <FieldLabel htmlFor="edit-rate">Rate limit (req/s)</FieldLabel>
                <Input id="edit-rate" type="number" min="0" step="1" inputMode="numeric" value={rate} disabled={busy} placeholder="Default" aria-invalid={submitted && rateError ? true : undefined} onChange={(event) => setRate(event.target.value)} />
                {submitted && rateError && <FieldError>{rateError}</FieldError>}
              </Field>
            </div>
          </FieldGroup>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={busy}>{busy && <Spinner data-icon="inline-start" />}Save changes</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function ConnectorDetail({ slug, namespace, canManageNamespace }: { slug: string; namespace: string; canManageNamespace: boolean }) {
  const router = useRouter();
  const [connector, setConnector] = useState<Connector>();
  const [credentials, setCredentials] = useState<ConnectorCredential[]>([]);
  const [bindings, setBindings] = useState<ConnectorBinding[]>([]);
  const [templateState, setTemplateState] = useState<TemplateState>();
  const template = templateState?.item;
  const skills = useConnectorSkills(slug);
  const [error, setError] = useState("");
  const [tab, setTab] = useTabState(connectorDetailTabs, "policy");
  const [setup, setSetup] = useState(false);
  const [editing, setEditing] = useState(false);
  const [binding, setBinding] = useState(false);
  const [busy, setBusy] = useState(false);
  const handledQuery = useRef(false);
  // Sandbox targets are labelled by their id, so only the other kinds need a lookup.
  const targets = useBindingTargets(namespace, tab === "bindings" ? bindings.map((entry) => entry.targetType).filter((type) => type !== "sandbox") : []);
  const path = `connectors/${encodeURIComponent(slug)}`;

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [item, creds, binds] = await Promise.all([
      apiGet<Connector>(`connectors/${encodeURIComponent(slug)}`, signal),
      apiGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", signal),
      apiGet<{ bindings: ConnectorBinding[] | null }>("connector-bindings", signal),
    ]);
    if (signal?.aborted) return;
    setConnector(item);
    setCredentials(creds.credentials ?? []);
    setBindings((binds.bindings ?? []).filter((entry) => entry.connectorId === item.id));
    setError("");
  }, [slug]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => {
        if (!handledQuery.current) {
          handledQuery.current = true;
          const params = new URLSearchParams(window.location.search);
          const oauth = params.get("oauth");
          if (oauth === "connected") {
            setSetup(true);
            toast.add({ title: "OAuth connected", type: "success" });
          } else if (oauth === "error") {
            toast.add({ title: "OAuth connection failed", description: oauthReasonMessage(params.get("reason")), type: "error" });
          } else if (params.get("setup")) {
            setSetup(true);
          }
          if (oauth || params.has("setup")) {
            updateQuery({ oauth: null, reason: null, setup: null }, "replace");
          }
        }
        return refresh(controller.signal);
      })
      .catch((cause) => { if (!controller.signal.aborted) setError(errorMessage(cause)); });
    return () => controller.abort();
  }, [refresh]);

  async function refreshBindings(connectorId: string) {
    const body = await apiGet<{ bindings: ConnectorBinding[] | null }>("connector-bindings");
    setBindings((body.bindings ?? []).filter((entry) => entry.connectorId === connectorId));
  }

  const catalogSlug = connector?.catalogSlug;
  useEffect(() => {
    if (!catalogSlug) return;
    const controller = new AbortController();
    void apiGet<ConnectorCatalogItem>(`connector-catalog/${encodeURIComponent(catalogSlug)}`, controller.signal)
      .then((item) => { if (!controller.signal.aborted) setTemplateState({ item }); })
      .catch((cause) => {
        if (controller.signal.aborted) return;
        setTemplateState(errorStatus(cause) === 404 ? { missing: true } : { error: errorMessage(cause) });
      });
    return () => controller.abort();
  }, [catalogSlug]);

  if (!connector) {
    return (
      <div className="mx-auto w-full max-w-6xl">
        {error
          ? <LoadError title="Could not load connector" message={error} onRetry={() => { setError(""); void refresh().catch((cause) => setError(errorMessage(cause))); }} />
          : <TableSkeleton label="Loading connector" />}
      </div>
    );
  }

  const credential = credentials.find((item) => item.id === connector.credentialId);
  const oauth = credential?.authType === "oauth2";
  const discoveryBlocked = oauth && credential?.oauthStatus !== "connected";
  const skillsLoaded = skills.skills !== undefined && (!connector.catalogSlug || templateState !== undefined);
  const skillCount = (skills.skills?.length ?? 0) + catalogSkills(template).length;

  async function toggleEnabled(enabled: boolean) {
    setBusy(true);
    try {
      const next = await apiSend<Connector>(path, "PATCH", { enabled });
      if (next) setConnector(next);
      toast.add({ title: enabled ? "Connector enabled" : "Connector disabled", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not update connector", description: errorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  async function removeBinding(id: string) {
    setBusy(true);
    try {
      await apiSend(`connector-bindings/${encodeURIComponent(id)}`, "DELETE");
      setBindings((current) => current.filter((entry) => entry.id !== id));
      toast.add({ title: "Binding removed", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not remove binding", description: errorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  async function removeConnector() {
    setBusy(true);
    try {
      await apiSend(path, "DELETE");
      toast.add({ title: "Connector deleted", type: "success" });
      router.push("/connectors?tab=connected");
      router.refresh();
    } catch (cause) {
      toast.add({ title: "Could not delete connector", description: errorMessage(cause), type: "error" });
      setBusy(false);
    }
  }

  const connectionRows: [string, React.ReactNode][] = credential ? [
    ["Credential", <Link key="c" className="hover:underline" href="/credentials?tab=connectors">{credential.name}</Link>],
    ["Auth", authTypeLabel(credential.authType)],
    ...(credentialDetail(credential) ? [[credential.authType === "header" ? "Header" : credential.authType === "query" ? "Query parameter" : "Username", <span key="d" className="font-mono">{credentialDetail(credential)}</span>] as [string, React.ReactNode]] : []),
    ...(oauth && credential.oauthExpiresAt ? [[credential.oauthStatus === "expired" ? "Expired" : "Expires", <RelativeTime key="e" value={credential.oauthExpiresAt} />] as [string, React.ReactNode]] : []),
    ...(oauth && credential.oauthScope?.trim() ? [["Scope", <OAuthScopes key="s" scope={credential.oauthScope} />] as [string, React.ReactNode]] : []),
    ["Last used", credential.lastUsedAt ? <RelativeTime key="u" value={credential.lastUsedAt} /> : "Never"],
  ] : [["Credential", <span key="c" className="font-mono">{connector.credentialId || "-"}</span>]];

  const detailRows: [string, React.ReactNode][] = [
    ["Template", connector.catalogSlug ? <span key="cat" className="font-mono">{connector.catalogSlug}</span> : "Custom"],
    ["Policy", policySummary(connector.kind, connector)],
    ["Rate limit", connector.rateLimitRps ? <span key="r" className="font-mono">{connector.rateLimitRps} req/s</span> : "Default"],
  ];

  return (
    <article className="mx-auto flex w-full min-w-0 max-w-6xl flex-col gap-6">
      <header className="flex flex-wrap items-end justify-between gap-4">
        <div className="flex min-w-0 flex-1 basis-80 flex-col gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <ConnectorIcon iconKey={connector.iconKey} iconUrl={connector.iconUrl} size="sm" />
            <span className="text-sm text-muted-foreground">{kindLabel(connector.kind)}</span>
            <StatusBadge status={connector.enabled ? "enabled" : "disabled"} />
            {oauth && credential && <OAuthStatusBadge status={credential.oauthStatus} prefix />}
          </div>
          <h1 className="wrap-anywhere text-2xl font-medium tracking-tight">{connectorLabel(connector)}</h1>
          {connector.description && <p className="max-w-2xl wrap-anywhere text-sm text-muted-foreground">{connector.description}</p>}
          <DetailMeta
            items={[
              { icon: HashIcon, label: "Slug", value: connector.slug, valueClassName: "wrap-anywhere" },
              { icon: FolderSimpleIcon, label: "Namespace", value: connector.namespace },
              { icon: GlobeIcon, label: "Upstream", value: <SlashWrap value={connector.upstreamUrl} />, valueClassName: "break-words" },
            ]}
          />
        </div>
        {canManageNamespace && (
          <div className="flex flex-wrap gap-2">
            {oauth && credential && <OAuthActions connector={connector} credential={credential} template={template} onChanged={() => refresh()} />}
            <Button onClick={() => setEditing(true)}><PencilSimpleIcon data-icon="inline-start" aria-hidden="true" />Edit</Button>
          </div>
        )}
      </header>

      <div className="grid min-w-0 gap-6 xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start">
        <section className="flex min-w-0 flex-col gap-6" aria-label="Connector configuration">
          <Tabs value={tab} onValueChange={setTab}>
            <TabsList variant="page">
              <TabsTrigger className="flex-none shrink-0" value="policy">Policy</TabsTrigger>
              <TabsTrigger className="flex-none shrink-0" value="bindings">
                Bindings <span className="font-mono tabular-nums text-muted-foreground">{bindings.length}</span>
              </TabsTrigger>
              <TabsTrigger className="flex-none shrink-0" value="skills">
                Skills {skillsLoaded && <span className="font-mono tabular-nums text-muted-foreground">{skillCount}</span>}
              </TabsTrigger>
              <TabsTrigger className="flex-none shrink-0" value="audit">Audit log</TabsTrigger>
            </TabsList>
            <TabsContent value="policy" className="pt-5" keepMounted>
              <ConnectorPolicyTab connector={connector} template={template} canManage={canManageNamespace} autoDiscover={setup} discoveryBlocked={discoveryBlocked} onSaved={setConnector} />
            </TabsContent>
            <TabsContent value="bindings" className="flex flex-col gap-4 pt-5">
              {bindings.length === 0 ? (
                <Empty className="border">
                  <EmptyHeader><EmptyMedia variant="icon"><LinkSimpleIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No bindings</EmptyTitle></EmptyHeader>
                  {canManageNamespace && (
                    <EmptyContent><Button variant="outline" onClick={() => setBinding(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add binding</Button></EmptyContent>
                  )}
                </Empty>
              ) : (
                <>
                  {canManageNamespace && (
                    <Button variant="outline" size="sm" className="self-end" onClick={() => setBinding(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add binding</Button>
                  )}
                  <div className="@container min-w-0 overflow-x-auto rounded-lg border">
                    <Table className="table-fixed" aria-label="Connector bindings">
                      <TableHeader>
                        <TableRow>
                          <TableHead className="w-full min-w-0">Target</TableHead>
                          <TableHead className="hidden w-24 @md:table-cell">Type</TableHead>
                          <TableHead className="hidden w-32 @md:table-cell">Access</TableHead>
                          {canManageNamespace && <TableHead className="w-14"><span className="sr-only">Actions</span></TableHead>}
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {bindings.map((entry) => {
                          const href = targetHref(entry.targetType, entry.targetId);
                          const label = targetLabel(targets, entry);
                          const access = policySummary(connector.kind, entry);
                          return (
                            <TableRow key={entry.id}>
                              <TableCell className="min-w-0 whitespace-normal">
                                {href ? <Link prefetch={false} className="block truncate font-medium hover:underline" href={href} title={entry.targetId}>{label}</Link> : <span className="block truncate font-medium" title={entry.targetId}>{label}</span>}
                                <span className="flex gap-3 text-muted-foreground @md:hidden"><span>{targetTypeLabel(entry.targetType)}</span><span className="truncate">{access}</span></span>
                              </TableCell>
                              <TableCell className="hidden @md:table-cell">{targetTypeLabel(entry.targetType)}</TableCell>
                              <TableCell className="hidden truncate text-muted-foreground @md:table-cell">{access}</TableCell>
                              {canManageNamespace && (
                                <TableCell className="text-right">
                                  <Button variant="ghost" size="icon-sm" aria-label={`Remove binding for ${label}`} disabled={busy} onClick={() => void removeBinding(entry.id)}>
                                    <TrashIcon aria-hidden="true" />
                                  </Button>
                                </TableCell>
                              )}
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                  </div>
                </>
              )}
            </TabsContent>
            <TabsContent value="skills" className="pt-5">
              <ConnectorSkillsTab connector={connector} template={templateState} skills={skills.skills} error={skills.error} onRetry={skills.retry} />
            </TabsContent>
            <TabsContent value="audit" className="pt-5" retain>
              <ConnectorAudit fixedSlug={connector.slug} active={tab === "audit"} />
            </TabsContent>
          </Tabs>
        </section>

        <aside className="flex min-w-0 flex-col gap-4 xl:sticky xl:top-18" aria-label="Connector details">
          <Card>
            <CardHeader><CardTitle>Details</CardTitle></CardHeader>
            <CardContent className="flex flex-col gap-4">
              {canManageNamespace && (
                <>
                  <Field orientation="horizontal">
                    <FieldLabel htmlFor="connector-detail-enabled">Enabled</FieldLabel>
                    <Switch id="connector-detail-enabled" checked={connector.enabled} disabled={busy} onCheckedChange={(next) => void toggleEnabled(next)} />
                  </Field>
                  <Separator />
                </>
              )}
              <Rows rows={connectionRows} />
              <Separator />
              <Rows rows={detailRows} />
              <Separator />
              <Rows rows={[
                ["Created", <RelativeTime key="c" value={connector.createdAt} />],
                ["Updated", <RelativeTime key="u" value={connector.updatedAt} />],
              ]} />
            </CardContent>
            {canManageNamespace && (
              <CardFooter>
                <AlertDialog>
                  <AlertDialogTrigger render={<Button variant="destructive" className="w-full" disabled={busy} />}>
                    <TrashIcon data-icon="inline-start" aria-hidden="true" />
                    Delete connector
                  </AlertDialogTrigger>
                  <AlertDialogContent>
                    <AlertDialogHeader>
                      <AlertDialogTitle className="max-w-full wrap-anywhere">Delete {connectorLabel(connector)}?</AlertDialogTitle>
                      <AlertDialogDescription>Its bindings are removed. The credential is kept.</AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel>Cancel</AlertDialogCancel>
                      <AlertDialogAction variant="destructive" onClick={() => void removeConnector()}>Delete connector</AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
              </CardFooter>
            )}
          </Card>
        </aside>
      </div>

      {editing && <EditConnectorDialog connector={connector} credentials={credentials} onClose={() => setEditing(false)} onSaved={setConnector} />}
      {binding && (
        <BindingDialog open onOpenChange={setBinding} connectors={[connector]} fixedConnector={connector} targets={targets} namespace={namespace} existing={bindings} onCreated={() => refreshBindings(connector.id)} />
      )}
    </article>
  );
}

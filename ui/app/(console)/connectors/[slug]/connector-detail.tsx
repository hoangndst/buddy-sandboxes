"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { FolderSimpleIcon, GlobeIcon, HashIcon, PencilSimpleIcon, PlusIcon, TrashIcon, XIcon } from "@phosphor-icons/react";
import { BindingDialog, targetHref, targetLabel, useBindingTargets } from "@/components/connector-bindings";
import { OAuthStatusBadge, OptionSelect } from "@/components/connector-controls";
import { ConnectorIcon } from "@/components/connector-icon";
import { OAuthActions } from "@/components/connector-oauth";
import { DetailMeta } from "@/components/detail-meta";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { RelativeTime } from "@/components/local-time";
import { StatusBadge } from "@/components/status-badge";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { connectorGet, connectorSend, errorMessage } from "@/lib/connector-client";
import {
  allowCount,
  authTypeLabel,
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

type Banner = { tone: "default" | "destructive"; title: string; description: string };

function Rows({ rows }: { rows: [string, React.ReactNode][] }) {
  return (
    <dl className="flex flex-col gap-3 text-xs">
      {rows.map(([label, value]) => (
        <div key={label} className="flex items-start justify-between gap-3">
          <dt className="shrink-0 text-muted-foreground">{label}</dt>
          <dd className="min-w-0 wrap-anywhere text-right">{value}</dd>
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
  const [error, setError] = useState("");
  const options = credentials.filter((item) => connector.kind === "mcp" || item.authType !== "oauth2" || item.id === connector.credentialId);
  const credential = credentials.find((item) => item.id === credentialId);

  async function save(event: React.FormEvent) {
    event.preventDefault();
    const urlError = upstreamError(upstreamUrl, credential?.authType);
    const rateLimitRps = rate.trim() ? Number(rate) : 0;
    if (urlError) return setError(urlError);
    if (!Number.isInteger(rateLimitRps) || rateLimitRps < 0) return setError("Enter a whole number of 0 or more for the rate limit.");
    setBusy(true);
    setError("");
    try {
      const body: Record<string, unknown> = { displayName: displayName.trim(), description: description.trim(), rateLimitRps };
      if (upstreamUrl.trim() !== connector.upstreamUrl) body.upstreamUrl = upstreamUrl.trim();
      if (credentialId !== connector.credentialId) body.credentialId = credentialId;
      const next = await connectorSend<Connector>(`connectors/${encodeURIComponent(connector.slug)}`, "PATCH", body);
      if (next) onSaved(next);
      toast.add({ title: "Connector updated", type: "success" });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Edit connector</DialogTitle>
          <DialogDescription>Changes apply to new requests through this connector.</DialogDescription>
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
            <Field>
              <FieldLabel htmlFor="edit-url">Upstream URL</FieldLabel>
              <Input id="edit-url" className="font-mono" required value={upstreamUrl} disabled={busy} onChange={(event) => setUpstreamUrl(event.target.value)} />
            </Field>
            <Field>
              <FieldLabel htmlFor="edit-credential">Credential</FieldLabel>
              <OptionSelect id="edit-credential" value={credentialId} disabled={busy} options={options.map((item) => ({ value: item.id, label: `${item.name} (${authTypeLabel(item.authType)})` }))} onChange={setCredentialId} />
            </Field>
            <Field>
              <FieldLabel htmlFor="edit-rate">Rate limit</FieldLabel>
              <Input id="edit-rate" type="number" min="0" step="1" value={rate} disabled={busy} placeholder="Default" onChange={(event) => setRate(event.target.value)} />
              <FieldDescription>Requests per second. Leave blank for the gateway default.</FieldDescription>
            </Field>
            {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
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
  const [template, setTemplate] = useState<ConnectorCatalogItem>();
  const [error, setError] = useState("");
  const [tab, setTab] = useState("policy");
  const [banner, setBanner] = useState<Banner>();
  const [setup, setSetup] = useState(false);
  const [editing, setEditing] = useState(false);
  const [binding, setBinding] = useState(false);
  const [busy, setBusy] = useState(false);
  const handledQuery = useRef(false);
  const targets = useBindingTargets(namespace, Boolean(connector));
  const path = `connectors/${encodeURIComponent(slug)}`;

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [item, creds, binds] = await Promise.all([
      connectorGet<Connector>(`connectors/${encodeURIComponent(slug)}`, signal),
      connectorGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", signal),
      connectorGet<{ bindings: ConnectorBinding[] | null }>("connector-bindings", signal),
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
            setBanner({ tone: "default", title: "OAuth connected", description: "Choose the tools this connector may call, then bind the agents that should use it." });
            setSetup(true);
            toast.add({ title: "OAuth connected", type: "success" });
          } else if (oauth === "error") {
            const description = oauthReasonMessage(params.get("reason"));
            setBanner({ tone: "destructive", title: "OAuth connection failed", description });
            toast.add({ title: "OAuth connection failed", description, type: "error" });
          } else if (params.get("setup")) {
            setSetup(true);
          }
          if (oauth || params.has("setup")) {
            params.delete("oauth");
            params.delete("reason");
            params.delete("setup");
            const query = params.toString();
            window.history.replaceState(window.history.state, "", `${window.location.pathname}${query ? `?${query}` : ""}`);
          }
        }
        return refresh(controller.signal);
      })
      .catch((cause) => { if (!controller.signal.aborted) setError(errorMessage(cause)); });
    return () => controller.abort();
  }, [refresh]);

  const catalogSlug = connector?.catalogSlug;
  useEffect(() => {
    if (!catalogSlug) return;
    const controller = new AbortController();
    void connectorGet<ConnectorCatalogItem>(`connector-catalog/${encodeURIComponent(catalogSlug)}`, controller.signal)
      .then((item) => { if (!controller.signal.aborted) setTemplate(item); })
      .catch(() => undefined);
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
  const hasPolicy = allowCount(connector.kind, connector) > 0;
  const discoveryBlocked = oauth && credential?.oauthStatus !== "connected" ? "Connect OAuth before discovering tools." : undefined;

  async function toggleEnabled(enabled: boolean) {
    setBusy(true);
    try {
      const next = await connectorSend<Connector>(path, "PATCH", { enabled });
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
      await connectorSend(`connector-bindings/${encodeURIComponent(id)}`, "DELETE");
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
      await connectorSend(path, "DELETE");
      toast.add({ title: "Connector deleted", type: "success" });
      router.push("/connectors");
      router.refresh();
    } catch (cause) {
      toast.add({ title: "Could not delete connector", description: errorMessage(cause), type: "error" });
      setBusy(false);
    }
  }

  const connectionRows: [string, React.ReactNode][] = credential ? [
    ["Credential", credential.name],
    ["Auth type", authTypeLabel(credential.authType)],
    ...(credentialDetail(credential) ? [[credential.authType === "header" ? "Header" : credential.authType === "query" ? "Query parameter" : "Username", <span key="d" className="font-mono">{credentialDetail(credential)}</span>] as [string, React.ReactNode]] : []),
    ...(oauth ? [
      ["Token expires", credential.oauthExpiresAt ? <RelativeTime key="e" value={credential.oauthExpiresAt} /> : "-"] as [string, React.ReactNode],
      ["Scope", <span key="s" className="font-mono">{credential.oauthScope || "-"}</span>] as [string, React.ReactNode],
    ] : []),
    ["Last used", credential.lastUsedAt ? <RelativeTime key="u" value={credential.lastUsedAt} /> : "Never"],
  ] : [["Credential", <span key="c" className="font-mono">{connector.credentialId || "-"}</span>]];

  const detailRows: [string, React.ReactNode][] = [
    ["Kind", kindLabel(connector.kind)],
    ["Catalog", connector.catalogSlug ? <span key="cat" className="font-mono">{connector.catalogSlug}</span> : "Custom"],
    ["Policy", policySummary(connector.kind, connector)],
    ["Bindings", <span key="b" className="font-mono tabular-nums">{bindings.length}</span>],
    ["Rate limit", connector.rateLimitRps ? <span key="r" className="font-mono">{connector.rateLimitRps} rps</span> : "Default"],
  ];

  return (
    <article className="mx-auto flex w-full max-w-6xl flex-col gap-6">
      <header className="flex flex-wrap items-end justify-between gap-4">
        <div className="flex min-w-0 flex-col gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <ConnectorIcon iconKey={connector.iconKey} iconUrl={connector.iconUrl} size="sm" />
            <Badge variant="outline">{kindLabel(connector.kind)}</Badge>
            <StatusBadge status={connector.enabled ? "enabled" : "disabled"} />
          </div>
          <h1 className="wrap-anywhere text-3xl font-medium tracking-tight">{connectorLabel(connector)}</h1>
          {connector.description && <p className="max-w-2xl text-sm text-muted-foreground">{connector.description}</p>}
          <DetailMeta
            items={[
              { icon: HashIcon, label: "Slug", value: connector.slug, valueClassName: "wrap-anywhere" },
              { icon: FolderSimpleIcon, label: "Namespace", value: connector.namespace },
              { icon: GlobeIcon, label: "Upstream", value: connector.upstreamUrl, valueClassName: "wrap-anywhere" },
            ]}
          />
        </div>
        {canManageNamespace && (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setEditing(true)}><PencilSimpleIcon data-icon="inline-start" aria-hidden="true" />Edit</Button>
          </div>
        )}
      </header>
      <Separator />

      {banner && (
        <Alert variant={banner.tone}>
          <AlertTitle>{banner.title}</AlertTitle>
          <AlertDescription>{banner.description}</AlertDescription>
          <AlertAction>
            <Button variant="ghost" size="icon-xs" aria-label="Dismiss" onClick={() => setBanner(undefined)}><XIcon aria-hidden="true" /></Button>
          </AlertAction>
        </Alert>
      )}
      {!canManageNamespace && (
        <Alert><AlertDescription>You have read-only access. A namespace owner or admin can change this connector.</AlertDescription></Alert>
      )}

      <div className="grid min-w-0 gap-6 xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start">
        <section className="flex min-w-0 flex-col gap-6" aria-label="Connector configuration">
          <Card>
            <CardHeader>
              <CardTitle>Connection</CardTitle>
              {oauth && credential && <CardAction><OAuthStatusBadge status={credential.oauthStatus} /></CardAction>}
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <dl className="grid gap-3 text-xs sm:grid-cols-2">
                {connectionRows.map(([label, value]) => (
                  <div key={label} className="flex min-w-0 flex-col gap-0.5">
                    <dt className="text-muted-foreground">{label}</dt>
                    <dd className="min-w-0 wrap-anywhere">{value}</dd>
                  </div>
                ))}
              </dl>
              {oauth && canManageNamespace && !connector.enabled && <p className="text-muted-foreground">Enable this connector to start OAuth.</p>}
            </CardContent>
            {canManageNamespace && (
              <CardFooter className="flex-wrap gap-2">
                {oauth && credential && <OAuthActions connector={connector} credential={credential} onChanged={() => refresh()} size="sm" />}
                <Button variant="ghost" size="sm" nativeButton={false} render={<Link href="/credentials?tab=connectors" />}>Manage credentials</Button>
              </CardFooter>
            )}
          </Card>

          {setup && canManageNamespace && (
            <div className="flex flex-wrap items-center justify-between gap-3 border bg-muted/40 p-3 text-xs">
              <div className="flex flex-col gap-0.5">
                <span className="font-medium">{hasPolicy ? "Next: bind this connector" : "Next: set up the policy"}</span>
                <span className="text-muted-foreground">{hasPolicy ? "Choose which agents, threads, tasks, or sandboxes can use it." : "Save at least one allow rule before binding."}</span>
              </div>
              <div className="flex gap-2">
                {hasPolicy && <Button size="sm" onClick={() => { setTab("bindings"); setBinding(true); }}>Add binding</Button>}
                <Button size="sm" variant="ghost" onClick={() => setSetup(false)}>Dismiss</Button>
              </div>
            </div>
          )}

          <Tabs value={tab} onValueChange={(next) => { if (next) setTab(next); }}>
            <TabsList variant="line" className="no-scrollbar w-full max-w-full justify-start overflow-x-auto">
              <TabsTrigger className="flex-none shrink-0" value="policy">Policy</TabsTrigger>
              <TabsTrigger className="flex-none shrink-0" value="bindings">
                Bindings <span className="font-mono tabular-nums text-muted-foreground">{bindings.length}</span>
              </TabsTrigger>
              <TabsTrigger className="flex-none shrink-0" value="audit">Audit log</TabsTrigger>
            </TabsList>
            <TabsContent value="policy" className="pt-5" keepMounted>
              <ConnectorPolicyTab connector={connector} template={template} canManage={canManageNamespace} autoDiscover={setup} discoveryBlocked={discoveryBlocked} onSaved={setConnector} />
            </TabsContent>
            <TabsContent value="bindings" className="pt-5">
              <Card>
                <CardHeader className="max-sm:grid-cols-1">
                  <CardTitle>Bindings</CardTitle>
                  <CardDescription>Agents, threads, tasks, and sandboxes that can use this connector.</CardDescription>
                  {canManageNamespace && bindings.length > 0 && (
                    <CardAction className="max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-3 max-sm:justify-self-start">
                      <Button variant="outline" size="sm" onClick={() => setBinding(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add binding</Button>
                    </CardAction>
                  )}
                </CardHeader>
                <CardContent>
                  {bindings.length === 0 ? (
                    <Empty className="border">
                      <EmptyHeader>
                        <EmptyTitle>No bindings</EmptyTitle>
                        <EmptyDescription>Nothing can use this connector until you add a binding.</EmptyDescription>
                      </EmptyHeader>
                      {canManageNamespace && (
                        <EmptyContent><Button variant="outline" onClick={() => setBinding(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add binding</Button></EmptyContent>
                      )}
                    </Empty>
                  ) : (
                    <div className="min-w-0 overflow-x-auto border">
                      <Table className="table-fixed" aria-label="Connector bindings">
                        <TableHeader>
                          <TableRow>
                            <TableHead className="w-full min-w-0">Target</TableHead>
                            <TableHead className="hidden w-40 sm:table-cell">Access</TableHead>
                            {canManageNamespace && <TableHead className="w-12"><span className="sr-only">Actions</span></TableHead>}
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
                                  <div className="flex min-w-0 items-center gap-2">
                                    <Badge variant="outline">{targetTypeLabel(entry.targetType)}</Badge>
                                    {href ? <Link className="min-w-0 truncate font-medium hover:underline" href={href} title={entry.targetId}>{label}</Link> : <span className="truncate">{label}</span>}
                                  </div>
                                  <span className="mt-1 block text-muted-foreground sm:hidden">{access}</span>
                                </TableCell>
                                <TableCell className="hidden truncate text-muted-foreground sm:table-cell">{access}</TableCell>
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
                  )}
                </CardContent>
              </Card>
            </TabsContent>
            <TabsContent value="audit" className="pt-5">
              <ConnectorAudit fixedSlug={connector.slug} />
            </TabsContent>
          </Tabs>
        </section>

        <aside className="flex min-w-0 flex-col gap-4 xl:sticky xl:top-4" aria-label="Connector details">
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
                      <AlertDialogTitle>Delete {connectorLabel(connector)}?</AlertDialogTitle>
                      <AlertDialogDescription>Bound agents lose access to this connector. Its credential is kept.</AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel>Keep connector</AlertDialogCancel>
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
        <BindingDialog open onOpenChange={setBinding} connectors={[connector]} fixedConnector={connector} targets={targets} existing={bindings} onCreated={() => refresh()} />
      )}
    </article>
  );
}

"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { KeyIcon, DotsThreeIcon, MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";
import { OAuthStatusBadge, OptionSelect } from "@/components/connector-controls";
import { OAuthDialog, OAuthScopes } from "@/components/connector-oauth";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { apiGet, apiSend, errorMessage, errorStatus } from "@/lib/api-client";
import { disconnectOAuth, oauthErrorMessage } from "@/lib/connector-client";
import { authTypeLabel, connectorHref, connectorLabel, connectorOptionLabel, credentialAuthTypes, credentialDetail, staticAuthTypes, type Connector, type ConnectorCredential } from "@/lib/connector-types";

type Draft = { name: string; authType: string; headerName: string; queryParam: string; username: string; value: string };

const blank: Draft = { name: "", authType: "bearer", headerName: "", queryParam: "", username: "", value: "" };

export function ConnectorCredentials({ canManageNamespace }: { canManageNamespace: boolean }) {
  const [items, setItems] = useState<ConnectorCredential[]>();
  const [search, setSearch] = useState("");
  const [connectors, setConnectors] = useState<Connector[]>([]);
  const [error, setError] = useState("");
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<ConnectorCredential>();
  const [draft, setDraft] = useState<Draft>(blank);
  const [busy, setBusy] = useState(false);
  const [target, setTarget] = useState<ConnectorCredential>();
  const [disconnecting, setDisconnecting] = useState<ConnectorCredential>();
  const [authorizing, setAuthorizing] = useState<{ slug: string; title: string; catalogSlug?: string }>();

  const refresh = useCallback(async (signal?: AbortSignal, withConnectors = true) => {
    const [body, connectorBody] = await Promise.all([
      apiGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", signal),
      withConnectors ? apiGet<{ connectors: Connector[] | null }>("connectors", signal).catch(() => ({ connectors: [] })) : undefined,
    ]);
    if (signal?.aborted) return;
    setItems(body.credentials ?? []);
    if (connectorBody) setConnectors(connectorBody.connectors ?? []);
    setError("");
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => { if (!controller.signal.aborted) setError(errorMessage(cause)); });
    return () => controller.abort();
  }, [refresh]);

  function startCreate() {
    setEditing(undefined);
    setDraft(blank);
    setOpen(true);
  }

  function startEdit(item: ConnectorCredential) {
    setEditing(item);
    setDraft({ name: item.name, authType: item.authType, headerName: item.headerName ?? "", queryParam: item.queryParam ?? "", username: item.username ?? "", value: "" });
    setOpen(true);
  }

  const oauth = draft.authType === "oauth2";

  async function save(event: React.FormEvent) {
    event.preventDefault();
    setBusy(true);
    try {
      const fields = {
        name: draft.name.trim(),
        authType: draft.authType,
        ...(draft.authType === "header" ? { headerName: draft.headerName.trim() } : {}),
        ...(draft.authType === "query" ? { queryParam: draft.queryParam.trim() } : {}),
        ...(draft.authType === "basic" ? { username: draft.username.trim() } : {}),
      };
      if (editing) {
        const body = oauth ? { name: fields.name } : { ...fields, ...(draft.value ? { value: draft.value } : {}) };
        await apiSend(`connector-credentials/${encodeURIComponent(editing.id)}`, "PATCH", body);
        toast.add({ title: draft.value ? "Credential rotated" : "Credential updated", type: "success" });
      } else {
        await apiSend("connector-credentials", "POST", { ...fields, value: oauth ? "" : draft.value });
        toast.add({ title: "Credential created", type: "success" });
      }
      setOpen(false);
      await refresh(undefined, false);
    } catch (cause) {
      toast.add({ title: editing ? "Could not update credential" : "Could not create credential", description: oauth ? oauthErrorMessage(cause) : errorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!target) return;
    setBusy(true);
    try {
      await apiSend(`connector-credentials/${encodeURIComponent(target.id)}`, "DELETE");
      toast.add({ title: "Credential deleted", type: "success" });
      setTarget(undefined);
      await refresh(undefined, false);
    } catch (cause) {
      toast.add({ title: "Could not delete credential", description: errorStatus(cause) === 409 ? "A connector still uses this credential." : errorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  async function disconnect() {
    if (!disconnecting) return;
    setBusy(true);
    try {
      await disconnectOAuth(disconnecting.id);
      toast.add({ title: "OAuth disconnected", type: "success" });
      setDisconnecting(undefined);
      await refresh(undefined, false);
    } catch (cause) {
      toast.add({ title: "Could not disconnect OAuth", description: oauthErrorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  const term = search.trim().toLowerCase();
  const visible = (items ?? []).filter((item) => !term || [item.name, authTypeLabel(item.authType), credentialDetail(item)].join(" ").toLowerCase().includes(term));

  return (
    <div className="@container flex min-w-0 flex-col gap-4">
      {(canManageNamespace || Boolean(items?.length)) && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          {items?.length ? (
            <InputGroup className="w-full min-w-0 sm:max-w-xs sm:flex-1">
              <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
              <InputGroupInput type="search" aria-label="Search connector credentials" placeholder="Search credentials" value={search} onChange={(event) => setSearch(event.target.value)} />
            </InputGroup>
          ) : <div />}
          {canManageNamespace && (
            <Button className="w-full sm:w-auto" onClick={startCreate}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              Add credential
            </Button>
          )}
        </div>
      )}
      {error ? (
        <LoadError title="Could not load connector credentials" message={error} onRetry={() => void refresh().catch((cause) => setError(errorMessage(cause)))} />
      ) : items === undefined ? (
        <TableSkeleton label="Loading connector credentials" />
      ) : visible.length === 0 ? (
        <Empty className="border">
          <EmptyHeader><EmptyMedia variant="icon"><KeyIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>{items.length ? "No matching credentials" : "No connector credentials"}</EmptyTitle></EmptyHeader>
        </Empty>
      ) : (
        <div className="min-w-0 overflow-x-auto rounded-lg border">
          <Table className="table-fixed" aria-label="Connector credentials">
            <TableHeader>
              <TableRow>
                <TableHead className="w-full min-w-0">Name</TableHead>
                <TableHead className="w-32 @md:w-48">Auth</TableHead>
                <TableHead className="hidden w-28 @[44rem]:table-cell @4xl:w-36">Details</TableHead>
                <TableHead className="hidden w-28 @xl:table-cell @3xl:w-36 @4xl:w-40">Used by</TableHead>
                <TableHead className="hidden w-24 @xl:table-cell">Expires</TableHead>
                <TableHead className="hidden w-24 @4xl:table-cell">Last used</TableHead>
                {canManageNamespace && <TableHead className="w-14"><span className="sr-only">Actions</span></TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {visible.map((item) => {
                const users = connectors.filter((connector) => connector.credentialId === item.id);
                const isOAuth = item.authType === "oauth2";
                const oauthTarget = users.find((connector) => connector.kind === "mcp" && connector.enabled);
                const detail = credentialDetail(item);
                const linked = isOAuth && (item.oauthStatus === "connected" || item.oauthStatus === "expired");
                const connectLabel = linked ? "Reconnect" : "Connect";
                const expiresAt = isOAuth ? item.oauthExpiresAt : undefined;
                const hasDetail = isOAuth ? Boolean(item.oauthScope?.trim()) : Boolean(detail);
                const detailNode = isOAuth
                  ? <OAuthScopes scope={item.oauthScope} align="start" />
                  : <span className="block whitespace-normal break-all font-mono" title={detail}>{detail}</span>;
                return (
                  <TableRow key={item.id}>
                    <TableCell className="min-w-0 whitespace-normal">
                      <span className="block whitespace-normal wrap-anywhere" title={item.name}>{item.name}</span>
                      {(hasDetail || expiresAt) && (
                        <span className={`flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-muted-foreground ${hasDetail ? "@[44rem]:hidden" : "@xl:hidden"}`}>
                          {hasDetail && <span className="min-w-0 whitespace-normal break-all">{detailNode}</span>}
                          {expiresAt && (
                            <span className="shrink-0 @xl:hidden">
                              {item.oauthStatus === "expired" ? "Expired " : "Expires "}<RelativeTime value={expiresAt} />
                            </span>
                          )}
                        </span>
                      )}
                    </TableCell>
                    <TableCell className="whitespace-normal">
                      {isOAuth ? (
                        <span className="flex min-w-0 items-center gap-2" title={authTypeLabel(item.authType)}>
                          <span className="sr-only whitespace-nowrap @md:not-sr-only">{authTypeLabel(item.authType)}</span>
                          <OAuthStatusBadge status={item.oauthStatus} />
                        </span>
                      ) : authTypeLabel(item.authType)}
                    </TableCell>
                    <TableCell className="hidden min-w-0 text-muted-foreground @[44rem]:table-cell">{hasDetail ? detailNode : "-"}</TableCell>
                    <TableCell className="hidden min-w-0 @xl:table-cell">
                      {users.length ? (
                        <span className="flex min-w-0 items-center gap-1.5">
                          <Link prefetch={false} className="min-w-0 truncate hover:underline" href={connectorHref(users[0].slug)} title={connectorLabel(users[0])}>{connectorLabel(users[0])}</Link>
                          {users.length > 1 && (
                            <DropdownMenu>
                              <DropdownMenuTrigger render={<Button variant="ghost" size="xs" className="shrink-0 font-mono tabular-nums text-muted-foreground" aria-label={`${users.length - 1} more connectors using ${item.name}`} />}>
                                +{users.length - 1}
                              </DropdownMenuTrigger>
                              <DropdownMenuContent align="start">
                                <DropdownMenuGroup>
                                  {users.slice(1).map((connector) => (
                                    <DropdownMenuItem key={connector.id} render={<Link prefetch={false} href={connectorHref(connector.slug)} />}>{connectorOptionLabel(connector)}</DropdownMenuItem>
                                  ))}
                                </DropdownMenuGroup>
                              </DropdownMenuContent>
                            </DropdownMenu>
                          )}
                        </span>
                      ) : <span className="text-muted-foreground">-</span>}
                    </TableCell>
                    <TableCell className="hidden truncate text-muted-foreground @xl:table-cell">{expiresAt ? <RelativeTime value={expiresAt} /> : "-"}</TableCell>
                    <TableCell className="hidden truncate text-muted-foreground @4xl:table-cell">{item.lastUsedAt ? <RelativeTime value={item.lastUsedAt} /> : "Never"}</TableCell>
                    {canManageNamespace && (
                      <TableCell className="text-right">
                        <DropdownMenu>
                          <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${item.name}`} disabled={busy} />}>
                            <DotsThreeIcon weight="bold" />
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            <DropdownMenuGroup>
                              {isOAuth && oauthTarget && <DropdownMenuItem onClick={() => setAuthorizing({ slug: oauthTarget.slug, title: connectLabel, catalogSlug: oauthTarget.catalogSlug })}>{connectLabel}</DropdownMenuItem>}
                              {linked && <DropdownMenuItem onClick={() => setDisconnecting(item)}>Disconnect</DropdownMenuItem>}
                              <DropdownMenuItem onClick={() => startEdit(item)}>{isOAuth ? "Rename" : "Edit"}</DropdownMenuItem>
                            </DropdownMenuGroup>
                            <DropdownMenuSeparator />
                            <DropdownMenuGroup>
                              <DropdownMenuItem variant="destructive" onClick={() => setTarget(item)}>Delete</DropdownMenuItem>
                            </DropdownMenuGroup>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}

      <Dialog open={open} onOpenChange={(next) => { if (!busy) setOpen(next); }}>
        <DialogContent className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{editing ? (oauth ? "Rename credential" : "Edit credential") : "Add credential"}</DialogTitle>
            {!oauth && !editing && <DialogDescription>Stored encrypted and hidden after saving.</DialogDescription>}
          </DialogHeader>
          <form onSubmit={(event) => void save(event)} className="flex flex-col gap-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="cc-name">Name</FieldLabel>
                <Input id="cc-name" value={draft.name} disabled={busy} onChange={(event) => setDraft({ ...draft, name: event.target.value })} required />
              </Field>
              {!(editing && oauth) && (
                <Field>
                  <FieldLabel htmlFor="cc-auth">Auth type</FieldLabel>
                  <OptionSelect id="cc-auth" value={draft.authType} disabled={busy} options={(editing ? staticAuthTypes : credentialAuthTypes).map((value) => ({ value, label: authTypeLabel(value) }))} onChange={(authType) => setDraft({ ...draft, authType })} />
                  {!editing && oauth && <FieldDescription>Authorize from an MCP connector.</FieldDescription>}
                </Field>
              )}
              {draft.authType === "header" && (
                <Field>
                  <FieldLabel htmlFor="cc-header">Header name</FieldLabel>
                  <Input id="cc-header" className="font-mono" value={draft.headerName} disabled={busy} onChange={(event) => setDraft({ ...draft, headerName: event.target.value })} required />
                </Field>
              )}
              {draft.authType === "query" && (
                <Field>
                  <FieldLabel htmlFor="cc-query">Query parameter</FieldLabel>
                  <Input id="cc-query" className="font-mono" value={draft.queryParam} disabled={busy} onChange={(event) => setDraft({ ...draft, queryParam: event.target.value })} required />
                </Field>
              )}
              {draft.authType === "basic" && (
                <Field>
                  <FieldLabel htmlFor="cc-user">Username</FieldLabel>
                  <Input id="cc-user" autoComplete="off" value={draft.username} disabled={busy} onChange={(event) => setDraft({ ...draft, username: event.target.value })} required />
                </Field>
              )}
              {!oauth && (
                <Field>
                  <FieldLabel htmlFor="cc-value">{editing ? "New secret" : "Secret"}</FieldLabel>
                  <Input id="cc-value" type="password" autoComplete="new-password" placeholder={editing ? "Leave blank to keep" : undefined} value={draft.value} disabled={busy} onChange={(event) => setDraft({ ...draft, value: event.target.value })} required={!editing} />
                </Field>
              )}
            </FieldGroup>
            <DialogFooter>
              <Button type="button" variant="outline" disabled={busy} onClick={() => setOpen(false)}>Cancel</Button>
              <Button type="submit" disabled={busy}>{busy && <Spinner data-icon="inline-start" />}{editing ? "Save changes" : "Create credential"}</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {authorizing && <OAuthDialog slug={authorizing.slug} title={authorizing.title} catalogSlug={authorizing.catalogSlug} onClose={() => setAuthorizing(undefined)} />}

      <AlertDialog open={Boolean(disconnecting)} onOpenChange={(next) => { if (!next && !busy) setDisconnecting(undefined); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="max-w-full wrap-anywhere">Disconnect {disconnecting?.name}?</AlertDialogTitle>
            <AlertDialogDescription>Connectors using this credential stop working until you reconnect.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void disconnect()}>Disconnect</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={Boolean(target)} onOpenChange={(next) => { if (!next && !busy) setTarget(undefined); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="max-w-full wrap-anywhere">Delete {target?.name}?</AlertDialogTitle>
            <AlertDialogDescription>This can&apos;t be undone.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>Delete credential</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

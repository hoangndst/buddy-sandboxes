"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { DotsThreeIcon, MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";
import { OAuthStatusBadge, OptionSelect } from "@/components/connector-controls";
import { OAuthDialog, OAuthScopes } from "@/components/connector-oauth";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { connectorGet, connectorSend, disconnectOAuth, errorMessage, errorStatus, needsOAuthClient, oauthErrorMessage, startOAuth } from "@/lib/connector-client";
import { authTypeLabel, connectorHref, connectorLabel, credentialAuthTypes, credentialDetail, staticAuthTypes, type Connector, type ConnectorCredential } from "@/lib/connector-types";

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
  const [formError, setFormError] = useState("");
  const [target, setTarget] = useState<ConnectorCredential>();
  const [deleteError, setDeleteError] = useState("");
  const [disconnecting, setDisconnecting] = useState<ConnectorCredential>();
  const [authorizing, setAuthorizing] = useState<{ slug: string; title: string; required: boolean }>();

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [body, connectorBody] = await Promise.all([
      connectorGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", signal),
      connectorGet<{ connectors: Connector[] | null }>("connectors", signal).catch(() => ({ connectors: [] })),
    ]);
    if (signal?.aborted) return;
    setItems(body.credentials ?? []);
    setConnectors(connectorBody.connectors ?? []);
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
    setFormError("");
    setOpen(true);
  }

  function startEdit(item: ConnectorCredential) {
    setEditing(item);
    setDraft({ name: item.name, authType: item.authType, headerName: item.headerName ?? "", queryParam: item.queryParam ?? "", username: item.username ?? "", value: "" });
    setFormError("");
    setOpen(true);
  }

  const oauth = draft.authType === "oauth2";

  async function save(event: React.FormEvent) {
    event.preventDefault();
    setBusy(true);
    setFormError("");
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
        await connectorSend(`connector-credentials/${encodeURIComponent(editing.id)}`, "PATCH", body);
        toast.add({ title: draft.value ? "Credential rotated" : "Credential updated", type: "success" });
      } else {
        await connectorSend("connector-credentials", "POST", { ...fields, value: oauth ? "" : draft.value });
        toast.add({ title: "Credential created", type: "success" });
      }
      setOpen(false);
      await refresh();
    } catch (cause) {
      setFormError(oauth ? oauthErrorMessage(cause) : errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!target) return;
    setBusy(true);
    setDeleteError("");
    try {
      await connectorSend(`connector-credentials/${encodeURIComponent(target.id)}`, "DELETE");
      toast.add({ title: "Credential deleted", type: "success" });
      setTarget(undefined);
      await refresh();
    } catch (cause) {
      setDeleteError(errorStatus(cause) === 409 ? "A connector still uses this credential." : errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  async function connect(connector: Connector, title: string) {
    setBusy(true);
    try {
      await startOAuth(connector.slug);
    } catch (cause) {
      setBusy(false);
      if (needsOAuthClient(cause)) setAuthorizing({ slug: connector.slug, title, required: true });
      else toast.add({ title: "Could not start OAuth", description: oauthErrorMessage(cause), type: "error" });
    }
  }

  async function disconnect() {
    if (!disconnecting) return;
    setBusy(true);
    try {
      await disconnectOAuth(disconnecting.id);
      toast.add({ title: "OAuth disconnected", type: "success" });
      setDisconnecting(undefined);
      await refresh();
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
        <Empty>
          <EmptyHeader><EmptyTitle>{items.length ? "No matching credentials" : "No connector credentials"}</EmptyTitle></EmptyHeader>
        </Empty>
      ) : (
        <div className="min-w-0 overflow-x-auto border">
          <Table className="table-fixed" aria-label="Connector credentials">
            <TableHeader>
              <TableRow>
                <TableHead className="w-full min-w-0">Name</TableHead>
                <TableHead className="w-36">Auth</TableHead>
                <TableHead className="hidden w-40 @xl:table-cell">Used by</TableHead>
                <TableHead className="hidden w-28 @[40rem]:table-cell">Expires</TableHead>
                <TableHead className="hidden w-28 @3xl:table-cell">Last used</TableHead>
                {canManageNamespace && <TableHead className="w-12"><span className="sr-only">Actions</span></TableHead>}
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
                return (
                  <TableRow key={item.id}>
                    <TableCell className="min-w-0 whitespace-normal">
                      <span className="block truncate" title={item.name}>{item.name}</span>
                      {isOAuth
                        ? item.oauthScope?.trim() && <span className="block text-muted-foreground"><OAuthScopes scope={item.oauthScope} align="start" /></span>
                        : detail && <span className="block truncate font-mono text-muted-foreground" title={detail}>{detail}</span>}
                      {isOAuth && item.oauthExpiresAt && (
                        <span className="block truncate text-muted-foreground @[40rem]:hidden">
                          {item.oauthStatus === "expired" ? "Expired " : "Expires "}<RelativeTime value={item.oauthExpiresAt} />
                        </span>
                      )}
                      {canManageNamespace && isOAuth && (oauthTarget || linked) && (
                        <span className="mt-2 flex flex-wrap gap-2">
                          {oauthTarget && <Button variant="outline" size="xs" disabled={busy} onClick={() => void connect(oauthTarget, connectLabel)}>{connectLabel}</Button>}
                          {linked && <Button variant="outline" size="xs" disabled={busy} onClick={() => setDisconnecting(item)}>Disconnect</Button>}
                        </span>
                      )}
                    </TableCell>
                    <TableCell>
                      <span className="flex flex-col items-start gap-1">
                        {authTypeLabel(item.authType)}
                        {isOAuth && <OAuthStatusBadge status={item.oauthStatus} />}
                      </span>
                    </TableCell>
                    <TableCell className="hidden whitespace-normal @xl:table-cell">
                      {users.length ? users.map((connector) => (
                        <Link key={connector.id} className="block truncate hover:underline" href={connectorHref(connector.slug)}>{connectorLabel(connector)}</Link>
                      )) : <span className="text-muted-foreground">-</span>}
                    </TableCell>
                    <TableCell className="hidden text-muted-foreground @[40rem]:table-cell">{isOAuth && item.oauthExpiresAt ? <RelativeTime value={item.oauthExpiresAt} /> : "-"}</TableCell>
                    <TableCell className="hidden text-muted-foreground @3xl:table-cell">{item.lastUsedAt ? <RelativeTime value={item.lastUsedAt} /> : "Never"}</TableCell>
                    {canManageNamespace && (
                      <TableCell className="text-right">
                        <DropdownMenu>
                          <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${item.name}`} disabled={busy} />}>
                            <DotsThreeIcon weight="bold" />
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            <DropdownMenuGroup>
                              <DropdownMenuItem onClick={() => startEdit(item)}>{isOAuth ? "Rename" : "Edit"}</DropdownMenuItem>
                              {isOAuth && oauthTarget && (
                                <DropdownMenuItem onClick={() => setAuthorizing({ slug: oauthTarget.slug, title: connectLabel, required: false })}>Advanced OAuth</DropdownMenuItem>
                              )}
                            </DropdownMenuGroup>
                            <DropdownMenuSeparator />
                            <DropdownMenuGroup>
                              <DropdownMenuItem variant="destructive" onClick={() => { setDeleteError(""); setTarget(item); }}>Delete</DropdownMenuItem>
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
        <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{editing ? (oauth ? "Rename credential" : "Edit credential") : "Add credential"}</DialogTitle>
            {!oauth && <DialogDescription>{editing ? "Leave the secret blank to keep the current one." : "Stored encrypted; never shown again after saving."}</DialogDescription>}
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
                  <Input id="cc-value" type="password" autoComplete="new-password" value={draft.value} disabled={busy} onChange={(event) => setDraft({ ...draft, value: event.target.value })} required={!editing} />
                </Field>
              )}
              {formError && <Alert variant="destructive"><AlertDescription>{formError}</AlertDescription></Alert>}
            </FieldGroup>
            <DialogFooter>
              <Button type="button" variant="outline" disabled={busy} onClick={() => setOpen(false)}>Cancel</Button>
              <Button type="submit" disabled={busy}>{busy && <Spinner data-icon="inline-start" />}{editing ? "Save changes" : "Create credential"}</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {authorizing && <OAuthDialog slug={authorizing.slug} title={authorizing.title} requireClient={authorizing.required} onClose={() => setAuthorizing(undefined)} />}

      <AlertDialog open={Boolean(disconnecting)} onOpenChange={(next) => { if (!next && !busy) setDisconnecting(undefined); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Disconnect {disconnecting?.name}?</AlertDialogTitle>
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
            <AlertDialogTitle>Delete {target?.name}?</AlertDialogTitle>
            <AlertDialogDescription>This can&apos;t be undone.</AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError && <Alert variant="destructive"><AlertDescription>{deleteError}</AlertDescription></Alert>}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>Delete credential</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

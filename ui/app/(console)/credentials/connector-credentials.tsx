"use client";

import { useCallback, useEffect, useState } from "react";
import { DotsThreeIcon, PlusIcon } from "@phosphor-icons/react";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { connectorGet, connectorSend } from "@/lib/connector-client";
import { authTypeLabel, credentialAuthTypes, type ConnectorCredential } from "@/lib/connector-types";
import { formatRelativeTime } from "@/lib/relative-time";

type Draft = {
  name: string;
  authType: string;
  headerName: string;
  queryParam: string;
  username: string;
  value: string;
};

const blank: Draft = { name: "", authType: "bearer", headerName: "", queryParam: "", username: "", value: "" };

export function ConnectorCredentials({ canManageNamespace }: { canManageNamespace: boolean }) {
  const [items, setItems] = useState<ConnectorCredential[]>();
  const [error, setError] = useState("");
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<ConnectorCredential>();
  const [draft, setDraft] = useState<Draft>(blank);
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState("");
  const [target, setTarget] = useState<ConnectorCredential>();
  const [deleteError, setDeleteError] = useState("");

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const body = await connectorGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", signal);
    if (!signal?.aborted) {
      setItems(body.credentials ?? []);
      setError("");
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => {
        if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
      });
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
    setDraft({
      name: item.name,
      authType: item.authType,
      headerName: item.headerName ?? "",
      queryParam: item.queryParam ?? "",
      username: item.username ?? "",
      value: "",
    });
    setFormError("");
    setOpen(true);
  }

  async function save(event: React.FormEvent) {
    event.preventDefault();
    setBusy(true);
    setFormError("");
    try {
      const body = {
        name: draft.name.trim(),
        authType: draft.authType,
        ...(draft.authType === "header" ? { headerName: draft.headerName.trim() } : {}),
        ...(draft.authType === "query" ? { queryParam: draft.queryParam.trim() } : {}),
        ...(draft.authType === "basic" ? { username: draft.username.trim() } : {}),
        ...(draft.value ? { value: draft.value } : {}),
      };
      if (editing) {
        await connectorSend(`connector-credentials/${encodeURIComponent(editing.id)}`, "PATCH", body);
        toast.add({ title: draft.value ? "Credential rotated" : "Credential updated", type: "success" });
      } else {
        if (!draft.value) throw new Error("Enter a secret value.");
        await connectorSend("connector-credentials", "POST", { ...body, value: draft.value });
        toast.add({ title: "Credential created", type: "success" });
      }
      setOpen(false);
      await refresh();
    } catch (cause) {
      setFormError(cause instanceof Error ? cause.message : String(cause));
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
      const status = cause && typeof cause === "object" && "status" in cause ? Number((cause as { status?: number }).status) : 0;
      const message = cause instanceof Error ? cause.message : String(cause);
      setDeleteError(status === 409 ? "This credential is still used by a connector. Remove or reassign that connector first." : message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">Secrets for outbound connectors. Values are never returned after save.</p>
        {canManageNamespace && (
          <Button onClick={startCreate}>
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            Add connector credential
          </Button>
        )}
      </div>
      {error ? (
        <LoadError title="Could not load connector credentials" message={error} onRetry={() => void refresh().catch((cause) => setError(cause instanceof Error ? cause.message : String(cause)))} />
      ) : items === undefined ? (
        <TableSkeleton label="Loading connector credentials" />
      ) : items.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyTitle>No connector credentials</EmptyTitle>
            <EmptyDescription>Add a credential before connecting an app.</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="min-w-0 overflow-x-auto border">
          <Table className="table-fixed" aria-label="Connector credentials">
            <TableHeader>
              <TableRow>
                <TableHead className="w-full min-w-0">Name</TableHead>
                <TableHead className="w-28">Auth</TableHead>
                <TableHead className="hidden w-40 lg:table-cell">Detail</TableHead>
                <TableHead className="hidden w-36 sm:table-cell">Last used</TableHead>
                {canManageNamespace && <TableHead className="w-12"><span className="sr-only">Actions</span></TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => (
                <TableRow key={item.id}>
                  <TableCell className="min-w-0 truncate" title={item.name}>{item.name}</TableCell>
                  <TableCell>{authTypeLabel(item.authType)}</TableCell>
                  <TableCell className="hidden truncate text-muted-foreground lg:table-cell">{item.headerName || item.queryParam || item.username || "-"}</TableCell>
                  <TableCell className="hidden text-muted-foreground sm:table-cell">{item.lastUsedAt ? formatRelativeTime(item.lastUsedAt) : "Never"}</TableCell>
                  {canManageNamespace && (
                    <TableCell className="text-right">
                      <DropdownMenu>
                        <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${item.name}`} />}>
                          <DotsThreeIcon weight="bold" />
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                          <DropdownMenuGroup>
                            <DropdownMenuItem onClick={() => startEdit(item)}>Rotate or edit</DropdownMenuItem>
                            <DropdownMenuItem variant="destructive" onClick={() => { setDeleteError(""); setTarget(item); }}>Delete</DropdownMenuItem>
                          </DropdownMenuGroup>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{editing ? "Update connector credential" : "Add connector credential"}</DialogTitle>
            <DialogDescription>{editing ? "Leave the secret blank to keep the current value." : "The secret is stored encrypted and never shown again."}</DialogDescription>
          </DialogHeader>
          <form onSubmit={(event) => void save(event)}>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="cc-name">Name</FieldLabel>
                <Input id="cc-name" value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} required />
              </Field>
              <Field>
                <FieldLabel htmlFor="cc-auth">Auth type</FieldLabel>
                <Select items={Object.fromEntries(credentialAuthTypes.map((value) => [value, authTypeLabel(value)]))} value={draft.authType} onValueChange={(next) => { if (next) setDraft({ ...draft, authType: next }); }}>
                  <SelectTrigger id="cc-auth" className="w-full"><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {credentialAuthTypes.map((value) => <SelectItem key={value} value={value}>{authTypeLabel(value)}</SelectItem>)}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              {draft.authType === "header" && (
                <Field>
                  <FieldLabel htmlFor="cc-header">Header name</FieldLabel>
                  <Input id="cc-header" value={draft.headerName} onChange={(event) => setDraft({ ...draft, headerName: event.target.value })} required />
                </Field>
              )}
              {draft.authType === "query" && (
                <Field>
                  <FieldLabel htmlFor="cc-query">Query parameter</FieldLabel>
                  <Input id="cc-query" value={draft.queryParam} onChange={(event) => setDraft({ ...draft, queryParam: event.target.value })} required />
                </Field>
              )}
              {draft.authType === "basic" && (
                <Field>
                  <FieldLabel htmlFor="cc-user">Username</FieldLabel>
                  <Input id="cc-user" value={draft.username} onChange={(event) => setDraft({ ...draft, username: event.target.value })} required />
                </Field>
              )}
              <Field>
                <FieldLabel htmlFor="cc-value">{editing ? "New secret value" : "Secret value"}</FieldLabel>
                <Input id="cc-value" type="password" autoComplete="new-password" value={draft.value} onChange={(event) => setDraft({ ...draft, value: event.target.value })} required={!editing} />
              </Field>
              {formError && <FieldDescription className="text-destructive">{formError}</FieldDescription>}
            </FieldGroup>
            <DialogFooter className="mt-4">
              <Button type="button" variant="outline" onClick={() => setOpen(false)}>Cancel</Button>
              <Button type="submit" disabled={busy}>{busy && <Spinner data-icon="inline-start" />}{editing ? "Save credential" : "Create credential"}</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog open={Boolean(target)} onOpenChange={(next) => { if (!next && !busy) setTarget(undefined); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete {target?.name}?</AlertDialogTitle>
            <AlertDialogDescription>Connectors that still use this credential cannot delete it.</AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError && <p className="text-sm text-destructive">{deleteError}</p>}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>Delete credential</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

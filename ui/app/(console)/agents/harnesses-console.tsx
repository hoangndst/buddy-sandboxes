"use client";

import { StatusBadge } from "@/components/status-badge";

import { useRouter } from "next/navigation";
import { useState } from "react";
import { CubeIcon, DotsThreeIcon, Plus } from "@phosphor-icons/react";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { readGatewayError } from "@/lib/gateway-error";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";

export type Harness = {
  id: string;
  name?: string;
  image: string;
  entrypoint: string;
  provider: string;
  requiresWorkspace: boolean;
  modelAllowlist?: string[];
  allowedNamespaces?: string[];
  supportedApiModes?: string[];
  preferredApiMode?: string;
  builtin: boolean;
  specVersion: string;
  enabled: boolean;
};

function lines(value: string) {
  return value.split("\n").map((line) => line.trim()).filter(Boolean);
}

export function HarnessesConsole({ harnesses }: { harnesses: Harness[] }) {
  const router = useRouter();
  const [editing, setEditing] = useState<Harness | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [name, setName] = useState("");
  const [image, setImage] = useState("");
  const [entrypoint, setEntrypoint] = useState("");
  const [provider, setProvider] = useState("none");
  const [requiresWorkspace, setRequiresWorkspace] = useState("true");
  const [enabled, setEnabled] = useState("true");
  const [modelAllowlist, setModelAllowlist] = useState("");
  const [allowedNamespaces, setAllowedNamespaces] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<Harness | null>(null);
  const [busy, setBusy] = useState(false);

  function openCreate() {
    setEditing(null); setName(""); setImage(""); setEntrypoint(""); setProvider("none");
    setRequiresWorkspace("true"); setEnabled("true"); setModelAllowlist(""); setAllowedNamespaces(""); setDialogOpen(true);
  }

  function openEdit(item: Harness) {
    setEditing(item); setName(item.name ?? item.id); setImage(item.image); setEntrypoint(item.entrypoint);
    setProvider(item.provider || "none"); setRequiresWorkspace(String(item.requiresWorkspace)); setEnabled(String(item.enabled));
    setModelAllowlist(item.modelAllowlist?.join("\n") ?? ""); setAllowedNamespaces(item.allowedNamespaces?.join("\n") ?? ""); setDialogOpen(true);
  }

  async function save(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); setBusy(true);
    const common = { enabled: enabled === "true" };
    const payload = editing
      ? editing.builtin
        ? { image: image.trim(), ...common }
        : { ...common, requiresWorkspace: requiresWorkspace === "true", modelAllowlist: lines(modelAllowlist), allowedNamespaces: lines(allowedNamespaces) }
      : { name: name.trim(), image: image.trim(), ...(entrypoint.trim() ? { entrypoint: entrypoint.trim() } : {}), ...(provider !== "none" ? { provider } : {}), requiresWorkspace: requiresWorkspace === "true", modelAllowlist: lines(modelAllowlist), allowedNamespaces: lines(allowedNamespaces), ...common };
    try {
      const path = editing ? `/api/gateway/admin/harnesses/${encodeURIComponent(editing.id)}` : "/api/gateway/admin/harnesses";
      const response = await fetch(path, { method: editing ? "PATCH" : "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(payload) });
      if (!response.ok) throw new Error(await readGatewayError(response));
      setDialogOpen(false); router.refresh(); toast.add({ title: editing ? "Runtime updated" : "Runtime added", type: "success" });
    } catch (cause) { toast.add({ title: "Could not save runtime", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  async function remove() {
    if (!deleteTarget) return;
    setBusy(true);
    try {
      const response = await fetch(`/api/gateway/admin/harnesses/${encodeURIComponent(deleteTarget.id)}`, { method: "DELETE" });
      if (!response.ok) throw new Error(await readGatewayError(response));
      setDeleteTarget(null); router.refresh(); toast.add({ title: "Runtime deleted", type: "success" });
    } catch (cause) { toast.add({ title: "Could not delete runtime", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  const customEdit = Boolean(editing && !editing.builtin);

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <header className="flex flex-wrap items-center justify-between gap-4">
        <h1 className="text-2xl font-medium tracking-tight">Runtimes</h1>
        <Button onClick={openCreate}>
          <Plus data-icon="inline-start" aria-hidden="true" />
          Add runtime
        </Button>
      </header>
      {harnesses.length ? (
        <div className="min-w-0 overflow-x-auto rounded-lg border">
          <Table className="table-fixed" aria-label="Runtimes">
            <TableHeader>
              <TableRow>
                <TableHead className="w-full min-w-0">Name</TableHead>
                <TableHead className="hidden w-24 sm:table-cell">Type</TableHead>
                <TableHead className="hidden w-48 lg:table-cell">Image</TableHead>
                <TableHead className="hidden w-28 lg:table-cell">Provider</TableHead>
                <TableHead className="w-28">Status</TableHead>
                <TableHead className="w-14 text-right"><span className="sr-only">Actions</span></TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {harnesses.map((item) => (
                <TableRow key={item.id}>
                  <TableCell className="min-w-0">
                    <div className="flex min-w-0 items-center gap-2">
                      <HarnessIcon id={item.id} />
                      <span className="truncate" title={item.name || harnessNames[item.id] || item.id}>{item.name || harnessNames[item.id] || item.id}</span>
                    </div>
                  </TableCell>
                  <TableCell className="hidden sm:table-cell">{item.builtin ? "Built-in" : "Custom"}</TableCell>
                  <TableCell className="hidden max-w-80 truncate text-muted-foreground lg:table-cell" title={item.image}>{item.image}</TableCell>
                  <TableCell className="hidden lg:table-cell">{item.provider || "-"}</TableCell>
                  <TableCell>
                    <StatusBadge status={item.enabled ? "enabled" : "disabled"} label={item.enabled ? "Enabled" : "Disabled"} />
                  </TableCell>
                  <TableCell className="text-right">
                    <DropdownMenu>
                      <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${item.name || item.id}`} disabled={busy} />}>
                        <DotsThreeIcon weight="bold" />
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuGroup>
                          <DropdownMenuItem onClick={() => openEdit(item)}>Edit</DropdownMenuItem>
                        </DropdownMenuGroup>
                        {!item.builtin && (
                          <>
                            <DropdownMenuSeparator />
                            <DropdownMenuGroup>
                              <DropdownMenuItem variant="destructive" onClick={() => setDeleteTarget(item)}>Delete</DropdownMenuItem>
                            </DropdownMenuGroup>
                          </>
                        )}
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon"><CubeIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No runtimes</EmptyTitle>
          </EmptyHeader>
          <EmptyContent>
            <Button variant="outline" onClick={openCreate}>
              <Plus data-icon="inline-start" aria-hidden="true" />
              Add runtime
            </Button>
          </EmptyContent>
        </Empty>
      )}
      <AlertDialog open={Boolean(deleteTarget)} onOpenChange={(open) => { if (!open && !busy) setDeleteTarget(null); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete {deleteTarget?.name || deleteTarget?.id}?</AlertDialogTitle>
            <AlertDialogDescription>This removes the runtime from all namespaces. Agents and active runs must stop using it first.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>
              {busy && <Spinner data-icon="inline-start" />}
              Delete runtime
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:w-[calc(100%-2rem)] sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>{editing ? `Edit ${editing.name || editing.id}` : "Add runtime"}</DialogTitle>
            <DialogDescription>
              {editing?.builtin ? "You can change the image or turn this runtime on or off." : editing ? "Image, entrypoint, and provider are fixed after creation." : "Choose the image agents will run in."}
            </DialogDescription>
          </DialogHeader>
          <form className="flex min-h-0 flex-1 flex-col" onSubmit={save}>
            <div className="min-h-0 flex-1 overflow-y-auto pr-2">
              <FieldGroup className="pb-4">
                {!editing && <Field><FieldLabel htmlFor="harness-name">Name</FieldLabel><Input id="harness-name" value={name} onChange={(event) => setName(event.target.value)} required /></Field>}
                {(!editing || editing.builtin) ? (
                  <Field>
                    <FieldLabel htmlFor="harness-image">Image</FieldLabel>
                    <Input id="harness-image" value={image} onChange={(event) => setImage(event.target.value)} placeholder="registry.example.com/agent@sha256:…" required />
                    <FieldDescription>Use a digest-pinned image reference.</FieldDescription>
                  </Field>
                ) : (
                  <Field>
                    <FieldLabel>Image</FieldLabel>
                    <p className="break-all text-sm text-muted-foreground">{editing?.image}</p>
                  </Field>
                )}
                {!editing && <Field><FieldLabel htmlFor="harness-entrypoint">Entrypoint</FieldLabel><Input id="harness-entrypoint" value={entrypoint} onChange={(event) => setEntrypoint(event.target.value)} placeholder="/usr/local/bin/buddy-agent" /></Field>}
                {!editing && (
                  <Field>
                    <FieldLabel htmlFor="harness-provider">Provider</FieldLabel>
                    <Select items={{ none: "No fixed provider", openai: "OpenAI compatible", anthropic: "Anthropic compatible" }} value={provider} onValueChange={(value) => { if (value) setProvider(value); }}>
                      <SelectTrigger id="harness-provider" className="w-full"><SelectValue /></SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="none">No fixed provider</SelectItem>
                          <SelectItem value="openai">OpenAI compatible</SelectItem>
                          <SelectItem value="anthropic">Anthropic compatible</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                )}
                {(!editing || customEdit) && (
                  <Field>
                    <FieldLabel>Requires persistent workspace</FieldLabel>
                    <ToggleGroup
                      aria-label="Requires persistent workspace"
                      value={[requiresWorkspace]}
                      onValueChange={(values) => { const next = values[0]; if (next === "true" || next === "false") setRequiresWorkspace(next); }}
                      variant="outline"
                      size="sm"
                      spacing={0}
                    >
                      <ToggleGroupItem value="true">Yes</ToggleGroupItem>
                      <ToggleGroupItem value="false">No</ToggleGroupItem>
                    </ToggleGroup>
                  </Field>
                )}
                {(!editing || customEdit) && (
                  <>
                    <Field>
                      <FieldLabel htmlFor="harness-models">Allowed models</FieldLabel>
                      <Textarea id="harness-models" value={modelAllowlist} onChange={(event) => setModelAllowlist(event.target.value)} rows={3} />
                      <FieldDescription>Leave empty to allow any model.</FieldDescription>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="harness-namespaces">Allowed namespaces</FieldLabel>
                      <Textarea id="harness-namespaces" value={allowedNamespaces} onChange={(event) => setAllowedNamespaces(event.target.value)} rows={3} />
                      <FieldDescription>Leave empty to allow any namespace.</FieldDescription>
                    </Field>
                  </>
                )}
                <Field>
                  <FieldLabel>Status</FieldLabel>
                  <ToggleGroup
                    aria-label="Runtime status"
                    value={[enabled]}
                    onValueChange={(values) => { const next = values[0]; if (next === "true" || next === "false") setEnabled(next); }}
                    variant="outline"
                    size="sm"
                    spacing={0}
                  >
                    <ToggleGroupItem value="true">Enabled</ToggleGroupItem>
                    <ToggleGroupItem value="false">Disabled</ToggleGroupItem>
                  </ToggleGroup>
                </Field>
              </FieldGroup>
            </div>
            <Separator />
            <DialogFooter className="pt-4">
              <Button type="button" variant="outline" onClick={() => setDialogOpen(false)}>Cancel</Button>
              <Button type="submit" disabled={busy}>
                {busy && <Spinner data-icon="inline-start" />}
                {busy ? "Saving" : editing ? "Save runtime" : "Add runtime"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}

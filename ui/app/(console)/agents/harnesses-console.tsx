"use client";

import { StatusBadge } from "@/components/status-badge";

import { useRouter } from "next/navigation";
import { useState } from "react";
import { Plus } from "@phosphor-icons/react";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";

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
      if (!response.ok) throw new Error((await response.text()) || `Save failed (${response.status})`);
      setDialogOpen(false); router.refresh(); toast.add({ title: editing ? "Runtime updated" : "Runtime added", type: "success" });
    } catch (cause) { toast.add({ title: "Could not save runtime", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  async function remove() {
    if (!deleteTarget) return;
    setBusy(true);
    try {
      const response = await fetch(`/api/gateway/admin/harnesses/${encodeURIComponent(deleteTarget.id)}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || `Delete failed (${response.status})`);
      setDeleteTarget(null); router.refresh(); toast.add({ title: "Runtime deleted", type: "success" });
    } catch (cause) { toast.add({ title: "Could not delete runtime", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }

  return <div className="flex min-w-0 flex-col gap-6"><header className="flex flex-wrap items-center justify-between gap-3"><h1 className="text-3xl font-medium tracking-tight">Runtimes</h1><Button size="sm" onClick={openCreate}><Plus data-icon="inline-start" aria-hidden="true"/>Add runtime</Button></header>{harnesses.length ? <div className="min-w-0 border"><Table className="min-w-[760px]"><TableHeader><TableRow><TableHead>Name</TableHead><TableHead>Type</TableHead><TableHead>Image</TableHead><TableHead>Provider</TableHead><TableHead>Status</TableHead><TableHead className="text-right">Actions</TableHead></TableRow></TableHeader><TableBody>{harnesses.map((item) => <TableRow key={item.id}><TableCell><div className="flex items-center gap-2"><HarnessIcon id={item.id}/><span>{item.name || harnessNames[item.id] || item.id}</span></div></TableCell><TableCell>{item.builtin ? "Built-in" : "Custom"}</TableCell><TableCell className="max-w-80 truncate text-muted-foreground">{item.image}</TableCell><TableCell>{item.provider || "-"}</TableCell><TableCell><StatusBadge status={item.enabled ? "enabled" : "disabled"} label={item.enabled ? "Enabled" : "Disabled"}/></TableCell><TableCell className="text-right"><div className="flex justify-end gap-2"><Button size="sm" variant="outline" disabled={busy} onClick={() => openEdit(item)}>Edit</Button>{!item.builtin && <AlertDialog open={deleteTarget?.id === item.id} onOpenChange={(open) => setDeleteTarget(open ? item : null)}><AlertDialogTrigger render={<Button size="sm" variant="outline" disabled={busy}/>}>Delete</AlertDialogTrigger><AlertDialogContent><AlertDialogHeader><AlertDialogTitle>Delete {item.name || item.id}?</AlertDialogTitle><AlertDialogDescription>This removes the runtime from all namespaces. Agents and active runs must stop using it first.</AlertDialogDescription></AlertDialogHeader><AlertDialogFooter><AlertDialogCancel>Cancel</AlertDialogCancel><AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>Delete runtime</AlertDialogAction></AlertDialogFooter></AlertDialogContent></AlertDialog>}</div></TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No runtimes</EmptyTitle><EmptyDescription>Add a runtime before creating agents.</EmptyDescription></EmptyHeader></Empty>}
    <Dialog open={dialogOpen} onOpenChange={setDialogOpen}><DialogContent className="flex max-h-[min(90dvh,52rem)] flex-col overflow-hidden sm:max-w-2xl"><DialogHeader><DialogTitle>{editing ? `Edit ${editing.name || editing.id}` : "Add runtime"}</DialogTitle><DialogDescription>{editing?.builtin ? "You can change the image or turn this runtime on or off." : editing ? "Image, entrypoint and provider are fixed after creation." : "Choose the image agents will run in."}</DialogDescription></DialogHeader><form className="flex min-h-0 flex-1 flex-col" onSubmit={save}><div className="min-h-0 flex-1 overflow-y-auto pr-2"><FieldGroup className="pb-4">
      {!editing && <Field><FieldLabel htmlFor="harness-name">Name</FieldLabel><Input id="harness-name" value={name} onChange={(event) => setName(event.target.value)} required/></Field>}
      {(!editing || editing.builtin) ? <Field><FieldLabel htmlFor="harness-image">Image</FieldLabel><Input id="harness-image" value={image} onChange={(event) => setImage(event.target.value)} placeholder="registry.example.com/agent@sha256:…" required/><FieldDescription>Use a digest-pinned image reference.</FieldDescription></Field> : <Field><FieldLabel>Image</FieldLabel><p className="break-all text-sm text-muted-foreground">{editing.image}</p></Field>}
      {!editing && <Field><FieldLabel htmlFor="harness-entrypoint">Entrypoint</FieldLabel><Input id="harness-entrypoint" value={entrypoint} onChange={(event) => setEntrypoint(event.target.value)} placeholder="/usr/local/bin/buddy-agent"/></Field>}
      {!editing && <Field><FieldLabel htmlFor="harness-provider">Provider</FieldLabel><Select items={{ none: "No fixed provider", openai: "OpenAI compatible", anthropic: "Anthropic compatible" }} value={provider} onValueChange={(value) => { if (value) setProvider(value); }}><SelectTrigger id="harness-provider" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="none">No fixed provider</SelectItem><SelectItem value="openai">OpenAI compatible</SelectItem><SelectItem value="anthropic">Anthropic compatible</SelectItem></SelectGroup></SelectContent></Select></Field>}
      {!editing?.builtin && <Field><FieldLabel htmlFor="harness-workspace">Requires persistent workspace</FieldLabel><Select items={{ true: "Yes", false: "No" }} value={requiresWorkspace} onValueChange={(value) => { if (value) setRequiresWorkspace(value); }}><SelectTrigger id="harness-workspace" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="true">Yes</SelectItem><SelectItem value="false">No</SelectItem></SelectGroup></SelectContent></Select></Field>}
      {!editing?.builtin && <><Field><FieldLabel htmlFor="harness-models">Allowed models</FieldLabel><Textarea id="harness-models" value={modelAllowlist} onChange={(event) => setModelAllowlist(event.target.value)} rows={3}/><FieldDescription>Leave empty to allow any model.</FieldDescription></Field><Field><FieldLabel htmlFor="harness-namespaces">Allowed namespaces</FieldLabel><Textarea id="harness-namespaces" value={allowedNamespaces} onChange={(event) => setAllowedNamespaces(event.target.value)} rows={3}/><FieldDescription>Leave empty to allow any namespace.</FieldDescription></Field></>}
      <Field><FieldLabel htmlFor="harness-enabled">Status</FieldLabel><Select items={{ true: "Enabled", false: "Disabled" }} value={enabled} onValueChange={(value) => { if (value) setEnabled(value); }}><SelectTrigger id="harness-enabled" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="true">Enabled</SelectItem><SelectItem value="false">Disabled</SelectItem></SelectGroup></SelectContent></Select></Field>
      </FieldGroup></div><DialogFooter className="border-t pt-4"><Button type="button" variant="outline" onClick={() => setDialogOpen(false)}>Cancel</Button><Button type="submit" disabled={busy}>{busy ? "Saving…" : editing ? "Save runtime" : "Add runtime"}</Button></DialogFooter></form></DialogContent></Dialog>
  </div>;
}

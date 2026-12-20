"use client";
import { ExportAgent } from "@/components/export-agent";

import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { CredentialName } from "@/components/credential-name";
import { attributionLabel } from "@/lib/credential-label";
import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { inWorkspace } from "./agent-types";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { StatusBadge } from "@/components/status-badge";
import { DotsThreeIcon } from "@phosphor-icons/react";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";

export function AgentsConsole({ canManage = false, canManageNamespace = false, namespace = "", platform = false, userFilter = "", limit = "25" }: { canManage?: boolean; canManageNamespace?: boolean; namespace?: string; platform?: boolean; userFilter?: string; limit?: string }) {
  const [allAgents, setAgents] = useState<Agent[] | null>();

  const [busy, setBusy] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<Agent | null>(null);
  const [exportTarget, setExportTarget] = useState<Agent | null>(null);
  const [cursors, setCursors] = useState([""]);
  const [nextCursor, setNextCursor] = useState("");
  const cursor = cursors.at(-1);
  const refresh = useCallback(async (signal?: AbortSignal) => {
    const query = new URLSearchParams({limit});
    if (namespace) query.set("namespace", namespace);
    if (userFilter) query.set("user", userFilter);
    if (cursor) query.set("cursor", cursor);
    const path = platform ? `admin/agents?${query}` : "agents";
    const response = await gatewayClientFetch(`/api/gateway/${path}`, { cache: "no-store", signal });
    if (!response.ok) throw new Error(await readGatewayError(response));
    const data = await response.json() as { agents?: Agent[]; items?: Agent[]; nextCursor?: string };
    if (signal?.aborted) return;
    setAgents(data.agents ?? data.items ?? []);
    setNextCursor(data.nextCursor ?? "");
  }, [platform, namespace, cursor, userFilter, limit]);
  useEffect(() => {
    const controller = new AbortController();
    Promise.resolve().then(() => refresh(controller.signal)).catch((cause: unknown) => {
      if (controller.signal.aborted) return;
      setAgents(null);
      toast.add({ title: "Could not load agents", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
    return () => controller.abort();
  }, [refresh]);
  async function remove() {
    if (!deleteTarget) return;
    setBusy(true);
    try {
      const response = await fetch(`/api/gateway/agents/${encodeURIComponent(deleteTarget.id)}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || `Delete failed (${response.status})`);
      setDeleteTarget(null); await refresh(); toast.add({ title: "Agent removed or disabled", type: "success" });
    } catch (cause) { toast.add({ title: "Could not delete agent", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }
  const agents = allAgents?.filter(agent => platform
    ? !namespace || agent.ownerNamespace === namespace
    : inWorkspace(agent, namespace)) ?? allAgents;
  const canCreateAgent = !platform && (canManage || canManageNamespace);
  const canManageAgent = (agent: Agent) => !platform && (agent.ownerKind === "namespace" && canManageNamespace && agent.ownerNamespace === namespace);
  return <div className="flex min-w-0 flex-col gap-6">
    {!platform && <header className="flex flex-wrap items-center justify-between gap-3">
      <h1 className="text-3xl font-medium tracking-tight">Agents</h1>
      {canCreateAgent && <Button nativeButton={false} render={<Link href="/agents/new"/>}>Create agent</Button>}
    </header>}
    <AlertDialog open={Boolean(deleteTarget)} onOpenChange={(open) => { if (!open && !busy) setDeleteTarget(null); }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Remove {deleteTarget?.name}?</AlertDialogTitle>
          <AlertDialogDescription>Agents with task history are disabled so you can still review past runs.</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>Keep agent</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>Remove agent</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
    {exportTarget && <ExportAgent agent={exportTarget} open={Boolean(exportTarget)} onOpenChange={(open) => { if (!open) setExportTarget(null); }} />}
    {agents === undefined ? <TableSkeleton label="Loading agents" /> : agents === null ? <LoadError title="Could not load agents" message="Check your connection or retry." onRetry={() => window.location.reload()} /> : agents.length ? <div className="min-w-0 border"><Table className="min-w-[720px]"><TableHeader><TableRow><TableHead>Agent</TableHead>{platform && <TableHead>Namespace</TableHead>}<TableHead>Runtime</TableHead><TableHead>Credential</TableHead><TableHead>Limits</TableHead><TableHead>Status</TableHead>{!platform && <TableHead className="w-12 text-right"><span className="sr-only">Actions</span></TableHead>}</TableRow></TableHeader><TableBody>{agents.map((agent) => <TableRow key={agent.id}><TableCell><div className="flex items-start gap-2.5"><Avatar className="mt-0.5 size-7 shrink-0"><AvatarFallback className="text-xs font-medium">{agent.name.slice(0, 1).toUpperCase()}</AvatarFallback></Avatar><div className="min-w-0"><Link className="font-medium hover:underline" href={`/agents/${encodeURIComponent(agent.id)}`}>{agent.name}</Link><span className="block break-all font-mono text-xs text-muted-foreground">{agent.id}</span>{attributionLabel(agent) && <span className="block text-xs text-muted-foreground">by {attributionLabel(agent)}</span>}</div></div></TableCell>{platform && <TableCell>{agent.ownerNamespace || "Platform"}</TableCell>}<TableCell><span className="inline-flex items-center gap-2"><HarnessIcon id={agent.harnessId}/>{harnessNames[agent.harnessId] || agent.harnessId}</span>{agent.modelName && <span className="mt-1 block text-xs text-muted-foreground">{agent.modelName}</span>}</TableCell><TableCell><CredentialName key="credential" binding={agent} id={agent.credentialId} fallback="Not assigned"/></TableCell><TableCell className="text-muted-foreground">{agent.maxSteps ?? "-"} steps, {agent.timeoutSeconds ?? "-"} sec</TableCell><TableCell><StatusBadge status={agent.enabled === false ? "disabled" : "enabled"} label={agent.enabled === false ? "Disabled" : "Enabled"}/></TableCell>{!platform && <TableCell className="text-right"><DropdownMenu><DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${agent.name}`} />}><DotsThreeIcon weight="bold" /></DropdownMenuTrigger><DropdownMenuContent align="end"><DropdownMenuItem onClick={() => setExportTarget(agent)}>Export YAML</DropdownMenuItem>{canManageAgent(agent) && <><DropdownMenuItem render={<Link href={`/agents/${encodeURIComponent(agent.id)}/edit`} />}>Edit</DropdownMenuItem><DropdownMenuSeparator /><DropdownMenuItem variant="destructive" disabled={busy} onClick={() => setDeleteTarget(agent)}>Remove</DropdownMenuItem></>}</DropdownMenuContent></DropdownMenu></TableCell>}</TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No agents configured</EmptyTitle>{canCreateAgent && <EmptyDescription>Create an agent to run tasks.</EmptyDescription>}</EmptyHeader></Empty>}
  {platform && (nextCursor || cursors.length > 1) && <div className="flex items-center justify-end gap-2">
      <span className="text-sm text-muted-foreground">Page {cursors.length}</span>
      <Button variant="outline" size="sm" disabled={cursors.length === 1 || !allAgents} onClick={() => {setAgents(undefined); setCursors(cursors.slice(0,-1));}}>Previous</Button>
      <Button variant="outline" size="sm" disabled={!nextCursor || !allAgents} onClick={() => {setAgents(undefined); setCursors([...cursors,nextCursor]);}}>Next</Button>
    </div>}
  </div>;
}

"use client";

import { TableSkeleton } from "@/components/loading-content";
import { CredentialName } from "@/components/credential-name";
import { attributionLabel } from "@/lib/credential-label";
import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { HarnessesConsole, type Harness } from "@/app/(console)/agents/harnesses-console";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { StatusBadge } from "@/components/status-badge";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";

export function AgentsConsole({ canManage = false, canManageNamespace = false, namespace = "" }: { canManage?: boolean; canManageNamespace?: boolean; namespace?: string }) {
  const [agents, setAgents] = useState<Agent[] | null>();
  const [harnesses, setHarnesses] = useState<Harness[]>();
  const [busy, setBusy] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<Agent | null>(null);
  const refresh = useCallback(async () => {
    const response = await gatewayClientFetch("/api/gateway/agents", { cache: "no-store" });
    if (!response.ok) throw new Error(await readGatewayError(response));
    const data = await response.json() as { agents?: Agent[]; items?: Agent[] };
    setAgents(data.agents ?? data.items ?? []);
  }, []);
  const refreshHarnesses = useCallback(async () => {
    const response = await gatewayClientFetch("/api/gateway/admin/harnesses", { cache: "no-store" });
    if (!response.ok) throw new Error(await readGatewayError(response));
    const data = await response.json() as { items?: Harness[] };
    setHarnesses(data.items ?? []);
  }, []);
  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/agents", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ agents?: Agent[]; items?: Agent[] }>;
    }).then((data) => { if (current) setAgents(data.agents ?? data.items ?? []); }).catch((cause: unknown) => { if (!current) return; setAgents(null); toast.add({ title: "Could not load agents", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    return () => { current = false; };
  }, []);
  useEffect(() => {
    if (!canManage) return;
    let current = true;
    gatewayClientFetch("/api/gateway/admin/harnesses", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ items?: Harness[] }>;
    }).then((data) => { if (current) setHarnesses(data.items ?? []); }).catch((cause: unknown) => { if (!current) return; setHarnesses([]); toast.add({ title: "Could not load harnesses", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    return () => { current = false; };
  }, [canManage]);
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
  const canCreateAgent = canManage || canManageNamespace;
  const canManageAgent = (agent: Agent) => canManage || (agent.ownerKind === "namespace" && canManageNamespace && agent.ownerNamespace === namespace);
  return <div className="grid gap-8">
    <Card>
      <CardHeader className="flex flex-col items-start justify-between gap-3 sm:flex-row sm:gap-4">
        <div><CardTitle>Agents</CardTitle><CardDescription>{canCreateAgent ? "Create namespace agents from enabled harnesses, then select one for a task." : "Choose an agent when you submit a task."}</CardDescription></div>
        {canCreateAgent && <Button className="w-full sm:w-auto" nativeButton={false} render={<Link href="/agents/new"/>} disabled={canManage && !harnesses?.some((item) => item.enabled)}>Create agent</Button>}
      </CardHeader>
      <CardContent>
        {agents === undefined ? <TableSkeleton label="Loading agents" /> : agents === null ? <Button variant="outline" onClick={() => window.location.reload()}>Retry loading agents</Button> : agents.length ? <div className="overflow-x-auto"><Table className="min-w-[720px]"><TableHeader><TableRow><TableHead>Agent</TableHead><TableHead>Runtime</TableHead><TableHead>Credential</TableHead><TableHead>Limits</TableHead><TableHead>Status</TableHead><TableHead className="text-right">Manage</TableHead></TableRow></TableHeader><TableBody>{agents.map((agent) => <TableRow key={agent.id}><TableCell><Link className="font-medium hover:underline" href={`/agents/${encodeURIComponent(agent.id)}`}>{agent.name}</Link><span className="block break-all font-mono text-xs text-muted-foreground">{agent.id}</span>{attributionLabel(agent) && <span className="block text-xs text-muted-foreground">by {attributionLabel(agent)}</span>}</TableCell><TableCell><span className="inline-flex items-center gap-2"><HarnessIcon id={agent.harnessId}/>{harnessNames[agent.harnessId] || agent.harnessId}</span>{agent.modelName && <span className="mt-1 block text-xs text-muted-foreground">{agent.modelName}</span>}</TableCell><TableCell><CredentialName key="credential" binding={agent} id={agent.credentialId} fallback="Not assigned"/></TableCell><TableCell className="text-muted-foreground">{agent.maxSteps ?? "-"} steps · {agent.timeoutSeconds ?? "-"} sec</TableCell><TableCell><StatusBadge status={agent.enabled === false ? "disabled" : "enabled"} label={agent.enabled === false ? "Disabled" : "Enabled"}/></TableCell><TableCell><div className="flex justify-end gap-2">{canManageAgent(agent) && <><Button variant="outline" size="sm" nativeButton={false} render={<Link href={`/agents/${encodeURIComponent(agent.id)}/edit`}/>}>Edit</Button><AlertDialog open={deleteTarget?.id === agent.id} onOpenChange={(open) => setDeleteTarget(open ? agent : null)}><AlertDialogTrigger render={<Button variant="destructive" size="sm" disabled={busy}/>}>Delete</AlertDialogTrigger><AlertDialogContent><AlertDialogHeader><AlertDialogTitle>Remove {agent.name}?</AlertDialogTitle><AlertDialogDescription>If this agent has task history, it will be disabled instead of removed.</AlertDialogDescription></AlertDialogHeader><AlertDialogFooter><AlertDialogCancel>Keep agent</AlertDialogCancel><AlertDialogAction onClick={() => void remove()}>Remove agent</AlertDialogAction></AlertDialogFooter></AlertDialogContent></AlertDialog></>}</div></TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No agents configured</EmptyTitle><EmptyDescription>Create an agent to make it available for task runs.</EmptyDescription></EmptyHeader></Empty>}
      </CardContent>
    </Card>
    {canManage && <Collapsible>
      <div className="flex flex-wrap items-center justify-between gap-4 border-y py-4">
        <div><h2 className="text-sm font-medium">Runtime harnesses <span className="ml-1 font-mono text-xs text-muted-foreground">{harnesses?.length}</span></h2><p className="mt-1 text-sm text-muted-foreground">Manage the runtimes agents can use.</p></div>
        <CollapsibleTrigger render={<Button variant="outline" size="sm"/>}>Manage harnesses</CollapsibleTrigger>
      </div>
      <CollapsibleContent className="pt-4">{harnesses ? <HarnessesConsole harnesses={harnesses} refresh={refreshHarnesses}/> : <TableSkeleton label="Loading harnesses" />}</CollapsibleContent>
    </Collapsible>}
  </div>;
}

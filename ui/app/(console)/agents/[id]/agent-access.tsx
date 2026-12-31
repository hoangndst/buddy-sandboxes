"use client";

import { useCallback, useEffect, useState, type ReactNode } from "react";
import { useTabState } from "@/hooks/use-query-state";
import { agentTabs } from "@/lib/query-state";
import Link from "next/link";
import { PlugsIcon, PlusIcon, TrashIcon } from "@phosphor-icons/react";
import { BindingDialog } from "@/components/connector-bindings";
import { ConnectorIcon } from "@/components/connector-icon";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { StatusBadge } from "@/components/status-badge";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { apiGet, apiSend, errorMessage } from "@/lib/api-client";
import { connectorHref, connectorLabel, kindLabel, policySummary, type Connector, type ConnectorBinding } from "@/lib/connector-types";
import { AgentMemories } from "./agent-memories";
import { AgentSkills } from "./agent-skills";

export function AgentAccessTabs({ agentId, canManage, overview }: { agentId: string; canManage: boolean; overview: ReactNode }) {
  const [tab, setTab] = useTabState(agentTabs, "overview");
  const [connectors, setConnectors] = useState<Connector[]>();
  const [loadedBindings, setBindings] = useState<ConnectorBinding[]>();
  const bindings = loadedBindings ?? [];
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(false);
  const [pending, setPending] = useState<string>();

  // Bindings load up front for the tab count. Connector details wait until a tab shows them.
  const refresh = useCallback(async (signal?: AbortSignal) => {
    const query = new URLSearchParams({ targetType: "agent", targetId: agentId });
    const bindingBody = await apiGet<{ bindings: ConnectorBinding[] | null }>(`connector-bindings?${query}`, signal);
    if (signal?.aborted) return;
    setBindings((bindingBody.bindings ?? []).filter((binding) => binding.targetType === "agent" && binding.targetId === agentId));
    setError("");
  }, [agentId]);

  const loadConnectors = useCallback(async (signal?: AbortSignal) => {
    const body = await apiGet<{ connectors: Connector[] | null }>("connectors", signal);
    if (signal?.aborted) return;
    setConnectors(body.connectors ?? []);
  }, []);
  const needsConnectors = !connectors && (tab === "connectors" || (tab === "skills" && bindings.length > 0));
  useEffect(() => {
    if (!needsConnectors) return;
    const controller = new AbortController();
    void Promise.resolve().then(() => loadConnectors(controller.signal)).catch((cause) => { if (!controller.signal.aborted) setError(errorMessage(cause)); });
    return () => controller.abort();
  }, [needsConnectors, loadConnectors]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => { if (!controller.signal.aborted) setError(errorMessage(cause)); });
    return () => controller.abort();
  }, [refresh]);

  async function remove(id: string) {
    setPending(id);
    try {
      await apiSend(`connector-bindings/${encodeURIComponent(id)}`, "DELETE");
      setBindings((current) => current?.filter((binding) => binding.id !== id));
      toast.add({ title: "Connector removed", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not remove connector", description: errorMessage(cause), type: "error" });
    } finally {
      setPending(undefined);
    }
  }

  const byId = new Map((connectors ?? []).map((connector) => [connector.id, connector]));
  const activeSlugs = bindings.map((binding) => byId.get(binding.connectorId)).filter((connector) => connector?.enabled).map((connector) => connector!.slug);

  return (
    <Tabs value={tab} onValueChange={setTab}>
      <TabsList variant="page" className="max-sm:gap-2 max-sm:*:px-1">
        <TabsTrigger className="flex-none shrink-0" value="overview">Overview</TabsTrigger>
        <TabsTrigger className="flex-none shrink-0" value="connectors">
          Connectors
          {loadedBindings && <span className="font-mono tabular-nums text-muted-foreground">{bindings.length}</span>}
        </TabsTrigger>
        <TabsTrigger className="flex-none shrink-0" value="skills">Skills</TabsTrigger>
        <TabsTrigger className="flex-none shrink-0" value="memories">Memories</TabsTrigger>
      </TabsList>
      <TabsContent retain value="overview" className="flex min-w-0 flex-col gap-6 pt-5">{overview}</TabsContent>
      <TabsContent value="connectors" className="flex flex-col gap-4 pt-5">
        {error ? (
          <LoadError title="Could not load connectors" message={error} onRetry={() => void Promise.all([refresh(), loadConnectors()]).catch((cause) => setError(errorMessage(cause)))} />
        ) : connectors === undefined || loadedBindings === undefined ? (
          <TableSkeleton label="Loading agent connectors" rows={2} />
        ) : bindings.length === 0 ? (
          <Empty className="border">
            <EmptyHeader><EmptyMedia variant="icon"><PlugsIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No connectors</EmptyTitle></EmptyHeader>
            {canManage && (
              <EmptyContent>
                {connectors.length
                  ? <Button variant="outline" onClick={() => setAdding(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add connector</Button>
                  : <Button variant="outline" nativeButton={false} render={<Link href="/connectors" />}>Browse connectors</Button>}
              </EmptyContent>
            )}
          </Empty>
        ) : (
          <>
            {canManage && (
              <Button variant="outline" size="sm" className="self-end" onClick={() => setAdding(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add connector</Button>
            )}
            <div className="@container min-w-0 overflow-x-auto rounded-lg border">
              <Table className="table-fixed" aria-label="Agent connectors">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-full min-w-0">Connector</TableHead>
                    <TableHead className="hidden w-20 @xl:table-cell">Kind</TableHead>
                    <TableHead className="hidden w-32 @md:table-cell">Access</TableHead>
                    <TableHead className="w-28">Status</TableHead>
                    {canManage && <TableHead className="w-14"><span className="sr-only">Actions</span></TableHead>}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {bindings.map((binding) => {
                    const connector = byId.get(binding.connectorId);
                    const label = connector ? connectorLabel(connector) : binding.connectorSlug;
                    const access = connector ? policySummary(connector.kind, binding) : "-";
                    return (
                      <TableRow key={binding.id}>
                        <TableCell className="min-w-0 whitespace-normal">
                          <div className="flex min-w-0 items-center gap-3">
                            <ConnectorIcon iconKey={connector?.iconKey} iconUrl={connector?.iconUrl} size="sm" />
                            <div className="min-w-0">
                              <Link prefetch={false} className="block truncate font-medium hover:underline" href={connectorHref(binding.connectorSlug)}>{label}</Link>
                              <span className="hidden truncate font-mono text-muted-foreground @md:block">{binding.connectorSlug}</span>
                              <span className="block truncate text-muted-foreground @md:hidden">{access}</span>
                            </div>
                          </div>
                        </TableCell>
                        <TableCell className="hidden @xl:table-cell">{connector ? kindLabel(connector.kind) : "-"}</TableCell>
                        <TableCell className="hidden truncate text-muted-foreground @md:table-cell">{access}</TableCell>
                        <TableCell>{connector && <StatusBadge status={connector.enabled ? "enabled" : "disabled"} />}</TableCell>
                        {canManage && (
                          <TableCell className="text-right">
                            <Button variant="ghost" size="icon-sm" aria-label={`Remove ${label}`} disabled={pending === binding.id} onClick={() => void remove(binding.id)}>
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
        {adding && connectors && (
          <BindingDialog open onOpenChange={setAdding} connectors={connectors} fixedTarget={{ type: "agent", id: agentId }} existing={bindings} onCreated={() => refresh()} />
        )}
      </TabsContent>
      <TabsContent value="skills" className="pt-5" retain>
        <AgentSkills agentId={agentId} canManage={canManage} connectorSlugs={activeSlugs} />
      </TabsContent>
      <TabsContent value="memories" className="min-w-0 pt-5" retain>
        <AgentMemories agentId={agentId} canManage={canManage} />
      </TabsContent>
    </Tabs>
  );
}

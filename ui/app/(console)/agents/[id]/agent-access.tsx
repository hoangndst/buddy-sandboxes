"use client";

import { useCallback, useEffect, useState, type ReactNode } from "react";
import Link from "next/link";
import { PlusIcon, TrashIcon } from "@phosphor-icons/react";
import { BindingDialog } from "@/components/connector-bindings";
import { ConnectorIcon } from "@/components/connector-icon";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { StatusBadge } from "@/components/status-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { connectorGet, connectorSend, errorMessage } from "@/lib/connector-client";
import { connectorHref, connectorLabel, kindLabel, policySummary, type Connector, type ConnectorBinding } from "@/lib/connector-types";
import { AgentSkills } from "./agent-skills";

export function AgentAccessTabs({ agentId, agentName, canManage, overview }: { agentId: string; agentName: string; canManage: boolean; overview: ReactNode }) {
  const [tab, setTab] = useState("overview");
  const [connectors, setConnectors] = useState<Connector[]>();
  const [bindings, setBindings] = useState<ConnectorBinding[]>([]);
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(false);
  const [pending, setPending] = useState<string>();

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const query = new URLSearchParams({ targetType: "agent", targetId: agentId });
    const [connectorBody, bindingBody] = await Promise.all([
      connectorGet<{ connectors: Connector[] | null }>("connectors", signal),
      connectorGet<{ bindings: ConnectorBinding[] | null }>(`connector-bindings?${query}`, signal),
    ]);
    if (signal?.aborted) return;
    setConnectors(connectorBody.connectors ?? []);
    setBindings((bindingBody.bindings ?? []).filter((binding) => binding.targetType === "agent" && binding.targetId === agentId));
    setError("");
  }, [agentId]);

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
      await connectorSend(`connector-bindings/${encodeURIComponent(id)}`, "DELETE");
      setBindings((current) => current.filter((binding) => binding.id !== id));
      toast.add({ title: "Connector removed from agent", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not remove connector", description: errorMessage(cause), type: "error" });
    } finally {
      setPending(undefined);
    }
  }

  const byId = new Map((connectors ?? []).map((connector) => [connector.id, connector]));
  const activeSlugs = bindings.map((binding) => byId.get(binding.connectorId)).filter((connector) => connector?.enabled).map((connector) => connector!.slug);

  return (
    <Tabs value={tab} onValueChange={(next) => { if (next) setTab(next); }}>
      <TabsList variant="line" className="no-scrollbar w-full max-w-full justify-start overflow-x-auto">
        <TabsTrigger className="flex-none shrink-0" value="overview">Overview</TabsTrigger>
        <TabsTrigger className="flex-none shrink-0" value="connectors">
          Connectors
          {connectors && <span className="font-mono tabular-nums text-muted-foreground">{bindings.length}</span>}
        </TabsTrigger>
        <TabsTrigger className="flex-none shrink-0" value="skills">Skills</TabsTrigger>
      </TabsList>
      <TabsContent value="overview" className="flex min-w-0 flex-col gap-6 pt-5">{overview}</TabsContent>
      <TabsContent value="connectors" className="pt-5">
        <Card>
          <CardHeader className="max-sm:grid-cols-1">
            <CardTitle>Connectors</CardTitle>
            <CardDescription>Bound connectors are available to this agent&apos;s runs, and the agent discovers their tools at runtime.</CardDescription>
            <CardAction className="flex flex-wrap items-center gap-2 max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-3 max-sm:justify-self-start">
              <Button variant="ghost" size="sm" nativeButton={false} render={<Link href="/connectors" />}>View all connectors</Button>
              {canManage && bindings.length > 0 && (
                <Button variant="outline" size="sm" onClick={() => setAdding(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add connector</Button>
              )}
            </CardAction>
          </CardHeader>
          <CardContent>
            {error ? (
              <LoadError title="Could not load connectors" message={error} onRetry={() => void refresh().catch((cause) => setError(errorMessage(cause)))} />
            ) : connectors === undefined ? (
              <TableSkeleton label="Loading agent connectors" rows={2} />
            ) : bindings.length === 0 ? (
              <Empty className="border">
                <EmptyHeader>
                  <EmptyTitle>No connectors for this agent</EmptyTitle>
                  <EmptyDescription>{connectors.length ? "Bind a connector to give this agent scoped access." : "This namespace has no connectors yet."}</EmptyDescription>
                </EmptyHeader>
                {canManage && (
                  <EmptyContent>
                    {connectors.length
                      ? <Button variant="outline" onClick={() => setAdding(true)}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add connector</Button>
                      : <Button variant="outline" nativeButton={false} render={<Link href="/connectors" />}>Browse connectors</Button>}
                  </EmptyContent>
                )}
              </Empty>
            ) : (
              <div className="min-w-0 overflow-x-auto border">
                <Table className="table-fixed" aria-label="Agent connectors">
                  <TableHeader>
                    <TableRow>
                      <TableHead className="w-full min-w-0">Connector</TableHead>
                      <TableHead className="hidden w-36 sm:table-cell">Access</TableHead>
                      <TableHead className="hidden w-28 md:table-cell">Status</TableHead>
                      {canManage && <TableHead className="w-12"><span className="sr-only">Actions</span></TableHead>}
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
                                <div className="flex min-w-0 items-center gap-2">
                                  <Link className="truncate font-medium hover:underline" href={connectorHref(binding.connectorSlug)}>{label}</Link>
                                  {connector && <Badge variant="outline">{kindLabel(connector.kind)}</Badge>}
                                </div>
                                <span className="block text-muted-foreground sm:hidden">{access}</span>
                              </div>
                            </div>
                          </TableCell>
                          <TableCell className="hidden truncate text-muted-foreground sm:table-cell">{access}</TableCell>
                          <TableCell className="hidden md:table-cell">{connector && <StatusBadge status={connector.enabled ? "enabled" : "disabled"} />}</TableCell>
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
            )}
          </CardContent>
        </Card>
        {adding && connectors && (
          <BindingDialog open onOpenChange={setAdding} connectors={connectors} fixedTarget={{ type: "agent", id: agentId, label: agentName }} existing={bindings} onCreated={() => refresh()} />
        )}
      </TabsContent>
      <TabsContent value="skills" className="pt-5">
        <AgentSkills agentId={agentId} canManage={canManage} connectorSlugs={activeSlugs} />
      </TabsContent>
    </Tabs>
  );
}

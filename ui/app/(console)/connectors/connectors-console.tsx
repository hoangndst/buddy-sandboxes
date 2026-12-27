"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { PlugsIcon, PlusIcon } from "@phosphor-icons/react";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { StatusBadge } from "@/components/status-badge";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { connectorGet, connectorSend } from "@/lib/connector-client";
import { authTypeLabel, connectorLabel, kindLabel, type Connector, type ConnectorCatalogItem } from "@/lib/connector-types";
import { CatalogEditorDialog, CatalogImportDialog } from "./catalog-admin";
import { ConnectorAudit } from "./connector-audit";
import { MagnifyingGlassIcon } from "@phosphor-icons/react";

export function ConnectorsConsole({
  canManageNamespace,
  platformAdmin,
}: {
  canManageNamespace: boolean;
  platformAdmin: boolean;
}) {
  const [tab, setTab] = useState("catalog");
  const [catalog, setCatalog] = useState<ConnectorCatalogItem[]>();
  const [connectors, setConnectors] = useState<Connector[]>();
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [kind, setKind] = useState("all");
  const [createOpen, setCreateOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [editing, setEditing] = useState<ConnectorCatalogItem>();
  const [deleting, setDeleting] = useState<ConnectorCatalogItem>();
  const [busySlug, setBusySlug] = useState<string>();

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [catalogBody, connectorBody] = await Promise.all([
      connectorGet<{ items: ConnectorCatalogItem[] | null }>("connector-catalog", signal),
      connectorGet<{ connectors: Connector[] | null }>("connectors", signal),
    ]);
    if (signal?.aborted) return;
    setCatalog(catalogBody.items ?? []);
    setConnectors(connectorBody.connectors ?? []);
    setError("");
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

  const connectedByCatalog = useMemo(() => {
    const map = new Map<string, Connector>();
    for (const connector of connectors ?? []) {
      if (connector.catalogSlug) map.set(connector.catalogSlug, connector);
      map.set(connector.slug, connector);
    }
    return map;
  }, [connectors]);

  const visibleCatalog = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return (catalog ?? [])
      .filter((item) => kind === "all" || item.kind === kind)
      .filter((item) => !needle || item.displayName.toLowerCase().includes(needle) || item.slug.includes(needle) || (item.description ?? "").toLowerCase().includes(needle) || item.category.toLowerCase().includes(needle));
  }, [catalog, query, kind]);

  async function syncTemplate(item: ConnectorCatalogItem) {
    setBusySlug(item.slug);
    try {
      const result = await connectorSend<{ updated?: boolean; currentSha?: string }>(`admin/connector-catalog/${encodeURIComponent(item.slug)}/sync`, "POST", {});
      toast.add({ title: result?.updated ? "Plugin synced" : "Plugin already current", type: "success" });
      await refresh();
    } catch (cause) {
      toast.add({ title: "Could not sync plugin", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setBusySlug(undefined);
    }
  }

  async function removeTemplate() {
    if (!deleting) return;
    setBusySlug(deleting.slug);
    try {
      await connectorSend(`admin/connector-catalog/${encodeURIComponent(deleting.slug)}`, "DELETE");
      toast.add({ title: "Catalog template deleted", type: "success" });
      setDeleting(undefined);
      await refresh();
    } catch (cause) {
      toast.add({ title: "Could not delete template", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setBusySlug(undefined);
    }
  }

  return (
    <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
      <header className="flex flex-wrap items-end justify-between gap-4">
        <div className="flex min-w-0 flex-col gap-2">
          <h1 className="text-3xl font-medium tracking-tight">Connectors</h1>
          <p className="text-sm text-muted-foreground">Connect apps for this namespace. Agents can use a connector only after you bind it.</p>
        </div>
        <div className="flex flex-wrap gap-2">
          {platformAdmin && (
            <>
              <Button variant="outline" onClick={() => setImportOpen(true)}>Import Git plugin</Button>
              <Button variant="outline" onClick={() => { setEditing(undefined); setCreateOpen(true); }}>Create template</Button>
            </>
          )}
          {canManageNamespace && (
            <Button nativeButton={false} render={<Link href="/connectors/new" />}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              Custom connector
            </Button>
          )}
        </div>
      </header>

      {error ? (
        <LoadError title="Could not load connectors" message={error} onRetry={() => void refresh().catch((cause) => setError(cause instanceof Error ? cause.message : String(cause)))} />
      ) : (
        <Tabs value={tab} onValueChange={(next) => { if (next) setTab(next); }}>
          <TabsList>
            <TabsTrigger value="catalog">Catalog</TabsTrigger>
            <TabsTrigger value="connected">Connected</TabsTrigger>
            <TabsTrigger value="activity">Activity</TabsTrigger>
          </TabsList>
          <TabsContent value="catalog" className="flex flex-col gap-4 pt-4">
            <div className="flex flex-wrap items-center gap-3">
              <InputGroup className="w-full sm:max-w-xs">
                <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
                <InputGroupInput type="search" aria-label="Search catalog" placeholder="Search catalog" value={query} onChange={(event) => setQuery(event.target.value)} />
              </InputGroup>
              <ToggleGroup aria-label="Filter by kind" value={[kind]} onValueChange={(values) => { const next = values[0]; if (next) setKind(next); }} variant="outline" size="sm" spacing={0}>
                <ToggleGroupItem value="all">All</ToggleGroupItem>
                <ToggleGroupItem value="http">HTTP</ToggleGroupItem>
                <ToggleGroupItem value="mcp">MCP</ToggleGroupItem>
              </ToggleGroup>
            </div>
            {catalog === undefined ? (
              <TableSkeleton label="Loading catalog" />
            ) : visibleCatalog.length === 0 ? (
              <Empty className="border">
                <EmptyHeader>
                  <EmptyTitle>{catalog.length === 0 ? "No catalog templates" : "No matching templates"}</EmptyTitle>
                  <EmptyDescription>
                    {catalog.length === 0
                      ? platformAdmin
                        ? "Create a template or import a Git plugin to publish an app."
                        : "No apps are published yet. Ask a platform admin to add catalog templates."
                      : "Try a different search or kind filter."}
                  </EmptyDescription>
                </EmptyHeader>
                {catalog.length === 0 && canManageNamespace && (
                  <EmptyContent>
                    <Button nativeButton={false} render={<Link href="/connectors/new" />}>Custom connector</Button>
                  </EmptyContent>
                )}
              </Empty>
            ) : (
              <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
                {visibleCatalog.map((item) => {
                  const connected = connectedByCatalog.get(item.slug);
                  return (
                    <Card key={item.id} className="min-w-0">
                      <CardHeader>
                        <div className="flex items-start gap-3">
                          {item.iconUrl ? (
                            // Catalog icons are remote URLs from the API.
                            // eslint-disable-next-line @next/next/no-img-element
                            <img src={item.iconUrl} alt="" className="size-8 shrink-0 object-contain" />
                          ) : (
                            <PlugsIcon className="size-8 shrink-0 text-muted-foreground" aria-hidden="true" />
                          )}
                          <div className="min-w-0">
                            <CardTitle className="wrap-anywhere">{item.displayName}</CardTitle>
                            <CardDescription className="wrap-anywhere">{item.category}</CardDescription>
                          </div>
                        </div>
                      </CardHeader>
                      <CardContent className="flex flex-col gap-3">
                        <p className="text-sm text-muted-foreground">{item.description || "No description."}</p>
                        <div className="flex flex-wrap gap-1">
                          <Badge variant="outline">{kindLabel(item.kind)}</Badge>
                          <Badge variant="secondary">{authTypeLabel(item.defaultAuthType)}</Badge>
                          {item.plugin?.version && <Badge variant="outline">{item.plugin.version}</Badge>}
                          {item.plugin?.commitSha && <Badge variant="muted" className="font-mono">{item.plugin.commitSha.slice(0, 7)}</Badge>}
                          {item.builtIn && <Badge variant="outline">Built in</Badge>}
                        </div>
                      </CardContent>
                      <CardFooter className="flex flex-wrap gap-2">
                        {connected ? (
                          <Button variant="outline" nativeButton={false} render={<Link href={`/connectors/${encodeURIComponent(connected.slug)}`} />}>Open connector</Button>
                        ) : canManageNamespace ? (
                          <Button nativeButton={false} render={<Link href={`/connectors/new?catalog=${encodeURIComponent(item.slug)}`} />}>Connect</Button>
                        ) : (
                          <Button variant="outline" disabled>Connect</Button>
                        )}
                        {platformAdmin && (
                          <>
                            <Button variant="ghost" size="sm" onClick={() => { setEditing(item); setCreateOpen(true); }}>Edit</Button>
                            {item.plugin && (
                              <Button variant="ghost" size="sm" disabled={busySlug === item.slug} onClick={() => void syncTemplate(item)}>Sync</Button>
                            )}
                            {!item.builtIn && (
                              <Button variant="ghost" size="sm" onClick={() => setDeleting(item)}>Delete</Button>
                            )}
                          </>
                        )}
                      </CardFooter>
                    </Card>
                  );
                })}
              </div>
            )}
          </TabsContent>
          <TabsContent value="connected" className="pt-4">
            {connectors === undefined ? (
              <TableSkeleton label="Loading connected apps" />
            ) : connectors.length === 0 ? (
              <Empty className="border">
                <EmptyHeader>
                  <EmptyTitle>No connectors in this namespace</EmptyTitle>
                  <EmptyDescription>Connect a catalog app or create a custom connector.</EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : (
              <div className="min-w-0 overflow-x-auto border">
                <Table className="table-fixed" aria-label="Connected connectors">
                  <TableHeader>
                    <TableRow>
                      <TableHead className="w-full min-w-0">Connector</TableHead>
                      <TableHead className="w-20">Kind</TableHead>
                      <TableHead className="hidden w-40 lg:table-cell">Catalog</TableHead>
                      <TableHead className="w-24">Status</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {connectors.map((connector) => (
                      <TableRow key={connector.id}>
                        <TableCell className="min-w-0 whitespace-normal">
                          <Link className="block wrap-anywhere font-medium hover:underline" href={`/connectors/${encodeURIComponent(connector.slug)}`}>
                            {connectorLabel(connector)}
                          </Link>
                          <span className="block truncate font-mono text-xs text-muted-foreground">{connector.slug}</span>
                        </TableCell>
                        <TableCell>{kindLabel(connector.kind)}</TableCell>
                        <TableCell className="hidden truncate font-mono text-muted-foreground lg:table-cell">{connector.catalogSlug || "-"}</TableCell>
                        <TableCell>
                          <StatusBadge status={connector.enabled ? "enabled" : "disabled"} label={connector.enabled ? "Enabled" : "Disabled"} />
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
          </TabsContent>
          <TabsContent value="activity" className="pt-4">
            <ConnectorAudit connectors={connectors ?? []} />
          </TabsContent>
        </Tabs>
      )}

      {platformAdmin && (
        <>
          <CatalogEditorDialog open={createOpen} item={editing} onOpenChange={setCreateOpen} onSaved={() => void refresh()} />
          <CatalogImportDialog open={importOpen} onOpenChange={setImportOpen} onSaved={() => void refresh()} />
          <AlertDialog open={Boolean(deleting)} onOpenChange={(open) => { if (!open) setDeleting(undefined); }}>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Delete {deleting?.displayName}?</AlertDialogTitle>
                <AlertDialogDescription>Existing namespace connectors keep working. The catalog slug is cleared on those connectors.</AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction variant="destructive" onClick={() => void removeTemplate()}>Delete template</AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </>
      )}
    </div>
  );
}

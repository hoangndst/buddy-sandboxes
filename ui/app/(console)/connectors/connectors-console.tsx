"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { ArrowSquareOutIcon, ArrowsClockwiseIcon, DotsThreeIcon, GitBranchIcon, MagnifyingGlassIcon, PencilSimpleIcon, PlusIcon } from "@phosphor-icons/react";
import { OAuthStatusBadge, OptionSelect } from "@/components/connector-controls";
import { ConnectorIcon } from "@/components/connector-icon";
import { RuleList, ToolRuleList } from "@/components/connector-policy";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { StatusBadge } from "@/components/status-badge";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { connectorGet, connectorSend, errorMessage } from "@/lib/connector-client";
import { authTypeLabel, connectorHref, connectorLabel, kindLabel, policySummary, shortSha, type Connector, type ConnectorCatalogItem, type ConnectorCredential } from "@/lib/connector-types";
import { CatalogEditorSheet, CatalogImportDialog, CatalogSyncDialog } from "./catalog-admin";
import { ConnectorAudit } from "./connector-audit";

const ALL = "__all__";

function ConnectAction({ item, connected, canManage, size }: { item: ConnectorCatalogItem; connected?: Connector; canManage: boolean; size?: "default" | "sm" }) {
  if (connected) return <Button variant="outline" size={size} nativeButton={false} render={<Link href={connectorHref(connected.slug)} />}>Open</Button>;
  if (!canManage) return null;
  return <Button size={size} nativeButton={false} render={<Link href={`/connectors/new?catalog=${encodeURIComponent(item.slug)}`} />}>Connect</Button>;
}

function CatalogBadges({ item, connected }: { item: ConnectorCatalogItem; connected?: Connector }) {
  return (
    <div className="flex flex-wrap gap-1">
      <Badge variant="outline">{kindLabel(item.kind)}</Badge>
      {item.plugin?.version && <Badge variant="secondary" className="font-mono">v{item.plugin.version.replace(/^v/, "")}</Badge>}
      {item.plugin?.commitSha && <Badge variant="muted" className="font-mono" title={item.plugin.commitSha}>{shortSha(item.plugin.commitSha)}</Badge>}
      {item.builtIn && <Badge variant="muted">Built in</Badge>}
      {connected && <StatusBadge status="connected" />}
    </div>
  );
}

function CatalogDetailDialog({
  item,
  connected,
  canManage,
  platformAdmin,
  onClose,
  onEdit,
  onSync,
}: {
  item: ConnectorCatalogItem;
  connected?: Connector;
  canManage: boolean;
  platformAdmin: boolean;
  onClose: () => void;
  onEdit: () => void;
  onSync: () => void;
}) {
  const rows: [string, React.ReactNode][] = [
    ["Slug", <span key="slug" className="font-mono">{item.slug}</span>],
    ["Category", item.category || "-"],
    ["Upstream", <span key="url" className="font-mono">{item.defaultUpstreamUrl || "Not set"}</span>],
    ["Default auth", authTypeLabel(item.defaultAuthType)],
  ];
  if (item.defaultHeaderName) rows.push(["Header", <span key="h" className="font-mono">{item.defaultHeaderName}</span>]);
  if (item.defaultQueryParam) rows.push(["Query parameter", <span key="q" className="font-mono">{item.defaultQueryParam}</span>]);
  if (item.plugin) {
    rows.push(["Repository", item.plugin.sourceRepo.startsWith("https://")
      ? <a key="repo" href={item.plugin.sourceRepo} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 font-mono hover:underline">{item.plugin.sourceRepo}<ArrowSquareOutIcon className="size-3 shrink-0" aria-hidden="true" /></a>
      : <span key="repo" className="font-mono">{item.plugin.sourceRepo}</span>]);
    rows.push(["Commit", <span key="sha" className="font-mono">{item.plugin.commitSha}</span>]);
    if (item.plugin.subpath) rows.push(["Subpath", <span key="sub" className="font-mono">{item.plugin.subpath}</span>]);
    if (item.plugin.importedAt) rows.push(["Imported", <RelativeTime key="imp" value={item.plugin.importedAt} />]);
  }
  const rules = item.suggestedRules ?? [];
  const tools = item.suggestedAllowedTools ?? [];

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-xl">
        <DialogHeader className="flex-row items-start gap-3 pr-8">
          <ConnectorIcon iconKey={item.iconKey} iconUrl={item.iconUrl} size="lg" />
          <div className="flex min-w-0 flex-col gap-2">
            <DialogTitle className="wrap-anywhere text-base">{item.displayName}</DialogTitle>
            <CatalogBadges item={item} connected={connected} />
          </div>
        </DialogHeader>
        <DialogDescription className="text-sm">{item.description || "No description."}</DialogDescription>
        <Separator />
        <dl className="flex flex-col gap-3">
          {rows.map(([label, value]) => (
            <div key={label} className="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between sm:gap-4">
              <dt className="shrink-0 text-muted-foreground">{label}</dt>
              <dd className="min-w-0 wrap-anywhere sm:text-right">{value}</dd>
            </div>
          ))}
        </dl>
        {item.kind === "mcp" && tools.length > 0 && (
          <div className="flex flex-col gap-2"><p className="font-medium">Suggested tools</p><ToolRuleList rules={tools} /></div>
        )}
        {item.kind !== "mcp" && rules.length > 0 && (
          <div className="flex flex-col gap-2"><p className="font-medium">Suggested rules</p><RuleList rules={rules} /></div>
        )}
        {!canManage && !connected && <p className="text-muted-foreground">A namespace owner or admin can connect this app.</p>}
        <DialogFooter className="border-t pt-4 sm:justify-between">
          <div className="flex flex-wrap gap-2">
            {platformAdmin && (
              <>
                <Button variant="outline" onClick={onEdit}><PencilSimpleIcon data-icon="inline-start" aria-hidden="true" />Edit</Button>
                {item.plugin && <Button variant="outline" onClick={onSync}><ArrowsClockwiseIcon data-icon="inline-start" aria-hidden="true" />Sync</Button>}
              </>
            )}
          </div>
          <ConnectAction item={item} connected={connected} canManage={canManage} />
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function ConnectorsConsole({ canManageNamespace, platformAdmin }: { canManageNamespace: boolean; platformAdmin: boolean }) {
  const [tab, setTab] = useState("catalog");
  const [catalog, setCatalog] = useState<ConnectorCatalogItem[]>();
  const [connectors, setConnectors] = useState<Connector[]>();
  const [credentials, setCredentials] = useState<ConnectorCredential[]>([]);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [kind, setKind] = useState("all");
  const [category, setCategory] = useState(ALL);
  const [viewing, setViewing] = useState<ConnectorCatalogItem>();
  const [editor, setEditor] = useState<{ item?: ConnectorCatalogItem }>();
  const [importOpen, setImportOpen] = useState(false);
  const [syncing, setSyncing] = useState<ConnectorCatalogItem>();
  const [deleting, setDeleting] = useState<ConnectorCatalogItem>();

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [catalogBody, connectorBody, credentialBody] = await Promise.all([
      connectorGet<{ items: ConnectorCatalogItem[] | null }>("connector-catalog", signal),
      connectorGet<{ connectors: Connector[] | null }>("connectors", signal),
      connectorGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", signal).catch(() => ({ credentials: [] })),
    ]);
    if (signal?.aborted) return;
    setCatalog(catalogBody.items ?? []);
    setConnectors(connectorBody.connectors ?? []);
    setCredentials(credentialBody.credentials ?? []);
    setError("");
  }, []);

  const reload = useCallback(() => { void refresh().catch((cause) => setError(errorMessage(cause))); }, [refresh]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => { if (!controller.signal.aborted) setError(errorMessage(cause)); });
    return () => controller.abort();
  }, [refresh]);

  const connectedByCatalog = useMemo(() => {
    const map = new Map<string, Connector>();
    for (const connector of connectors ?? []) if (connector.catalogSlug) map.set(connector.catalogSlug, connector);
    return map;
  }, [connectors]);

  const categories = useMemo(() => [...new Set((catalog ?? []).map((item) => item.category).filter(Boolean))].sort(), [catalog]);

  const visibleCatalog = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return (catalog ?? [])
      .filter((item) => kind === "all" || item.kind === kind)
      .filter((item) => category === ALL || item.category === category)
      .filter((item) => !needle || [item.displayName, item.slug, item.description, item.category].join(" ").toLowerCase().includes(needle));
  }, [catalog, query, kind, category]);

  async function removeTemplate() {
    if (!deleting) return;
    try {
      await connectorSend(`admin/connector-catalog/${encodeURIComponent(deleting.slug)}`, "DELETE");
      toast.add({ title: "Catalog template deleted", type: "success" });
      setDeleting(undefined);
      reload();
    } catch (cause) {
      toast.add({ title: "Could not delete template", description: errorMessage(cause), type: "error" });
    }
  }

  const credentialById = new Map(credentials.map((item) => [item.id, item]));

  return (
    <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
      <header className="flex flex-wrap items-end justify-between gap-4">
        <div className="flex min-w-0 flex-col gap-2">
          <h1 className="text-3xl font-medium tracking-tight">Connectors</h1>
          <p className="text-sm text-muted-foreground">Give agents scoped access to external apps and APIs.</p>
        </div>
        <div className="flex flex-wrap gap-2">
          {platformAdmin && (
            <>
              <Button variant="outline" onClick={() => setImportOpen(true)}><GitBranchIcon data-icon="inline-start" aria-hidden="true" />Import from Git</Button>
              <Button variant="outline" onClick={() => setEditor({})}>Create template</Button>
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
        <LoadError title="Could not load connectors" message={error} onRetry={reload} />
      ) : (
        <Tabs value={tab} onValueChange={(next) => { if (next) setTab(next); }}>
          <TabsList>
            <TabsTrigger value="catalog">Catalog</TabsTrigger>
            <TabsTrigger value="connected">
              Connected
              {connectors && <span className="font-mono tabular-nums text-muted-foreground">{connectors.length}</span>}
            </TabsTrigger>
            <TabsTrigger value="activity">Audit log</TabsTrigger>
          </TabsList>
          <TabsContent value="catalog" className="flex flex-col gap-4 pt-4">
            <div className="flex flex-wrap items-center gap-2">
              <InputGroup className="w-full sm:max-w-xs">
                <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
                <InputGroupInput type="search" aria-label="Search catalog" placeholder="Search catalog" value={query} onChange={(event) => setQuery(event.target.value)} />
              </InputGroup>
              {categories.length > 1 && (
                <OptionSelect
                  label="Filter by category"
                  className="w-full sm:w-40"
                  value={category}
                  options={[{ value: ALL, label: "All categories" }, ...categories.map((value) => ({ value, label: value }))]}
                  onChange={setCategory}
                />
              )}
              <ToggleGroup aria-label="Filter by kind" value={[kind]} onValueChange={(values) => { const next = values[0]; if (next) setKind(next); }} variant="outline" size="sm" spacing={0}>
                <ToggleGroupItem value="all">All</ToggleGroupItem>
                <ToggleGroupItem value="mcp">MCP</ToggleGroupItem>
                <ToggleGroupItem value="http">HTTP</ToggleGroupItem>
              </ToggleGroup>
            </div>
            {catalog === undefined ? (
              <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3" aria-label="Loading catalog">
                {[0, 1, 2].map((index) => <Skeleton key={index} className="h-48" />)}
              </div>
            ) : visibleCatalog.length === 0 ? (
              <Empty className="border">
                <EmptyHeader>
                  <EmptyTitle>{catalog.length === 0 ? "No catalog templates" : "No matching templates"}</EmptyTitle>
                  <EmptyDescription>
                    {catalog.length === 0
                      ? platformAdmin ? "Create a template or import a Git plugin to publish an app." : "No apps are published yet. Ask a platform admin to add catalog templates."
                      : "Try a different search or filter."}
                  </EmptyDescription>
                </EmptyHeader>
                {catalog.length === 0 && canManageNamespace && (
                  <EmptyContent>
                    <Button variant="outline" nativeButton={false} render={<Link href="/connectors/new" />}>Custom connector</Button>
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
                        <div className="flex min-w-0 items-center gap-3">
                          <ConnectorIcon iconKey={item.iconKey} iconUrl={item.iconUrl} />
                          <div className="min-w-0 flex-1">
                            <CardTitle className="truncate">{item.displayName}</CardTitle>
                            <CardDescription className="truncate">{item.category}</CardDescription>
                          </div>
                          {platformAdmin && (
                            <DropdownMenu>
                              <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${item.displayName}`} />}>
                                <DotsThreeIcon weight="bold" />
                              </DropdownMenuTrigger>
                              <DropdownMenuContent align="end">
                                <DropdownMenuGroup>
                                  <DropdownMenuItem onClick={() => setEditor({ item })}>Edit</DropdownMenuItem>
                                  {item.plugin && <DropdownMenuItem onClick={() => setSyncing(item)}>Sync</DropdownMenuItem>}
                                </DropdownMenuGroup>
                                {!item.builtIn && (
                                  <>
                                    <DropdownMenuSeparator />
                                    <DropdownMenuGroup>
                                      <DropdownMenuItem variant="destructive" onClick={() => setDeleting(item)}>Delete</DropdownMenuItem>
                                    </DropdownMenuGroup>
                                  </>
                                )}
                              </DropdownMenuContent>
                            </DropdownMenu>
                          )}
                        </div>
                      </CardHeader>
                      <CardContent className="flex flex-1 flex-col gap-3">
                        <p className="line-clamp-2 text-muted-foreground">{item.description || "No description."}</p>
                        <div className="mt-auto"><CatalogBadges item={item} connected={connected} /></div>
                      </CardContent>
                      <CardFooter className="justify-between gap-2">
                        <Button variant="ghost" size="sm" onClick={() => setViewing(item)} aria-label={`View ${item.displayName} details`}>Details</Button>
                        <ConnectAction item={item} connected={connected} canManage={canManageNamespace} size="sm" />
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
                  <EmptyDescription>{canManageNamespace ? "Connect a catalog app or create a custom connector." : "A namespace owner or admin can add connectors."}</EmptyDescription>
                </EmptyHeader>
                {canManageNamespace && (
                  <EmptyContent><Button variant="outline" onClick={() => setTab("catalog")}>Browse catalog</Button></EmptyContent>
                )}
              </Empty>
            ) : (
              <div className="min-w-0 overflow-x-auto border">
                <Table className="table-fixed" aria-label="Connected connectors">
                  <TableHeader>
                    <TableRow>
                      <TableHead className="w-full min-w-0">Connector</TableHead>
                      <TableHead className="hidden w-20 sm:table-cell">Kind</TableHead>
                      <TableHead className="hidden w-40 md:table-cell">Auth</TableHead>
                      <TableHead className="hidden w-40 lg:table-cell">Policy</TableHead>
                      <TableHead className="w-28">Status</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {connectors.map((connector) => {
                      const credential = credentialById.get(connector.credentialId);
                      return (
                        <TableRow key={connector.id}>
                          <TableCell className="min-w-0 whitespace-normal">
                            <div className="flex min-w-0 items-center gap-3">
                              <ConnectorIcon iconKey={connector.iconKey} iconUrl={connector.iconUrl} size="sm" />
                              <div className="min-w-0">
                                <Link className="block truncate font-medium hover:underline" href={connectorHref(connector.slug)}>{connectorLabel(connector)}</Link>
                                <span className="block truncate font-mono text-xs text-muted-foreground">{connector.slug}</span>
                              </div>
                            </div>
                          </TableCell>
                          <TableCell className="hidden sm:table-cell"><Badge variant="outline">{kindLabel(connector.kind)}</Badge></TableCell>
                          <TableCell className="hidden md:table-cell">
                            {credential?.authType === "oauth2" ? <OAuthStatusBadge status={credential.oauthStatus} /> : credential ? authTypeLabel(credential.authType) : "-"}
                          </TableCell>
                          <TableCell className="hidden truncate text-muted-foreground lg:table-cell">{policySummary(connector.kind, connector)}</TableCell>
                          <TableCell><StatusBadge status={connector.enabled ? "enabled" : "disabled"} /></TableCell>
                        </TableRow>
                      );
                    })}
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

      {viewing && (
        <CatalogDetailDialog
          item={viewing}
          connected={connectedByCatalog.get(viewing.slug)}
          canManage={canManageNamespace}
          platformAdmin={platformAdmin}
          onClose={() => setViewing(undefined)}
          onEdit={() => { setEditor({ item: viewing }); setViewing(undefined); }}
          onSync={() => { setSyncing(viewing); setViewing(undefined); }}
        />
      )}

      {platformAdmin && (
        <>
          {editor && <CatalogEditorSheet open item={editor.item} onOpenChange={(open) => { if (!open) setEditor(undefined); }} onSaved={reload} />}
          {importOpen && <CatalogImportDialog open onOpenChange={setImportOpen} onSaved={reload} />}
          {syncing && <CatalogSyncDialog item={syncing} onOpenChange={(open) => { if (!open) setSyncing(undefined); }} onSaved={reload} />}
          <AlertDialog open={Boolean(deleting)} onOpenChange={(open) => { if (!open) setDeleting(undefined); }}>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Delete {deleting?.displayName}?</AlertDialogTitle>
                <AlertDialogDescription>Existing namespace connectors keep working. Their catalog link is cleared.</AlertDialogDescription>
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

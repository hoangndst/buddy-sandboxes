"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { useTabState } from "@/hooks/use-query-state";
import { connectorTabs } from "@/lib/query-state";
import Link from "next/link";
import { PlugsIcon, ArrowSquareOutIcon, CaretDownIcon, DotsThreeIcon, MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";
import { OAuthStatusBadge, OptionSelect } from "@/components/connector-controls";
import { ConnectorIcon } from "@/components/connector-icon";
import { SlashWrap } from "@/components/slash-wrap";
import { RuleList, ToolRuleList } from "@/components/connector-policy";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { StatusBadge } from "@/components/status-badge";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { cn } from "@/lib/utils";
import { apiGet, apiSend, errorMessage, errorStatus } from "@/lib/api-client";
import { authTypeLabel, catalogKinds, catalogSkills, connectorHref, connectorLabel, kindLabel, policySummary, shortSha, type Connector, type ConnectorCatalogItem, type ConnectorCredential } from "@/lib/connector-types";
import { CatalogEditorSheet, CatalogImportDialog, CatalogSyncDialog } from "./catalog-admin";
import { ConnectorAudit } from "./connector-audit";

const ALL = "__all__";

function ConnectAction({ item, count, size }: { item: ConnectorCatalogItem; count: number; size?: "default" | "sm" }) {
  return (
    <Button variant={count ? "outline" : "default"} size={size} nativeButton={false} render={<Link prefetch={false} href={`/connectors/new?catalog=${encodeURIComponent(item.slug)}`} />}>
      {count ? "Add another" : "Connect"}
    </Button>
  );
}

function CatalogDetailDialog({ item: listed, connected, canManage, onClose }: { item: ConnectorCatalogItem; connected: Connector[]; canManage: boolean; onClose: () => void }) {
  const [detail, setDetail] = useState<ConnectorCatalogItem>();
  useEffect(() => {
    const controller = new AbortController();
    void apiGet<ConnectorCatalogItem>(`connector-catalog/${encodeURIComponent(listed.slug)}`, controller.signal)
      .then((next) => { if (!controller.signal.aborted) setDetail(next); })
      .catch(() => undefined);
    return () => controller.abort();
  }, [listed.slug]);
  const item = detail?.slug === listed.slug ? detail : listed;
  const skills = catalogSkills(item);
  const rows: [string, React.ReactNode][] = [
    ["Slug", <span key="slug" className="font-mono">{item.slug}</span>],
    ["Kind", kindLabel(item.kind)],
    ["Category", item.category || "-"],
    ["Upstream", <span key="url" className="font-mono">{item.defaultUpstreamUrl ? <SlashWrap value={item.defaultUpstreamUrl} /> : "-"}</span>],
    ["Auth", authTypeLabel(item.defaultAuthType)],
  ];
  if (item.defaultHeaderName) rows.push(["Header", <span key="h" className="font-mono">{item.defaultHeaderName}</span>]);
  if (item.defaultQueryParam) rows.push(["Query parameter", <span key="q" className="font-mono">{item.defaultQueryParam}</span>]);
  if (item.builtIn) rows.push(["Source", "Built in"]);
  if (item.plugin) {
    if (item.plugin.version) rows.push(["Version", <span key="v" className="font-mono">{item.plugin.version}</span>]);
    rows.push(["Repository", item.plugin.sourceRepo.startsWith("https://")
      ? <a key="repo" href={item.plugin.sourceRepo} target="_blank" rel="noreferrer" className="inline-flex max-w-full items-start gap-1 font-mono hover:underline"><span className="min-w-0"><SlashWrap value={item.plugin.sourceRepo} /></span><ArrowSquareOutIcon className="mt-0.5 size-3 shrink-0" aria-hidden="true" /></a>
      : <span key="repo" className="font-mono"><SlashWrap value={item.plugin.sourceRepo} /></span>]);
    rows.push(["Commit", <span key="sha" className="font-mono" title={item.plugin.commitSha}>{shortSha(item.plugin.commitSha)}</span>]);
    if (item.plugin.subpath) rows.push(["Subpath", <span key="sub" className="font-mono"><SlashWrap value={item.plugin.subpath} /></span>]);
    if (item.plugin.importedAt) rows.push(["Imported", <RelativeTime key="imp" value={item.plugin.importedAt} />]);
  }
  const authorName = item.authorName?.trim() ?? "";
  const authorUrl = item.authorUrl?.trim() ?? "";
  const homepageUrl = item.homepageUrl?.trim() ?? "";
  const license = item.license?.trim() ?? "";
  if (authorName) {
    rows.push(["Created by", authorUrl.startsWith("https://")
      ? <a key="author" href={authorUrl} target="_blank" rel="noopener noreferrer" className="inline-flex max-w-full items-start gap-1 hover:underline"><span className="min-w-0">{authorName}</span><ArrowSquareOutIcon className="mt-0.5 size-3 shrink-0" aria-hidden="true" /></a>
      : authorName]);
  }
  if (homepageUrl) {
    rows.push(["Homepage", homepageUrl.startsWith("https://")
      ? <a key="home" href={homepageUrl} target="_blank" rel="noopener noreferrer" className="inline-flex max-w-full items-start gap-1 font-mono hover:underline"><span className="min-w-0"><SlashWrap value={homepageUrl} /></span><ArrowSquareOutIcon className="mt-0.5 size-3 shrink-0" aria-hidden="true" /></a>
      : <span key="home" className="font-mono"><SlashWrap value={homepageUrl} /></span>]);
  }
  if (license) rows.push(["License", license]);
  const rules = item.suggestedRules ?? [];
  const tools = item.suggestedAllowedTools ?? [];

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className={cn("grid max-h-[90dvh] min-h-0 grid-cols-[minmax(0,1fr)] gap-4 overflow-hidden sm:max-w-lg", canManage ? "grid-rows-[auto_minmax(0,1fr)_auto]" : "grid-rows-[auto_minmax(0,1fr)]")}>
        <DialogHeader className="pr-8">
          <DialogTitle className="flex min-w-0 items-center gap-2 wrap-anywhere">
            <ConnectorIcon iconKey={item.iconKey} iconUrl={item.iconUrl} size="sm" />
            {item.displayName}
          </DialogTitle>
          {item.description && <DialogDescription className="wrap-anywhere">{item.description}</DialogDescription>}
        </DialogHeader>
        <div className="flex min-h-0 flex-col gap-4 overflow-y-auto">
          <Separator />
          <dl className="flex flex-col gap-3 text-xs">
            {rows.map(([label, value]) => (
              <div key={label} className="flex items-start justify-between gap-3">
                <dt className="shrink-0 text-muted-foreground">{label}</dt>
                <dd className="min-w-0 break-words text-right">{value}</dd>
              </div>
            ))}
          </dl>
          {item.kind === "mcp" && tools.length > 0 && (
            <div className="flex min-w-0 flex-col gap-2"><p className="font-medium">Suggested tools</p><div className="max-h-48 overflow-y-auto"><ToolRuleList rules={tools} /></div></div>
          )}
          {item.kind !== "mcp" && rules.length > 0 && (
            <div className="flex min-w-0 flex-col gap-2"><p className="font-medium">Suggested rules</p><div className="max-h-48 overflow-y-auto"><RuleList rules={rules} /></div></div>
          )}
          {skills.length > 0 && (
            <div className="flex min-w-0 flex-col gap-2">
              <p className="flex items-center gap-2 font-medium">Skills <span className="font-mono font-normal tabular-nums text-muted-foreground">{skills.length}</span></p>
              <ul className="flex max-h-60 flex-col divide-y overflow-y-auto rounded-lg border">
                {skills.map((skill) => (
                  <li key={skill.name} className="flex min-w-0 flex-col gap-1 px-3 py-2">
                    <span className="break-words font-mono">{skill.name}</span>
                    {skill.description && <span className="line-clamp-2 wrap-anywhere text-muted-foreground" title={skill.description}>{skill.description}</span>}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {connected.length > 0 && (
            <div className="flex flex-col gap-2">
              <p className="font-medium">Connected</p>
              <ul className="flex flex-col divide-y rounded-lg border">
                {connected.map((connector) => (
                  <li key={connector.id} className="flex min-w-0 items-center justify-between gap-3 px-3 py-2">
                    <Link prefetch={false} className="min-w-0 truncate font-medium hover:underline" href={connectorHref(connector.slug)}>{connectorLabel(connector)}</Link>
                    <span className="min-w-0 truncate font-mono text-muted-foreground">{connector.slug}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
        {canManage && (
          <DialogFooter>
            <ConnectAction item={item} count={connected.length} />
          </DialogFooter>
        )}
      </DialogContent>
    </Dialog>
  );
}

export function ConnectorsConsole({ canManageNamespace, platformAdmin }: { canManageNamespace: boolean; platformAdmin: boolean }) {
  const [tab, setTab] = useTabState(connectorTabs, "catalog");
  const [catalog, setCatalog] = useState<ConnectorCatalogItem[]>();
  const [connectors, setConnectors] = useState<Connector[]>();
  const [credentials, setCredentials] = useState<ConnectorCredential[]>();
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [kind, setKind] = useState("all");
  const [category, setCategory] = useState(ALL);
  const [viewing, setViewing] = useState<ConnectorCatalogItem>();
  const [editor, setEditor] = useState<{ item?: ConnectorCatalogItem }>();
  const [importOpen, setImportOpen] = useState(false);
  const [syncing, setSyncing] = useState<{ item: ConnectorCatalogItem; force?: boolean }>();
  const [deleting, setDeleting] = useState<ConnectorCatalogItem>();
  const [deleteConflict, setDeleteConflict] = useState<ConnectorCatalogItem>();
  const [deleteBusy, setDeleteBusy] = useState<"delete" | "disable" | "force" | "">("");

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [catalogBody, connectorBody] = await Promise.all([
      apiGet<{ items: ConnectorCatalogItem[] | null }>("connector-catalog", signal),
      apiGet<{ connectors: Connector[] | null }>("connectors", signal),
    ]);
    if (signal?.aborted) return;
    setCatalog(catalogBody.items ?? []);
    setConnectors(connectorBody.connectors ?? []);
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

  // Only the connected list shows credential details. A failed read retries on the next visit.
  const needsCredentials = tab === "connected" && !credentials && Boolean(connectors?.some((connector) => connector.credentialId));
  useEffect(() => {
    if (!needsCredentials) return;
    const controller = new AbortController();
    void apiGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", controller.signal)
      .then((body) => { if (!controller.signal.aborted) setCredentials(body.credentials ?? []); })
      .catch(() => {});
    return () => controller.abort();
  }, [needsCredentials]);

  const connectedByCatalog = useMemo(() => {
    const map = new Map<string, Connector[]>();
    for (const connector of connectors ?? []) {
      if (connector.catalogSlug) map.set(connector.catalogSlug, [...(map.get(connector.catalogSlug) ?? []), connector]);
    }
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
    if (!deleting || deleteBusy) return;
    setDeleteBusy("delete");
    try {
      await apiSend(`admin/connector-catalog/${encodeURIComponent(deleting.slug)}`, "DELETE");
      toast.add({ title: "Template deleted", type: "success" });
      setDeleting(undefined);
      reload();
    } catch (cause) {
      if (errorStatus(cause) === 409) {
        setDeleteConflict(deleting);
        setDeleting(undefined);
      } else {
        toast.add({ title: "Could not delete template", description: errorMessage(cause), type: "error" });
      }
    } finally {
      setDeleteBusy("");
    }
  }

  async function disableConflictTemplate() {
    if (!deleteConflict || deleteBusy) return;
    setDeleteBusy("disable");
    try {
      await apiSend(`admin/connector-catalog/${encodeURIComponent(deleteConflict.slug)}`, "PATCH", { enabled: false });
      toast.add({ title: "Template disabled", description: "Hidden from new installs. Existing connectors keep working.", type: "success" });
      setDeleteConflict(undefined);
      reload();
    } catch (cause) {
      toast.add({ title: "Could not disable template", description: errorMessage(cause), type: "error" });
    } finally {
      setDeleteBusy("");
    }
  }

  async function forceDeleteTemplate() {
    if (!deleteConflict || deleteBusy) return;
    setDeleteBusy("force");
    try {
      await apiSend(`admin/connector-catalog/${encodeURIComponent(deleteConflict.slug)}?force=true`, "DELETE");
      toast.add({ title: "Template deleted", type: "success" });
      setDeleteConflict(undefined);
      reload();
    } catch (cause) {
      toast.add({ title: "Could not delete template", description: errorMessage(cause), type: "error" });
    } finally {
      setDeleteBusy("");
    }
  }

  const credentialById = new Map((credentials ?? []).map((item) => [item.id, item]));

  return (
    <div className="@container mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-medium tracking-tight">Connectors</h1>
        <div className="flex w-full flex-wrap gap-2 empty:hidden *:grow sm:w-auto sm:*:grow-0">
          {platformAdmin && (
            <DropdownMenu>
              <DropdownMenuTrigger render={<Button variant="outline" />}>
                Add template
                <CaretDownIcon data-icon="inline-end" aria-hidden="true" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuGroup>
                  <DropdownMenuItem onClick={() => setEditor({})}>Create template</DropdownMenuItem>
                  <DropdownMenuItem onClick={() => setImportOpen(true)}>Import from Git</DropdownMenuItem>
                </DropdownMenuGroup>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
          {canManageNamespace && (
            <Button nativeButton={false} render={<Link href="/connectors/new" />}>
              <PlusIcon data-icon="inline-start" aria-hidden="true" />
              Create connector
            </Button>
          )}
        </div>
      </header>

      {error ? (
        <LoadError title="Could not load connectors" message={error} onRetry={reload} />
      ) : (
        <Tabs value={tab} onValueChange={setTab}>
          <TabsList className="no-scrollbar max-w-full overflow-x-auto overflow-y-hidden *:shrink-0">
            <TabsTrigger value="catalog">Catalog</TabsTrigger>
            <TabsTrigger value="connected">
              Connected
              {connectors && <span className="font-mono tabular-nums text-muted-foreground">{connectors.length}</span>}
            </TabsTrigger>
            <TabsTrigger value="audit">Audit log</TabsTrigger>
          </TabsList>
          <TabsContent value="catalog" className="flex flex-col gap-4 pt-4">
            {catalog && catalog.length > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                <InputGroup className="w-full @2xl:max-w-xs">
                  <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
                  <InputGroupInput type="search" aria-label="Search catalog" placeholder="Search catalog" value={query} onChange={(event) => setQuery(event.target.value)} />
                </InputGroup>
                <OptionSelect
                  label="Filter by kind"
                  className="min-w-0 flex-1 @2xl:w-36 @2xl:flex-none"
                  value={kind}
                  options={[{ value: "all", label: "All kinds" }, ...catalogKinds.map((value) => ({ value, label: kindLabel(value) }))]}
                  onChange={setKind}
                />
                {categories.length > 1 && (
                  <OptionSelect
                    label="Filter by category"
                    className="min-w-0 flex-1 @2xl:w-40 @2xl:flex-none"
                    value={category}
                    options={[{ value: ALL, label: "All categories" }, ...categories.map((value) => ({ value, label: value }))]}
                    onChange={setCategory}
                  />
                )}
              </div>
            )}
            {catalog === undefined ? (
              <div className="grid gap-4 @[28rem]:grid-cols-2 @4xl:grid-cols-3" aria-label="Loading catalog">
                {[0, 1, 2].map((index) => <Skeleton key={index} className="h-36" />)}
              </div>
            ) : visibleCatalog.length === 0 ? (
              <Empty className="border">
                <EmptyHeader>
                  <EmptyMedia variant="icon"><PlugsIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>{catalog.length === 0 ? "No catalog templates" : "No matching templates"}</EmptyTitle>
                </EmptyHeader>
                {catalog.length > 0 && <EmptyContent><Button variant="outline" onClick={() => { setQuery(""); setKind("all"); setCategory(ALL); }}>Clear filters</Button></EmptyContent>}
              </Empty>
            ) : (
              <div data-stagger className="grid gap-4 @[28rem]:grid-cols-2 @4xl:grid-cols-3">
                {visibleCatalog.map((item) => {
                  const connected = connectedByCatalog.get(item.slug) ?? [];
                  return (
                    <Card key={item.id} className="@container/card min-w-0">
                      <CardHeader className="flex-1 content-start gap-3">
                        <div className="flex min-w-0 items-center gap-3">
                          <ConnectorIcon iconKey={item.iconKey} iconUrl={item.iconUrl} />
                          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                            <CardTitle className="truncate" title={item.displayName}>{item.displayName}</CardTitle>
                            <CardDescription className="flex min-w-0 gap-3">
                              <span className="shrink-0">{kindLabel(item.kind)}</span>{item.category && <span className="truncate capitalize">{item.category}</span>}
                            </CardDescription>
                          </div>
                          {platformAdmin && (
                            <DropdownMenu>
                              <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${item.displayName}`} />}>
                                <DotsThreeIcon weight="bold" />
                              </DropdownMenuTrigger>
                              <DropdownMenuContent align="end">
                                <DropdownMenuGroup>
                                  <DropdownMenuItem onClick={() => setEditor({ item })}>Edit</DropdownMenuItem>
                                  {item.plugin && <DropdownMenuItem onClick={() => setSyncing({ item })}>Sync</DropdownMenuItem>}
                                  {item.plugin && <DropdownMenuItem onClick={() => setSyncing({ item, force: true })}>Force re-sync</DropdownMenuItem>}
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
                        {item.description && <p className="line-clamp-2 wrap-anywhere text-muted-foreground" title={item.description}>{item.description}</p>}
                        {connected.length > 0 && <Badge variant="success" className="@[19rem]/card:hidden">{connected.length} connected</Badge>}
                      </CardHeader>
                      <CardFooter className="flex-wrap justify-between gap-2 cn-card-footer-compact">
                        <Button variant="ghost" size="sm" className="-ml-2 px-2" onClick={() => setViewing(item)} aria-label={`View ${item.displayName} details`}>Details</Button>
                        <div className="flex shrink-0 items-center gap-2">
                          {connected.length > 0 && <Badge variant="success" className="hidden @[19rem]/card:inline-flex">{connected.length} connected</Badge>}
                          {canManageNamespace && <ConnectAction item={item} count={connected.length} size="sm" />}
                        </div>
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
                  <EmptyMedia variant="icon"><PlugsIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No connectors yet</EmptyTitle>
                </EmptyHeader>
                {canManageNamespace && (
                  <EmptyContent><Button variant="outline" onClick={() => setTab("catalog")}>Browse catalog</Button></EmptyContent>
                )}
              </Empty>
            ) : (
              <div className="min-w-0 overflow-x-auto rounded-lg border">
                <Table className="table-fixed" aria-label="Connected connectors">
                  <TableHeader>
                    <TableRow>
                      <TableHead className="w-full min-w-0">Connector</TableHead>
                      <TableHead className="hidden w-20 @lg:table-cell">Kind</TableHead>
                      <TableHead className="hidden w-48 @2xl:table-cell">Auth</TableHead>
                      <TableHead className="hidden w-28 @3xl:table-cell">Policy</TableHead>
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
                                <Link prefetch={false} className="block truncate font-medium hover:underline" href={connectorHref(connector.slug)}>{connectorLabel(connector)}</Link>
                                <span className="block truncate font-mono text-xs text-muted-foreground">{connector.slug}</span>
                              </div>
                            </div>
                          </TableCell>
                          <TableCell className="hidden @lg:table-cell">{kindLabel(connector.kind)}</TableCell>
                          <TableCell className="hidden @2xl:table-cell">
                            {credential?.authType === "oauth2" ? (
                              <span className="flex items-center gap-2">OAuth 2.1<OAuthStatusBadge status={credential.oauthStatus} /></span>
                            ) : credential ? authTypeLabel(credential.authType) : needsCredentials ? <Skeleton className="h-4 w-20" /> : "-"}
                          </TableCell>
                          <TableCell className="hidden truncate text-muted-foreground @3xl:table-cell">{policySummary(connector.kind, connector)}</TableCell>
                          <TableCell><StatusBadge status={connector.enabled ? "enabled" : "disabled"} /></TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
          </TabsContent>
          <TabsContent retain value="audit" className="pt-4">
            <ConnectorAudit connectors={connectors ?? []} active={tab === "audit"} />
          </TabsContent>
        </Tabs>
      )}

      {viewing && (
        <CatalogDetailDialog
          item={viewing}
          connected={connectedByCatalog.get(viewing.slug) ?? []}
          canManage={canManageNamespace}
          onClose={() => setViewing(undefined)}
        />
      )}

      {platformAdmin && (
        <>
          {editor && <CatalogEditorSheet open item={editor.item} onOpenChange={(open) => { if (!open) setEditor(undefined); }} onSaved={reload} />}
          {importOpen && <CatalogImportDialog open onOpenChange={setImportOpen} onSaved={reload} />}
          {syncing && <CatalogSyncDialog item={syncing.item} force={syncing.force} onOpenChange={(open) => { if (!open) setSyncing(undefined); }} onSaved={reload} />}
          <AlertDialog open={Boolean(deleting)} onOpenChange={(open) => { if (!open && !deleteBusy) setDeleting(undefined); }}>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle className="max-w-full wrap-anywhere">Delete {deleting?.displayName}?</AlertDialogTitle>
                <AlertDialogDescription>This removes the template from the catalog.</AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel disabled={Boolean(deleteBusy)}>Cancel</AlertDialogCancel>
                <AlertDialogAction variant="destructive" disabled={Boolean(deleteBusy)} onClick={() => void removeTemplate()}>
                  {deleteBusy === "delete" && <Spinner data-icon="inline-start" />}
                  Delete template
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
          <Dialog open={Boolean(deleteConflict)} onOpenChange={(open) => { if (!open && !deleteBusy) setDeleteConflict(undefined); }}>
            <DialogContent className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-md">
              <DialogHeader className="pr-8">
                <DialogTitle className="wrap-anywhere">Can&apos;t delete {deleteConflict?.displayName}</DialogTitle>
                <DialogDescription>Connectors still use this template. Disabling is recommended. It hides the template from new installs, and existing connectors keep working.</DialogDescription>
              </DialogHeader>
              <p className="text-muted-foreground">Force delete keeps existing connectors running, but they lose live plugin skills and OAuth defaults.</p>
              <DialogFooter className="sm:flex-wrap">
                <Button type="button" variant="outline" disabled={Boolean(deleteBusy)} onClick={() => setDeleteConflict(undefined)}>Cancel</Button>
                <Button type="button" variant="destructive" disabled={Boolean(deleteBusy)} onClick={() => void forceDeleteTemplate()}>
                  {deleteBusy === "force" && <Spinner data-icon="inline-start" />}
                  Force delete
                </Button>
                <Button type="button" disabled={Boolean(deleteBusy)} onClick={() => void disableConflictTemplate()}>
                  {deleteBusy === "disable" && <Spinner data-icon="inline-start" />}
                  Disable template
                </Button>
              </DialogFooter>
            </DialogContent>
          </Dialog>
        </>
      )}
    </div>
  );
}

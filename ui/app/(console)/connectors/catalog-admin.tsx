"use client";

import { useState } from "react";
import { PuzzlePieceIcon, CaretDownIcon } from "@phosphor-icons/react";
import { OptionSelect } from "@/components/connector-controls";
import { ConnectorIcon, connectorIconKeys } from "@/components/connector-icon";
import { RulesEditor, ToolRulesEditor } from "@/components/connector-policy";
import { SlashWrap } from "@/components/slash-wrap";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { cn } from "@/lib/utils";
import { apiSend, errorMessage } from "@/lib/api-client";
import {
  authTypeLabel,
  bulkImportMaxItems,
  bulkImportPin,
  catalogAuthTypes,
  catalogKinds,
  catalogOAuthDefaultsPatch,
  discoveredPluginStatus,
  iconError,
  kindLabel,
  ruleError,
  shortSha,
  slugPattern,
  toolNameError,
  type BulkImportConnectorPluginItem,
  type BulkImportConnectorPluginResult,
  type BulkImportConnectorPluginsResult,
  type CatalogOAuthDefaults,
  type ConnectorCatalogItem,
  type ConnectorRule,
  type DiscoverConnectorPluginsResult,
  type DiscoveredConnectorPlugin,
  type PluginImportResult,
  type PluginSyncResult,
  type ToolRule,
} from "@/lib/connector-types";

type CatalogDraft = {
  slug: string;
  displayName: string;
  description: string;
  category: string;
  kind: string;
  defaultAuthType: string;
  defaultUpstreamUrl: string;
  defaultHeaderName: string;
  defaultQueryParam: string;
  iconKey: string;
  iconUrl: string;
  suggestedRules: ConnectorRule[];
  suggestedAllowedTools: ToolRule[];
  enabled: boolean;
};

function draftFrom(item?: ConnectorCatalogItem): CatalogDraft {
  return {
    slug: item?.slug ?? "",
    displayName: item?.displayName ?? "",
    description: item?.description ?? "",
    category: item?.category ?? "general",
    kind: item?.kind ?? "mcp",
    defaultAuthType: item?.defaultAuthType ?? "bearer",
    defaultUpstreamUrl: item?.defaultUpstreamUrl ?? "",
    defaultHeaderName: item?.defaultHeaderName ?? "",
    defaultQueryParam: item?.defaultQueryParam ?? "",
    iconKey: item?.iconKey ?? "",
    iconUrl: item?.iconUrl ?? "",
    suggestedRules: (item?.suggestedRules ?? []).map((rule) => ({ ...rule, methods: [...(rule.methods ?? [])] })),
    suggestedAllowedTools: (item?.suggestedAllowedTools ?? []).map((rule) => ({ ...rule })),
    enabled: item?.enabled ?? true,
  };
}

export function CatalogEditorSheet({
  open,
  item,
  onOpenChange,
  onSaved,
}: {
  open: boolean;
  item?: ConnectorCatalogItem;
  onOpenChange: (open: boolean) => void;
  onSaved: () => void;
}) {
  const [draft, setDraft] = useState<CatalogDraft>(() => draftFrom(item));
  const [busy, setBusy] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const [oauthDefaults, setOAuthDefaults] = useState<CatalogOAuthDefaults>(() => ({
    clientId: item?.defaultOAuthClientId ?? "",
    clientSecret: "",
    scope: item?.defaultOAuthScope ?? "",
    clearSecret: false,
  }));
  const set = (patch: Partial<CatalogDraft>) => setDraft((current) => ({ ...current, ...patch }));
  const setOAuth = (patch: Partial<CatalogOAuthDefaults>) => setOAuthDefaults((current) => ({ ...current, ...patch }));
  const showOAuthDefaults = Boolean(item) && draft.defaultAuthType === "oauth2";
  const hasSecret = Boolean(item?.hasDefaultOAuthClientSecret);
  const slugError = !item && !slugPattern.test(draft.slug.trim()) ? "Use a lowercase slug with letters, numbers, and hyphens." : "";
  const iconKey = draft.iconKey.trim();
  const iconUrl = draft.iconUrl.trim();
  const iconMessage = iconError(iconKey, iconUrl);
  const iconKeyError = iconMessage.startsWith("Icon key") ? iconMessage : "";
  const iconUrlError = iconMessage.startsWith("Icon URL") ? iconMessage : "";

  async function save(event: React.FormEvent) {
    event.preventDefault();
    setSubmitted(true);
    if (slugError || iconMessage || draft.suggestedRules.some(ruleError) || draft.suggestedAllowedTools.some((rule) => toolNameError(rule.name))) return;
    setBusy(true);
    const body = {
      displayName: draft.displayName.trim(),
      description: draft.description.trim(),
      category: draft.category.trim() || "general",
      kind: draft.kind,
      defaultAuthType: draft.defaultAuthType,
      defaultUpstreamUrl: draft.defaultUpstreamUrl.trim(),
      defaultHeaderName: draft.defaultAuthType === "header" ? draft.defaultHeaderName.trim() : "",
      defaultQueryParam: draft.defaultAuthType === "query" ? draft.defaultQueryParam.trim() : "",
      iconKey,
      iconUrl,
      suggestedRules: draft.suggestedRules,
      suggestedAllowedTools: draft.suggestedAllowedTools,
      enabled: draft.enabled,
    };
    try {
      if (item) await apiSend(`admin/connector-catalog/${encodeURIComponent(item.slug)}`, "PATCH", showOAuthDefaults ? { ...body, ...catalogOAuthDefaultsPatch(oauthDefaults) } : body);
      else await apiSend("admin/connector-catalog", "POST", { slug: draft.slug.trim(), ...body });
      toast.add({
        title: item ? "Template updated" : "Template created",
        description: draft.enabled ? undefined : "Disabled templates are hidden.",
        type: "success",
      });
      onSaved();
      onOpenChange(false);
    } catch (cause) {
      toast.add({ title: item ? "Could not update template" : "Could not create template", description: errorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <SheetContent className="min-h-0 overflow-hidden data-[side=right]:w-full data-[side=right]:sm:max-w-xl">
        <SheetHeader className="border-b pr-12">
          <SheetTitle className="wrap-anywhere">{item ? `Edit ${item.displayName}` : "Create template"}</SheetTitle>
        </SheetHeader>
        <form onSubmit={(event) => void save(event)} className="flex min-h-0 flex-1 flex-col">
          <div className="min-h-0 flex-1 overflow-y-auto p-4">
            <FieldGroup>
              <FieldSet>
                <FieldLegend>Details</FieldLegend>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="catalog-name">Display name</FieldLabel>
                    <Input id="catalog-name" value={draft.displayName} disabled={busy} required onChange={(event) => set({ displayName: event.target.value })} />
                  </Field>
                  <Field data-disabled={item ? true : undefined} data-invalid={submitted && slugError ? true : undefined}>
                    <FieldLabel htmlFor="catalog-slug">Slug</FieldLabel>
                    <Input id="catalog-slug" className="font-mono" value={draft.slug} disabled={busy || Boolean(item)} required aria-invalid={submitted && slugError ? true : undefined} onChange={(event) => set({ slug: event.target.value })} />
                    {submitted && slugError && <FieldError>{slugError}</FieldError>}
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="catalog-kind">Kind</FieldLabel>
                    <OptionSelect id="catalog-kind" value={draft.kind} disabled={busy} options={catalogKinds.map((value) => ({ value, label: kindLabel(value) }))} onChange={(kind) => set({ kind })} />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="catalog-category">Category</FieldLabel>
                    <Input id="catalog-category" value={draft.category} disabled={busy} onChange={(event) => set({ category: event.target.value })} />
                  </Field>
                </div>
                <Field>
                  <FieldLabel htmlFor="catalog-description">Description</FieldLabel>
                  <Textarea id="catalog-description" value={draft.description} disabled={busy} onChange={(event) => set({ description: event.target.value })} />
                </Field>
              </FieldSet>
              <Separator />
              <FieldSet>
                <FieldLegend>Icon</FieldLegend>
                <div className="grid items-end gap-4 sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
                  <Field data-invalid={submitted && iconKeyError ? true : undefined}>
                    <FieldLabel htmlFor="catalog-icon-key">Icon key</FieldLabel>
                    <div className="flex min-w-0 items-center gap-2">
                      <ConnectorIcon iconKey={draft.iconKey} iconUrl={draft.iconUrl.trim()} />
                      <Input id="catalog-icon-key" className="min-w-0 flex-1 font-mono" list="catalog-icon-keys" autoComplete="off" value={draft.iconKey} disabled={busy} placeholder="notion" aria-invalid={submitted && iconKeyError ? true : undefined} onChange={(event) => set({ iconKey: event.target.value })} />
                    </div>
                    <datalist id="catalog-icon-keys">{connectorIconKeys.map((key) => <option key={key} value={key} />)}</datalist>
                    {submitted && iconKeyError && <FieldError>{iconKeyError}</FieldError>}
                  </Field>
                  <Field data-invalid={submitted && iconUrlError ? true : undefined}>
                    <FieldLabel htmlFor="catalog-icon-url">Icon URL</FieldLabel>
                    <Input id="catalog-icon-url" className="font-mono" autoComplete="off" value={draft.iconUrl} disabled={busy} placeholder="https://linear.app/favicon.ico" aria-invalid={submitted && iconUrlError ? true : undefined} onChange={(event) => set({ iconUrl: event.target.value })} />
                    {submitted && iconUrlError && <FieldError>{iconUrlError}</FieldError>}
                  </Field>
                </div>
              </FieldSet>
              <Separator />
              <FieldSet>
                <FieldLegend>Defaults</FieldLegend>
                <Field>
                  <FieldLabel htmlFor="catalog-url">Upstream URL</FieldLabel>
                  <Input id="catalog-url" className="font-mono" value={draft.defaultUpstreamUrl} disabled={busy} placeholder={draft.kind === "mcp" ? "https://mcp.linear.app/mcp" : "https://api.cloudflare.com/client/v4"} onChange={(event) => set({ defaultUpstreamUrl: event.target.value })} />
                </Field>
                <Field>
                  <FieldLabel htmlFor="catalog-auth">Auth type</FieldLabel>
                  <OptionSelect id="catalog-auth" value={draft.defaultAuthType} disabled={busy} options={(draft.kind === "mcp" || draft.defaultAuthType === "oauth2" ? [...catalogAuthTypes, "oauth2"] : catalogAuthTypes).map((value) => ({ value, label: authTypeLabel(value) }))} onChange={(defaultAuthType) => set({ defaultAuthType })} />
                </Field>
                {draft.defaultAuthType === "header" && (
                  <Field>
                    <FieldLabel htmlFor="catalog-header">Header name</FieldLabel>
                    <Input id="catalog-header" className="font-mono" value={draft.defaultHeaderName} disabled={busy} onChange={(event) => set({ defaultHeaderName: event.target.value })} />
                  </Field>
                )}
                {draft.defaultAuthType === "query" && (
                  <Field>
                    <FieldLabel htmlFor="catalog-query">Query parameter</FieldLabel>
                    <Input id="catalog-query" className="font-mono" value={draft.defaultQueryParam} disabled={busy} onChange={(event) => set({ defaultQueryParam: event.target.value })} />
                  </Field>
                )}
              </FieldSet>
              {showOAuthDefaults && (
                <>
                  <Separator />
                  <FieldSet className="min-w-0">
                    <FieldLegend>OAuth app defaults</FieldLegend>
                    <Field>
                      <FieldLabel htmlFor="catalog-oauth-client-id">Client ID</FieldLabel>
                      <Input id="catalog-oauth-client-id" className="font-mono" autoComplete="off" spellCheck={false} value={oauthDefaults.clientId} disabled={busy} onChange={(event) => setOAuth({ clientId: event.target.value })} />
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="catalog-oauth-client-secret">Client Secret</FieldLabel>
                      <div className="flex min-w-0 flex-col gap-2 sm:flex-row">
                        <Input
                          id="catalog-oauth-client-secret"
                          className="min-w-0 sm:flex-1"
                          type="password"
                          autoComplete="new-password"
                          value={oauthDefaults.clientSecret}
                          disabled={busy}
                          placeholder={oauthDefaults.clearSecret ? "Cleared on save" : hasSecret ? "Configured (leave blank to keep)" : undefined}
                          onChange={(event) => setOAuth({ clientSecret: event.target.value, clearSecret: false })}
                        />
                        {hasSecret && (
                          <Button type="button" variant="outline" className="shrink-0 self-start" disabled={busy} onClick={() => setOAuth({ clientSecret: "", clearSecret: !oauthDefaults.clearSecret })}>
                            {oauthDefaults.clearSecret ? "Keep secret" : "Clear secret"}
                          </Button>
                        )}
                      </div>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="catalog-oauth-scope">Scope (optional)</FieldLabel>
                      <Input id="catalog-oauth-scope" className="font-mono" autoComplete="off" spellCheck={false} value={oauthDefaults.scope} disabled={busy} placeholder="openid offline_access" onChange={(event) => setOAuth({ scope: event.target.value })} />
                    </Field>
                  </FieldSet>
                </>
              )}
              <Separator />
              <FieldSet>
                <FieldLegend>{draft.kind === "mcp" ? "Suggested tools" : "Suggested rules"}</FieldLegend>
                {draft.kind === "mcp"
                  ? <ToolRulesEditor rules={draft.suggestedAllowedTools} disabled={busy} onChange={(suggestedAllowedTools) => set({ suggestedAllowedTools })} />
                  : <RulesEditor rules={draft.suggestedRules} disabled={busy} onChange={(suggestedRules) => set({ suggestedRules })} />}
              </FieldSet>
              <Separator />
              <Field orientation="horizontal">
                <FieldContent>
                  <FieldLabel htmlFor="catalog-enabled">Enabled</FieldLabel>
                  {!draft.enabled && <FieldDescription>Disabled templates can&apos;t be reopened from the catalog.</FieldDescription>}
                </FieldContent>
                <Switch id="catalog-enabled" checked={draft.enabled} disabled={busy} onCheckedChange={(enabled) => set({ enabled })} />
              </Field>
            </FieldGroup>
          </div>
          <SheetFooter className="border-t">
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" disabled={busy} onClick={() => onOpenChange(false)}>Cancel</Button>
              <Button type="submit" disabled={busy || !draft.displayName.trim() || !draft.slug.trim()}>
                {busy && <Spinner data-icon="inline-start" />}
                {item ? "Save changes" : "Create template"}
              </Button>
            </div>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  );
}

function PluginFindings({ skills, skipped }: { skills?: string[] | null; skipped?: string[] | null }) {
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex min-w-0 flex-col gap-2">
        <p className="flex items-center gap-2 font-medium">Skills <span className="font-mono font-normal tabular-nums text-muted-foreground">{skills?.length ?? 0}</span></p>
        {skills?.length ? (
          <div className="flex max-h-48 flex-wrap gap-1 overflow-y-auto">{skills.map((skill) => <Badge key={skill} variant="outline" className="max-w-full font-mono" title={skill}><span className="truncate">{skill}</span></Badge>)}</div>
        ) : null}
      </div>
      {skipped?.length ? (
        <div className="flex min-w-0 flex-col gap-2">
          <p className="flex items-center gap-2 font-medium">Skipped paths <span className="font-mono font-normal tabular-nums text-muted-foreground">{skipped.length}</span></p>
          <ul className="flex max-h-40 min-w-0 flex-col divide-y overflow-y-auto rounded-lg border font-mono text-muted-foreground">
            {skipped.map((path) => <li key={path} className="block min-w-0 truncate px-3 py-1.5" title={path}>{path}</li>)}
          </ul>
        </div>
      ) : null}
    </div>
  );
}

function pinPayload(pin: "ref" | "sha", gitRef: string, commitSha: string) {
  const sha = commitSha.trim().toLowerCase();
  if (pin === "sha") return { commitSha: sha };
  return { ref: gitRef.trim() };
}

function discoverStatusVariant(item: DiscoveredConnectorPlugin) {
  if (item.updateAvailable) return "warning" as const;
  if (item.alreadyImported) return "muted" as const;
  return "success" as const;
}

function bulkStatusLabel(status: string) {
  if (status === "imported") return "Imported";
  if (status === "updated") return "Updated";
  if (status === "skipped") return "Skipped";
  if (status === "failed") return "Failed";
  return status;
}

function bulkStatusVariant(status: string) {
  if (status === "failed") return "destructive" as const;
  if (status === "skipped") return "muted" as const;
  if (status === "imported" || status === "updated") return "success" as const;
  return "outline" as const;
}

function pluginLabel(item: Pick<DiscoveredConnectorPlugin, "displayName" | "slug">) {
  return item.displayName?.trim() || item.slug;
}

function pluginKey(item: Pick<DiscoveredConnectorPlugin, "slug" | "subpath" | "sourceRepo">) {
  return `${item.slug}|${item.subpath ?? ""}|${item.sourceRepo}`;
}

export function CatalogImportDialog({ open, onOpenChange, onSaved }: { open: boolean; onOpenChange: (open: boolean) => void; onSaved: () => void }) {
  const [slug, setSlug] = useState("");
  const [repoUrl, setRepoUrl] = useState("");
  const [pin, setPin] = useState<"ref" | "sha">("ref");
  const [gitRef, setGitRef] = useState("main");
  const [commitSha, setCommitSha] = useState("");
  const [category, setCategory] = useState("");
  const [subpath, setSubpath] = useState("");
  const [iconKey, setIconKey] = useState("");
  const [iconUrl, setIconUrl] = useState("");
  const [busy, setBusy] = useState<"import" | "discover" | "bulk" | "">("");
  const [submitted, setSubmitted] = useState(false);
  const [result, setResult] = useState<PluginImportResult>();
  const [discovered, setDiscovered] = useState<DiscoverConnectorPluginsResult>();
  const [selected, setSelected] = useState<string[]>([]);
  const [bulkResults, setBulkResults] = useState<BulkImportConnectorPluginResult[]>();
  const [overridesOpen, setOverridesOpen] = useState(false);

  const plugins = discovered?.items ?? [];
  const selectedCount = selected.length;
  const allSelected = plugins.length > 0 && selectedCount === plugins.length;
  const locked = Boolean(busy);
  const slugError = !slugPattern.test(slug.trim()) ? "Use a lowercase slug with letters, numbers, and hyphens." : "";
  const repoError = !repoUrl.trim() ? "Enter a repository URL." : "";
  const pinError = pin === "sha" && !/^[0-9a-f]{40}$/.test(commitSha.trim().toLowerCase()) ? "Commit SHA must be 40 hex characters." : pin === "ref" && !gitRef.trim() ? "Enter a branch or tag." : "";
  const iconMessage = iconError(iconKey.trim(), iconUrl.trim());
  const iconKeyError = iconMessage.startsWith("Icon key") ? iconMessage : "";
  const iconUrlError = iconMessage.startsWith("Icon URL") ? iconMessage : "";

  function overrideFields() {
    const key = iconKey.trim();
    const url = iconUrl.trim();
    return {
      ...(category.trim() ? { category: category.trim() } : {}),
      ...(key ? { iconKey: key } : {}),
      ...(url ? { iconUrl: url } : {}),
    };
  }

  async function save(event: React.FormEvent) {
    event.preventDefault();
    setSubmitted(true);
    if (slugError || repoError || pinError || iconMessage) return;
    const key = iconKey.trim();
    const url = iconUrl.trim();
    const icon = { ...(key ? { iconKey: key } : {}), ...(url ? { iconUrl: url } : {}) };
    setBusy("import");
    try {
      const body = await apiSend<PluginImportResult>("admin/connector-catalog/import", "POST", {
        slug: slug.trim(),
        repoUrl: repoUrl.trim(),
        ...pinPayload(pin, gitRef, commitSha),
        ...(category.trim() ? { category: category.trim() } : {}),
        ...(subpath.trim() ? { subpath: subpath.trim() } : {}),
        ...icon,
      });
      let result = body;
      if (body && ((key && body.item.iconKey !== key) || (url && body.item.iconUrl !== url))) {
        try {
          const item = await apiSend<ConnectorCatalogItem>(`admin/connector-catalog/${encodeURIComponent(body.item.slug)}`, "PATCH", icon);
          if (item) result = { ...body, item };
        } catch (cause) {
          toast.add({ title: "Icon was not saved", description: errorMessage(cause), type: "error" });
        }
      }
      toast.add({ title: "Plugin imported", type: "success" });
      onSaved();
      if (result) setResult(result);
      else onOpenChange(false);
    } catch (cause) {
      toast.add({ title: "Could not import plugin", description: errorMessage(cause), type: "error" });
    } finally {
      setBusy("");
    }
  }

  async function discover() {
    setSubmitted(true);
    if (repoError || pinError) return;
    setBusy("discover");
    try {
      const body = await apiSend<DiscoverConnectorPluginsResult>("admin/connector-catalog/discover", "POST", {
        repoUrl: repoUrl.trim(),
        ...pinPayload(pin, gitRef, commitSha),
      });
      const items = body?.items ?? [];
      setDiscovered({ repoUrl: body?.repoUrl || repoUrl.trim(), commitSha: body?.commitSha || "", items });
      setSelected(items.filter((item) => !item.alreadyImported || item.updateAvailable).map(pluginKey));
      setBulkResults(undefined);
      setOverridesOpen(Boolean(category.trim() || iconKey.trim() || iconUrl.trim()));
    } catch (cause) {
      toast.add({ title: "Could not discover plugins", description: errorMessage(cause), type: "error" });
    } finally {
      setBusy("");
    }
  }

  async function importSelected() {
    if (!discovered) return;
    const chosen = plugins.filter((item) => selected.includes(pluginKey(item)));
    if (!chosen.length || chosen.length > bulkImportMaxItems) return;
    setSubmitted(true);
    if (iconMessage) {
      setOverridesOpen(true);
      return;
    }
    const overrides = overrideFields();
    const items: BulkImportConnectorPluginItem[] = chosen.map((item) => ({
      slug: item.slug,
      repoUrl: item.sourceRepo.trim() || discovered.repoUrl,
      ...bulkImportPin(item, discovered),
      ...(item.subpath?.trim() ? { subpath: item.subpath.trim() } : {}),
      ...(item.category?.trim() && !overrides.category ? { category: item.category.trim() } : {}),
      ...(item.iconUrl?.trim() && !overrides.iconUrl ? { iconUrl: item.iconUrl.trim() } : {}),
      ...overrides,
    }));
    setBusy("bulk");
    try {
      const body = await apiSend<BulkImportConnectorPluginsResult>("admin/connector-catalog/bulk-import", "POST", { items });
      const results = body?.results ?? [];
      setBulkResults(results);
      onSaved();
      const failed = results.filter((item) => item.status === "failed").length;
      if (failed) toast.add({ title: "Some plugins failed", description: `${failed} of ${results.length} failed.`, type: "error" });
      else toast.add({ title: "Plugins imported", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not import plugins", description: errorMessage(cause), type: "error" });
    } finally {
      setBusy("");
    }
  }

  const wide = Boolean(discovered || bulkResults);

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!locked) onOpenChange(next); }}>
      <DialogContent className={cn("grid max-h-[90dvh] min-h-0 grid-cols-[minmax(0,1fr)] gap-4", wide ? "grid-rows-[auto_minmax(0,1fr)_auto] overflow-hidden sm:max-w-3xl" : "overflow-y-auto sm:max-w-lg")}>
        <DialogHeader>
          <DialogTitle className="flex min-w-0 items-center gap-2 pr-8 wrap-anywhere">
            {result && <ConnectorIcon iconKey={result.item.iconKey} iconUrl={result.item.iconUrl} size="sm" />}
            {result ? `Imported ${result.item.displayName}` : bulkResults ? "Import results" : discovered ? "Discovered plugins" : "Import from Git"}
          </DialogTitle>
          {result?.item.plugin?.commitSha && <DialogDescription className="font-mono">{shortSha(result.item.plugin.commitSha)}</DialogDescription>}
          {discovered && !result && !bulkResults && (
            <DialogDescription>
              <span className="font-mono">{shortSha(discovered.commitSha)}</span>
              {plugins.length > 0 ? `, ${plugins.length} ${plugins.length === 1 ? "plugin" : "plugins"}` : ""}
            </DialogDescription>
          )}
        </DialogHeader>
        {result ? (
          <>
            <dl className="flex flex-col gap-3 text-xs">
              <div className="flex items-start justify-between gap-3">
                <dt className="shrink-0 text-muted-foreground">Auth</dt>
                <dd>{authTypeLabel(result.item.defaultAuthType)}</dd>
              </div>
              {result.item.defaultUpstreamUrl && (
                <div className="flex items-start justify-between gap-3">
                  <dt className="shrink-0 text-muted-foreground">Upstream</dt>
                  <dd className="min-w-0 break-words text-right font-mono"><SlashWrap value={result.item.defaultUpstreamUrl} /></dd>
                </div>
              )}
            </dl>
            <Separator />
            <PluginFindings skills={result.discoveredSkills} skipped={result.skippedPaths} />
            <DialogFooter><Button onClick={() => onOpenChange(false)}>Done</Button></DialogFooter>
          </>
        ) : bulkResults ? (
          <>
            <div className="min-h-0 flex-1 overflow-y-auto rounded-lg border">
              <Table aria-label="Import results">
                <TableHeader>
                  <TableRow>
                    <TableHead>Plugin</TableHead>
                    <TableHead className="w-28">Status</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {bulkResults.map((item) => (
                    <TableRow key={`${item.slug}:${item.subpath ?? ""}`}>
                      <TableCell className="min-w-0 whitespace-normal">
                        <div className="flex min-w-0 items-start gap-2">
                          {item.item && <ConnectorIcon iconKey={item.item.iconKey} iconUrl={item.item.iconUrl} size="sm" />}
                          <div className="flex min-w-0 flex-col gap-1">
                            <span className="truncate font-medium">{item.item?.displayName || item.slug}</span>
                            <span className="truncate font-mono text-muted-foreground">{item.slug}</span>
                            {item.item && (
                              <span className="text-muted-foreground">
                                {kindLabel(item.item.kind)}, {authTypeLabel(item.item.defaultAuthType)}
                                {item.item.category ? `, ${item.item.category}` : ""}
                              </span>
                            )}
                            {item.status === "failed" && item.error && (
                              <span className="block min-w-0 truncate text-destructive" title={item.error}>
                                {item.error}
                              </span>
                            )}
                          </div>
                        </div>
                      </TableCell>
                      <TableCell><Badge variant={bulkStatusVariant(item.status)}>{bulkStatusLabel(item.status)}</Badge></TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <DialogFooter><Button onClick={() => onOpenChange(false)}>Done</Button></DialogFooter>
          </>
        ) : discovered ? (
          <>
            <div className="flex min-h-0 flex-col gap-4 overflow-hidden">
              {plugins.length === 0 ? (
                <Empty className="border">
                  <EmptyHeader>
                    <EmptyMedia variant="icon"><PuzzlePieceIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No plugins found</EmptyTitle>
                  </EmptyHeader>
                </Empty>
              ) : (
                <>
                  <div className="min-h-0 flex-1 overflow-y-auto rounded-lg border">
                    <Table aria-label="Discovered plugins">
                      <TableHeader>
                        <TableRow>
                          <TableHead className="w-11">
                            <Checkbox
                              aria-label="Select all plugins"
                              checked={allSelected}
                              indeterminate={selectedCount > 0 && !allSelected}
                              disabled={locked}
                              onCheckedChange={(checked) => setSelected(checked === true ? plugins.map(pluginKey) : [])}
                            />
                          </TableHead>
                          <TableHead>Plugin</TableHead>
                          <TableHead className="hidden w-36 sm:table-cell">Status</TableHead>
                          <TableHead className="hidden w-44 md:table-cell">Path</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {plugins.map((item, index) => {
                          const key = pluginKey(item);
                          const id = `discover-${index}`;
                          const checked = selected.includes(key);
                          const foreignRepo = item.sourceRepo.trim() && discovered.repoUrl.trim() && item.sourceRepo.trim().toLowerCase() !== discovered.repoUrl.trim().toLowerCase();
                          return (
                            <TableRow key={key} data-state={checked ? "selected" : undefined}>
                              <TableCell className="align-top">
                                <Checkbox
                                  id={id}
                                  checked={checked}
                                  disabled={locked}
                                  aria-label={`Select ${pluginLabel(item)}`}
                                  onCheckedChange={(next) => setSelected((current) => next === true ? [...current, key] : current.filter((value) => value !== key))}
                                />
                              </TableCell>
                              <TableCell className="min-w-0 whitespace-normal">
                                <label htmlFor={id} className="flex min-w-0 items-start gap-2">
                                  <ConnectorIcon iconUrl={item.iconUrl} size="sm" />
                                  <span className="flex min-w-0 flex-col gap-0.5">
                                    <span className="truncate font-medium">{pluginLabel(item)}</span>
                                    <span className="truncate font-mono text-muted-foreground">{item.slug}{item.category ? `, ${item.category}` : ""}</span>
                                    <span className="sm:hidden"><Badge variant={discoverStatusVariant(item)}>{discoveredPluginStatus(item)}</Badge></span>
                                    {item.description && <span className="line-clamp-1 wrap-anywhere text-muted-foreground" title={item.description}>{item.description}</span>}
                                    {item.updateAvailable && item.existingSha && <span className="font-mono text-muted-foreground">{shortSha(item.existingSha)}</span>}
                                    {foreignRepo && <span className="truncate font-mono text-muted-foreground" title={item.sourceRepo}>{item.sourceRepo}</span>}
                                  </span>
                                </label>
                              </TableCell>
                              <TableCell className="hidden align-top sm:table-cell"><Badge variant={discoverStatusVariant(item)}>{discoveredPluginStatus(item)}</Badge></TableCell>
                              <TableCell className="hidden min-w-0 truncate align-top font-mono text-muted-foreground md:table-cell" title={item.subpath || undefined}>{item.subpath || "-"}</TableCell>
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                  </div>
                  <Collapsible open={overridesOpen} onOpenChange={setOverridesOpen}>
                    <CollapsibleTrigger render={<Button type="button" variant="ghost" className="w-full justify-between px-0" disabled={locked} />}>
                      Overrides
                      <CaretDownIcon data-icon="inline-end" aria-hidden="true" />
                    </CollapsibleTrigger>
                    <CollapsibleContent>
                      <div className="grid gap-4 pt-2 sm:grid-cols-3">
                        <Field>
                          <FieldLabel htmlFor="discover-category">Category (optional)</FieldLabel>
                          <Input id="discover-category" value={category} disabled={locked} placeholder="cloud" onChange={(event) => setCategory(event.target.value)} />
                        </Field>
                        <Field data-invalid={submitted && iconKeyError ? true : undefined}>
                          <FieldLabel htmlFor="discover-icon-key">Icon key (optional)</FieldLabel>
                          <Input id="discover-icon-key" className="font-mono" list="discover-icon-keys" autoComplete="off" value={iconKey} disabled={locked} placeholder="Auto" aria-invalid={submitted && iconKeyError ? true : undefined} onChange={(event) => setIconKey(event.target.value)} />
                          <datalist id="discover-icon-keys">{connectorIconKeys.map((key) => <option key={key} value={key} />)}</datalist>
                          {submitted && iconKeyError && <FieldError>{iconKeyError}</FieldError>}
                        </Field>
                        <Field data-invalid={submitted && iconUrlError ? true : undefined}>
                          <FieldLabel htmlFor="discover-icon-url">Icon URL (optional)</FieldLabel>
                          <Input id="discover-icon-url" className="font-mono" autoComplete="off" value={iconUrl} disabled={locked} placeholder="https://example.com/icon.png" aria-invalid={submitted && iconUrlError ? true : undefined} onChange={(event) => setIconUrl(event.target.value)} />
                          {submitted && iconUrlError && <FieldError>{iconUrlError}</FieldError>}
                        </Field>
                      </div>
                    </CollapsibleContent>
                  </Collapsible>
                </>
              )}
              {selectedCount > bulkImportMaxItems && <p className="text-destructive" role="alert">Select at most {bulkImportMaxItems} plugins.</p>}
            </div>
            <DialogFooter className="sm:flex-wrap">
              <Button type="button" variant="outline" disabled={locked} onClick={() => { setDiscovered(undefined); setSelected([]); setSubmitted(false); }}>Back</Button>
              <Button type="button" disabled={locked || selectedCount === 0 || selectedCount > bulkImportMaxItems} onClick={() => void importSelected()}>
                {busy === "bulk" && <Spinner data-icon="inline-start" />}
                {selectedCount > 0 ? `Import ${selectedCount} selected` : "Import selected"}
              </Button>
            </DialogFooter>
          </>
        ) : (
          <form onSubmit={(event) => void save(event)} className="flex min-h-0 flex-col gap-4">
            <FieldGroup>
              <Field data-invalid={submitted && slugError ? true : undefined}>
                <FieldLabel htmlFor="import-slug">Slug</FieldLabel>
                <Input id="import-slug" className="font-mono" value={slug} disabled={locked} required placeholder="vercel" aria-invalid={submitted && slugError ? true : undefined} onChange={(event) => setSlug(event.target.value)} />
                {submitted && slugError && <FieldError>{slugError}</FieldError>}
              </Field>
              <Field data-invalid={submitted && repoError ? true : undefined}>
                <FieldLabel htmlFor="import-repo">Repository URL</FieldLabel>
                <Input id="import-repo" className="font-mono" value={repoUrl} disabled={locked} required placeholder="https://github.com/vercel/vercel-plugin" aria-invalid={submitted && repoError ? true : undefined} onChange={(event) => setRepoUrl(event.target.value)} />
                {submitted && repoError && <FieldError>{repoError}</FieldError>}
              </Field>
              <Field data-invalid={submitted && pinError ? true : undefined}>
                <FieldLabel htmlFor="import-pin">Version</FieldLabel>
                <ToggleGroup aria-label="Version source" variant="outline" size="sm" spacing={0} className="max-w-full" value={[pin]} onValueChange={(values) => { const next = values[0]; if (next === "ref" || next === "sha") setPin(next); }}>
                  <ToggleGroupItem value="ref">Branch or tag</ToggleGroupItem>
                  <ToggleGroupItem value="sha">Commit SHA</ToggleGroupItem>
                </ToggleGroup>
                {pin === "ref" ? (
                  <Input id="import-pin" className="font-mono" value={gitRef} disabled={locked} required placeholder="main" aria-invalid={submitted && pinError ? true : undefined} onChange={(event) => setGitRef(event.target.value)} />
                ) : (
                  <Input id="import-pin" className="font-mono" value={commitSha} disabled={locked} required placeholder="40-character SHA" aria-invalid={submitted && pinError ? true : undefined} onChange={(event) => setCommitSha(event.target.value)} />
                )}
                {submitted && pinError && <FieldError>{pinError}</FieldError>}
              </Field>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="import-subpath">Subpath (optional)</FieldLabel>
                  <Input id="import-subpath" className="font-mono" value={subpath} disabled={locked} placeholder="plugins/app" onChange={(event) => setSubpath(event.target.value)} />
                </Field>
                <Field>
                  <FieldLabel htmlFor="import-category">Category (optional)</FieldLabel>
                  <Input id="import-category" value={category} disabled={locked} placeholder="cloud" onChange={(event) => setCategory(event.target.value)} />
                </Field>
                <Field data-invalid={submitted && iconKeyError ? true : undefined}>
                  <FieldLabel htmlFor="import-icon-key">Icon key (optional)</FieldLabel>
                  <Input id="import-icon-key" className="font-mono" list="import-icon-keys" autoComplete="off" value={iconKey} disabled={locked} placeholder="Auto" aria-invalid={submitted && iconKeyError ? true : undefined} onChange={(event) => setIconKey(event.target.value)} />
                  <datalist id="import-icon-keys">{connectorIconKeys.map((key) => <option key={key} value={key} />)}</datalist>
                  {submitted && iconKeyError && <FieldError>{iconKeyError}</FieldError>}
                </Field>
                <Field data-invalid={submitted && iconUrlError ? true : undefined}>
                  <FieldLabel htmlFor="import-icon-url">Icon URL (optional)</FieldLabel>
                  <Input id="import-icon-url" className="font-mono" autoComplete="off" value={iconUrl} disabled={locked} placeholder="https://vercel.com/icon.png" aria-invalid={submitted && iconUrlError ? true : undefined} onChange={(event) => setIconUrl(event.target.value)} />
                  {submitted && iconUrlError && <FieldError>{iconUrlError}</FieldError>}
                </Field>
              </div>
            </FieldGroup>
            <DialogFooter className="sm:flex-wrap">
              <Button type="button" variant="outline" disabled={locked} onClick={() => onOpenChange(false)}>Cancel</Button>
              <Button type="button" variant="outline" disabled={locked || !repoUrl.trim()} onClick={() => void discover()}>
                {busy === "discover" && <Spinner data-icon="inline-start" />}
                Discover plugins
              </Button>
              <Button type="submit" disabled={locked || !slug.trim() || !repoUrl.trim()}>
                {busy === "import" && <Spinner data-icon="inline-start" />}
                Import
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

export function CatalogSyncDialog({ item, force, onOpenChange, onSaved }: { item: ConnectorCatalogItem; force?: boolean; onOpenChange: (open: boolean) => void; onSaved: () => void }) {
  const [gitRef, setGitRef] = useState("main");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PluginSyncResult>();

  async function sync(event: React.FormEvent) {
    event.preventDefault();
    setBusy(true);
    try {
      const body = await apiSend<PluginSyncResult>(`admin/connector-catalog/${encodeURIComponent(item.slug)}/sync`, "POST", {
        ...(gitRef.trim() ? { ref: gitRef.trim() } : {}),
        ...(force ? { force: true } : {}),
      });
      if (body) setResult(body);
      onSaved();
    } catch (cause) {
      toast.add({ title: force ? "Could not force re-sync plugin" : "Could not sync plugin", description: errorMessage(cause), type: "error" });
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <DialogContent className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="pr-8 wrap-anywhere">{result ? (result.updated ? "Plugin synced" : "Up to date") : force ? `Force re-sync ${item.displayName}` : `Sync ${item.displayName}`}</DialogTitle>
          <DialogDescription className="wrap-anywhere font-mono">
            {result
              ? result.updated && result.previousSha && result.previousSha !== result.currentSha
                ? `${shortSha(result.previousSha)} to ${shortSha(result.currentSha)}`
                : shortSha(result.currentSha)
              : item.plugin?.sourceRepo}
          </DialogDescription>
        </DialogHeader>
        {result ? (
          <>
            {result.updated && <PluginFindings skills={result.discoveredSkills} skipped={result.skippedPaths} />}
            <DialogFooter><Button onClick={() => onOpenChange(false)}>Done</Button></DialogFooter>
          </>
        ) : (
          <form onSubmit={(event) => void sync(event)} className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="sync-ref">Branch or tag</FieldLabel>
              <Input id="sync-ref" className="font-mono" value={gitRef} disabled={busy} onChange={(event) => setGitRef(event.target.value)} />
            </Field>
            <DialogFooter>
              <Button type="button" variant="outline" disabled={busy} onClick={() => onOpenChange(false)}>Cancel</Button>
              <Button type="submit" disabled={busy}>{busy && <Spinner data-icon="inline-start" />}{force ? "Force re-sync" : "Sync"}</Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

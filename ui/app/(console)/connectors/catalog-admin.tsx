"use client";

import { useState } from "react";
import { OptionSelect } from "@/components/connector-controls";
import { ConnectorIcon, connectorIconKeys } from "@/components/connector-icon";
import { RulesEditor, ToolRulesEditor } from "@/components/connector-policy";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { connectorSend, errorMessage } from "@/lib/connector-client";
import {
  authTypeLabel,
  catalogAuthTypes,
  catalogKinds,
  iconError,
  kindLabel,
  ruleError,
  shortSha,
  slugPattern,
  toolNameError,
  type ConnectorCatalogItem,
  type ConnectorRule,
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
  const [error, setError] = useState("");
  const set = (patch: Partial<CatalogDraft>) => setDraft((current) => ({ ...current, ...patch }));

  async function save(event: React.FormEvent) {
    event.preventDefault();
    const iconKey = draft.iconKey.trim();
    const iconUrl = draft.iconUrl.trim();
    const invalid =
      (!item && !slugPattern.test(draft.slug.trim()) && "Use a lowercase slug with letters, numbers, and hyphens.") ||
      iconError(iconKey, iconUrl) ||
      draft.suggestedRules.map(ruleError).find(Boolean) ||
      draft.suggestedAllowedTools.map((rule) => toolNameError(rule.name)).find(Boolean);
    if (invalid) {
      setError(invalid);
      return;
    }
    setBusy(true);
    setError("");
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
      if (item) await connectorSend(`admin/connector-catalog/${encodeURIComponent(item.slug)}`, "PATCH", body);
      else await connectorSend("admin/connector-catalog", "POST", { slug: draft.slug.trim(), ...body });
      toast.add({
        title: item ? "Template updated" : "Template created",
        description: draft.enabled ? undefined : "Disabled templates are hidden.",
        type: "success",
      });
      onSaved();
      onOpenChange(false);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <SheetContent className="data-[side=right]:w-full data-[side=right]:sm:max-w-xl">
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
                  <Field data-disabled={item ? true : undefined}>
                    <FieldLabel htmlFor="catalog-slug">Slug</FieldLabel>
                    <Input id="catalog-slug" className="font-mono" value={draft.slug} disabled={busy || Boolean(item)} required onChange={(event) => set({ slug: event.target.value })} />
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
                <div className="flex items-start gap-3">
                  <ConnectorIcon className="mt-6" iconKey={draft.iconKey} iconUrl={draft.iconUrl.trim()} />
                  <div className="flex min-w-0 flex-1 flex-col gap-4">
                    <Field>
                      <FieldLabel htmlFor="catalog-icon-key">Icon key</FieldLabel>
                      <Input id="catalog-icon-key" className="font-mono" list="catalog-icon-keys" value={draft.iconKey} disabled={busy} placeholder="github" onChange={(event) => set({ iconKey: event.target.value })} />
                      <datalist id="catalog-icon-keys">{connectorIconKeys.map((key) => <option key={key} value={key} />)}</datalist>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="catalog-icon-url">Icon URL</FieldLabel>
                      <Input id="catalog-icon-url" className="font-mono" value={draft.iconUrl} disabled={busy} placeholder="https://example.com/icon.png" onChange={(event) => set({ iconUrl: event.target.value })} />
                    </Field>
                  </div>
                </div>
              </FieldSet>
              <Separator />
              <FieldSet>
                <FieldLegend>Defaults</FieldLegend>
                <Field>
                  <FieldLabel htmlFor="catalog-url">Upstream URL</FieldLabel>
                  <Input id="catalog-url" className="font-mono" value={draft.defaultUpstreamUrl} disabled={busy} placeholder="https://mcp.example.com" onChange={(event) => set({ defaultUpstreamUrl: event.target.value })} />
                </Field>
                <Field>
                  <FieldLabel htmlFor="catalog-auth">Auth type</FieldLabel>
                  <OptionSelect id="catalog-auth" value={draft.defaultAuthType} disabled={busy} options={(item?.defaultAuthType === "oauth2" ? [...catalogAuthTypes, "oauth2"] : catalogAuthTypes).map((value) => ({ value, label: authTypeLabel(value) }))} onChange={(defaultAuthType) => set({ defaultAuthType })} />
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
              <Separator />
              <FieldSet>
                <FieldLegend>{draft.kind === "mcp" ? "Suggested tools" : "Suggested rules"}</FieldLegend>
                {draft.kind === "mcp"
                  ? <ToolRulesEditor rules={draft.suggestedAllowedTools} disabled={busy} onChange={(suggestedAllowedTools) => set({ suggestedAllowedTools })} />
                  : <RulesEditor rules={draft.suggestedRules} disabled={busy} onChange={(suggestedRules) => set({ suggestedRules })} />}
              </FieldSet>
              <Separator />
              <Field orientation="horizontal">
                <FieldLabel htmlFor="catalog-enabled">Enabled</FieldLabel>
                <Switch id="catalog-enabled" checked={draft.enabled} disabled={busy} onCheckedChange={(enabled) => set({ enabled })} />
              </Field>
              {!draft.enabled && <FieldDescription>Disabled templates can&apos;t be reopened from the catalog.</FieldDescription>}
            </FieldGroup>
          </div>
          <SheetFooter className="border-t">
            {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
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
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2">
        <p className="font-medium">Skills ({skills?.length ?? 0})</p>
        {skills?.length ? (
          <div className="flex flex-wrap gap-1">{skills.map((skill) => <Badge key={skill} variant="outline" className="max-w-full truncate font-mono">{skill}</Badge>)}</div>
        ) : null}
      </div>
      {skipped?.length ? (
        <div className="flex flex-col gap-2">
          <p className="font-medium">Skipped paths ({skipped.length})</p>
          <ul className="flex max-h-40 flex-col gap-1 overflow-y-auto border p-2 font-mono text-muted-foreground">
            {skipped.map((path) => <li key={path} className="wrap-anywhere">{path}</li>)}
          </ul>
        </div>
      ) : null}
    </div>
  );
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
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<PluginImportResult>();

  async function save(event: React.FormEvent) {
    event.preventDefault();
    const sha = commitSha.trim().toLowerCase();
    if (!slugPattern.test(slug.trim())) return setError("Use a lowercase slug with letters, numbers, and hyphens.");
    if (pin === "sha" && !/^[0-9a-f]{40}$/.test(sha)) return setError("Commit SHA must be 40 hex characters.");
    const key = iconKey.trim();
    const url = iconUrl.trim();
    const invalidIcon = iconError(key, url);
    if (invalidIcon) return setError(invalidIcon);
    const icon = { ...(key ? { iconKey: key } : {}), ...(url ? { iconUrl: url } : {}) };
    setBusy(true);
    setError("");
    try {
      const body = await connectorSend<PluginImportResult>("admin/connector-catalog/import", "POST", {
        slug: slug.trim(),
        repoUrl: repoUrl.trim(),
        ...(pin === "sha" ? { commitSha: sha } : { ref: gitRef.trim() }),
        ...(category.trim() ? { category: category.trim() } : {}),
        ...(subpath.trim() ? { subpath: subpath.trim() } : {}),
        ...icon,
      });
      let result = body;
      if (body && ((key && body.item.iconKey !== key) || (url && body.item.iconUrl !== url))) {
        try {
          const item = await connectorSend<ConnectorCatalogItem>(`admin/connector-catalog/${encodeURIComponent(body.item.slug)}`, "PATCH", icon);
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
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex min-w-0 items-center gap-2 pr-8 wrap-anywhere">
            {result && <ConnectorIcon iconKey={result.item.iconKey} iconUrl={result.item.iconUrl} size="sm" />}
            {result ? `Imported ${result.item.displayName}` : "Import from Git"}
          </DialogTitle>
          {result?.item.plugin?.commitSha && <DialogDescription className="font-mono">{shortSha(result.item.plugin.commitSha)}</DialogDescription>}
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
                  <dd className="min-w-0 wrap-anywhere text-right font-mono">{result.item.defaultUpstreamUrl}</dd>
                </div>
              )}
            </dl>
            <Separator />
            <PluginFindings skills={result.discoveredSkills} skipped={result.skippedPaths} />
            <DialogFooter><Button onClick={() => onOpenChange(false)}>Done</Button></DialogFooter>
          </>
        ) : (
          <form onSubmit={(event) => void save(event)} className="flex flex-col gap-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="import-slug">Slug</FieldLabel>
                <Input id="import-slug" className="font-mono" value={slug} disabled={busy} required placeholder="vercel" onChange={(event) => setSlug(event.target.value)} />
              </Field>
              <Field>
                <FieldLabel htmlFor="import-repo">Repository URL</FieldLabel>
                <Input id="import-repo" className="font-mono" value={repoUrl} disabled={busy} required placeholder="https://github.com/owner/plugin" onChange={(event) => setRepoUrl(event.target.value)} />
              </Field>
              <Field>
                <FieldLabel htmlFor="import-pin">Version</FieldLabel>
                <ToggleGroup aria-label="Version source" variant="outline" size="sm" spacing={0} value={[pin]} onValueChange={(values) => { const next = values[0]; if (next === "ref" || next === "sha") setPin(next); }}>
                  <ToggleGroupItem value="ref">Branch or tag</ToggleGroupItem>
                  <ToggleGroupItem value="sha">Commit SHA</ToggleGroupItem>
                </ToggleGroup>
                {pin === "ref" ? (
                  <Input id="import-pin" className="font-mono" value={gitRef} disabled={busy} required placeholder="main" onChange={(event) => setGitRef(event.target.value)} />
                ) : (
                  <Input id="import-pin" className="font-mono" value={commitSha} disabled={busy} required placeholder="40-character SHA" onChange={(event) => setCommitSha(event.target.value)} />
                )}
              </Field>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="import-subpath">Subpath (optional)</FieldLabel>
                  <Input id="import-subpath" className="font-mono" value={subpath} disabled={busy} placeholder="plugins/app" onChange={(event) => setSubpath(event.target.value)} />
                </Field>
                <Field>
                  <FieldLabel htmlFor="import-category">Category (optional)</FieldLabel>
                  <Input id="import-category" value={category} disabled={busy} placeholder="cloud" onChange={(event) => setCategory(event.target.value)} />
                </Field>
                <Field>
                  <FieldLabel htmlFor="import-icon-key">Icon key (optional)</FieldLabel>
                  <Input id="import-icon-key" className="font-mono" list="import-icon-keys" autoComplete="off" value={iconKey} disabled={busy} placeholder="Auto" onChange={(event) => { setIconKey(event.target.value); setError(""); }} />
                  <datalist id="import-icon-keys">{connectorIconKeys.map((key) => <option key={key} value={key} />)}</datalist>
                </Field>
                <Field>
                  <FieldLabel htmlFor="import-icon-url">Icon URL (optional)</FieldLabel>
                  <Input id="import-icon-url" className="font-mono" autoComplete="off" value={iconUrl} disabled={busy} placeholder="https://example.com/icon.png" onChange={(event) => { setIconUrl(event.target.value); setError(""); }} />
                </Field>
              </div>
              {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
            </FieldGroup>
            <DialogFooter>
              <Button type="button" variant="outline" disabled={busy} onClick={() => onOpenChange(false)}>Cancel</Button>
              <Button type="submit" disabled={busy || !slug.trim() || !repoUrl.trim()}>
                {busy && <Spinner data-icon="inline-start" />}
                Import
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

export function CatalogSyncDialog({ item, onOpenChange, onSaved }: { item: ConnectorCatalogItem; onOpenChange: (open: boolean) => void; onSaved: () => void }) {
  const [gitRef, setGitRef] = useState("main");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<PluginSyncResult>();

  async function sync(event: React.FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      const body = await connectorSend<PluginSyncResult>(`admin/connector-catalog/${encodeURIComponent(item.slug)}/sync`, "POST", gitRef.trim() ? { ref: gitRef.trim() } : {});
      if (body) setResult(body);
      onSaved();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{result ? (result.updated ? "Plugin synced" : "Up to date") : `Sync ${item.displayName}`}</DialogTitle>
          <DialogDescription className="wrap-anywhere font-mono">
            {result
              ? result.updated ? `${shortSha(result.previousSha)} to ${shortSha(result.currentSha)}` : shortSha(result.currentSha)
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
            {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
            <DialogFooter>
              <Button type="button" variant="outline" disabled={busy} onClick={() => onOpenChange(false)}>Cancel</Button>
              <Button type="submit" disabled={busy}>{busy && <Spinner data-icon="inline-start" />}Sync</Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

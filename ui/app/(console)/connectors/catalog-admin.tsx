"use client";

import { useState } from "react";
import { toast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { connectorSend } from "@/lib/connector-client";
import { authTypeLabel, catalogAuthTypes, kindLabel, slugPattern, type ConnectorCatalogItem } from "@/lib/connector-types";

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
  iconUrl: string;
  enabled: boolean;
};

const blankDraft: CatalogDraft = {
  slug: "",
  displayName: "",
  description: "",
  category: "general",
  kind: "http",
  defaultAuthType: "bearer",
  defaultUpstreamUrl: "",
  defaultHeaderName: "",
  defaultQueryParam: "",
  iconUrl: "",
  enabled: true,
};

function draftFromItem(item: ConnectorCatalogItem): CatalogDraft {
  return {
    slug: item.slug,
    displayName: item.displayName,
    description: item.description ?? "",
    category: item.category,
    kind: item.kind,
    defaultAuthType: item.defaultAuthType,
    defaultUpstreamUrl: item.defaultUpstreamUrl ?? "",
    defaultHeaderName: item.defaultHeaderName ?? "",
    defaultQueryParam: item.defaultQueryParam ?? "",
    iconUrl: item.iconUrl ?? "",
    enabled: item.enabled,
  };
}

export function CatalogEditorDialog({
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
  const [draft, setDraft] = useState<CatalogDraft>(item ? draftFromItem(item) : blankDraft);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  function reset(next?: ConnectorCatalogItem) {
    setDraft(next ? draftFromItem(next) : blankDraft);
    setError("");
  }

  async function save(event: React.FormEvent) {
    event.preventDefault();
    if (!item && !slugPattern.test(draft.slug.trim())) {
      setError("Use a lowercase slug with letters, numbers, and hyphens.");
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
      defaultHeaderName: draft.defaultHeaderName.trim(),
      defaultQueryParam: draft.defaultQueryParam.trim(),
      iconUrl: draft.iconUrl.trim(),
      enabled: draft.enabled,
    };
    try {
      if (item) {
        await connectorSend(`admin/connector-catalog/${encodeURIComponent(item.slug)}`, "PATCH", body);
        toast.add({ title: "Catalog template updated", type: "success" });
      } else {
        await connectorSend("admin/connector-catalog", "POST", { slug: draft.slug.trim(), ...body });
        toast.add({ title: "Catalog template created", type: "success" });
      }
      onSaved();
      onOpenChange(false);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { onOpenChange(next); if (next) reset(item); }}>
      <DialogContent className="max-h-[min(90dvh,44rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{item ? "Edit catalog template" : "Create catalog template"}</DialogTitle>
          <DialogDescription>Templates store no secrets. Namespaces connect with their own credentials.</DialogDescription>
        </DialogHeader>
        <form onSubmit={(event) => void save(event)}>
          <FieldGroup>
            {!item && (
              <Field>
                <FieldLabel htmlFor="catalog-slug">Slug</FieldLabel>
                <Input id="catalog-slug" className="font-mono" value={draft.slug} onChange={(event) => setDraft({ ...draft, slug: event.target.value })} required />
              </Field>
            )}
            <Field>
              <FieldLabel htmlFor="catalog-name">Display name</FieldLabel>
              <Input id="catalog-name" value={draft.displayName} onChange={(event) => setDraft({ ...draft, displayName: event.target.value })} required />
            </Field>
            <Field>
              <FieldLabel htmlFor="catalog-description">Description</FieldLabel>
              <Textarea id="catalog-description" value={draft.description} onChange={(event) => setDraft({ ...draft, description: event.target.value })} />
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="catalog-category">Category</FieldLabel>
                <Input id="catalog-category" value={draft.category} onChange={(event) => setDraft({ ...draft, category: event.target.value })} />
              </Field>
              <Field>
                <FieldLabel htmlFor="catalog-kind">Kind</FieldLabel>
                <Select items={{ http: "HTTP", mcp: "MCP" }} value={draft.kind} onValueChange={(next) => { if (next) setDraft({ ...draft, kind: next }); }}>
                  <SelectTrigger id="catalog-kind" className="w-full"><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="http">{kindLabel("http")}</SelectItem>
                      <SelectItem value="mcp">{kindLabel("mcp")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            </div>
            <Field>
              <FieldLabel htmlFor="catalog-auth">Default auth</FieldLabel>
              <Select items={Object.fromEntries(catalogAuthTypes.map((value) => [value, authTypeLabel(value)]))} value={draft.defaultAuthType} onValueChange={(next) => { if (next) setDraft({ ...draft, defaultAuthType: next }); }}>
                <SelectTrigger id="catalog-auth" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {catalogAuthTypes.map((value) => <SelectItem key={value} value={value}>{authTypeLabel(value)}</SelectItem>)}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="catalog-url">Default upstream URL</FieldLabel>
              <Input id="catalog-url" value={draft.defaultUpstreamUrl} onChange={(event) => setDraft({ ...draft, defaultUpstreamUrl: event.target.value })} placeholder="https://api.example.com" />
            </Field>
            {draft.defaultAuthType === "header" && (
              <Field>
                <FieldLabel htmlFor="catalog-header">Default header name</FieldLabel>
                <Input id="catalog-header" value={draft.defaultHeaderName} onChange={(event) => setDraft({ ...draft, defaultHeaderName: event.target.value })} />
              </Field>
            )}
            {draft.defaultAuthType === "query" && (
              <Field>
                <FieldLabel htmlFor="catalog-query">Default query parameter</FieldLabel>
                <Input id="catalog-query" value={draft.defaultQueryParam} onChange={(event) => setDraft({ ...draft, defaultQueryParam: event.target.value })} />
              </Field>
            )}
            <Field>
              <FieldLabel htmlFor="catalog-icon">Icon URL</FieldLabel>
              <Input id="catalog-icon" value={draft.iconUrl} onChange={(event) => setDraft({ ...draft, iconUrl: event.target.value })} />
            </Field>
            <Field orientation="horizontal">
              <FieldLabel htmlFor="catalog-enabled">Enabled</FieldLabel>
              <Switch id="catalog-enabled" checked={draft.enabled} onCheckedChange={(enabled) => setDraft({ ...draft, enabled })} />
            </Field>
            {error && <FieldDescription className="text-destructive">{error}</FieldDescription>}
          </FieldGroup>
          <DialogFooter className="mt-4">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>Cancel</Button>
            <Button type="submit" disabled={busy || !draft.displayName.trim()}>
              {busy && <Spinner data-icon="inline-start" />}
              {item ? "Save template" : "Create template"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function CatalogImportDialog({
  open,
  onOpenChange,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: () => void;
}) {
  const [slug, setSlug] = useState("");
  const [repoUrl, setRepoUrl] = useState("");
  const [commitSha, setCommitSha] = useState("");
  const [gitRef, setGitRef] = useState("");
  const [category, setCategory] = useState("");
  const [subpath, setSubpath] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function save(event: React.FormEvent) {
    event.preventDefault();
    const sha = commitSha.trim();
    const ref = gitRef.trim();
    if (!sha && !ref) {
      setError("Enter a 40-character commit SHA or a branch or tag.");
      return;
    }
    if (sha && !/^[0-9a-f]{40}$/.test(sha)) {
      setError("Commit SHA must be 40 lowercase hex characters.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await connectorSend("admin/connector-catalog/import", "POST", {
        slug: slug.trim(),
        repoUrl: repoUrl.trim(),
        ...(sha ? { commitSha: sha } : { ref }),
        ...(category.trim() ? { category: category.trim() } : {}),
        ...(subpath.trim() ? { subpath: subpath.trim() } : {}),
      });
      toast.add({ title: "Plugin imported", type: "success" });
      onSaved();
      onOpenChange(false);
      setSlug("");
      setRepoUrl("");
      setCommitSha("");
      setGitRef("");
      setCategory("");
      setSubpath("");
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[min(90dvh,40rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Import Git plugin</DialogTitle>
          <DialogDescription>Pin an exact commit, or enter a branch or tag for the server to resolve.</DialogDescription>
        </DialogHeader>
        <form onSubmit={(event) => void save(event)}>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="import-slug">Slug</FieldLabel>
              <Input id="import-slug" className="font-mono" value={slug} onChange={(event) => setSlug(event.target.value)} required />
            </Field>
            <Field>
              <FieldLabel htmlFor="import-repo">Repository URL</FieldLabel>
              <Input id="import-repo" value={repoUrl} onChange={(event) => setRepoUrl(event.target.value)} placeholder="https://github.com/owner/plugin" required />
            </Field>
            <Field>
              <FieldLabel htmlFor="import-sha">Commit SHA</FieldLabel>
              <Input id="import-sha" className="font-mono" value={commitSha} onChange={(event) => setCommitSha(event.target.value)} placeholder="40-character SHA" />
            </Field>
            <Field>
              <FieldLabel htmlFor="import-ref">Branch or tag</FieldLabel>
              <Input id="import-ref" value={gitRef} onChange={(event) => setGitRef(event.target.value)} placeholder="main" />
              <FieldDescription>Used only when commit SHA is empty.</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="import-category">Category</FieldLabel>
              <Input id="import-category" value={category} onChange={(event) => setCategory(event.target.value)} />
            </Field>
            <Field>
              <FieldLabel htmlFor="import-subpath">Subpath</FieldLabel>
              <Input id="import-subpath" value={subpath} onChange={(event) => setSubpath(event.target.value)} />
            </Field>
            {error && <FieldDescription className="text-destructive">{error}</FieldDescription>}
          </FieldGroup>
          <DialogFooter className="mt-4">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>Cancel</Button>
            <Button type="submit" disabled={busy || !slug.trim() || !repoUrl.trim()}>
              {busy && <Spinner data-icon="inline-start" />}
              Import plugin
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

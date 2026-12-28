"use client";
import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { MarkdownContent } from "@/components/markdown-content";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { connectorGet } from "@/lib/connector-client";
import type { Connector } from "@/lib/connector-types";
import { ImportSkillButton, skillRequest } from "./skill-client";
import { blankSkill, formatBytes, skillContentLimit, skillImportStorageKey, skillNamePattern, skillPath, skillStats, type Skill, type SkillDraft } from "./skill-types";

function SectionLegend({ step, title }: { step: number; title: string }) {
  return (
    <FieldLegend className="flex items-center gap-2">
      <Badge variant="outline" className="font-mono tabular-nums">{step}</Badge>
      {title}
    </FieldLegend>
  );
}

export function SkillForm({ skill, initial, fromImport = false }: { skill?: Skill; initial?: SkillDraft; fromImport?: boolean }) {
  const router = useRouter();
  const [draft, setDraft] = useState<SkillDraft>(() =>
    skill
      ? { name: skill.name, description: skill.description ?? "", content: skill.content ?? "", enabled: skill.enabled, connectorSlug: skill.connectorSlug ?? "", defaultForNamespace: Boolean(skill.defaultForNamespace) }
      : initial ?? blankSkill,
  );
  const [mode, setMode] = useState<"write" | "preview">("write");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [connectors, setConnectors] = useState<Connector[]>([]);

  useEffect(() => {
    if (!fromImport || skill) return;
    const stored = sessionStorage.getItem(skillImportStorageKey);
    if (!stored) return;
    sessionStorage.removeItem(skillImportStorageKey);
    let imported: SkillDraft;
    try {
      imported = JSON.parse(stored) as SkillDraft;
    } catch {
      return;
    }
    void Promise.resolve().then(() => setDraft({ ...blankSkill, ...imported }));
  }, [fromImport, skill]);

  useEffect(() => {
    const controller = new AbortController();
    void connectorGet<{ connectors: Connector[] | null }>("connectors", controller.signal)
      .then((body) => { if (!controller.signal.aborted) setConnectors(body.connectors ?? []); })
      .catch(() => undefined);
    return () => controller.abort();
  }, []);

  const { bytes, lines } = skillStats(draft.content);
  const tooLarge = bytes > skillContentLimit;
  const cancelHref = skill ? `/skills/${encodeURIComponent(skill.name)}` : "/skills";

  async function save(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || tooLarge) return;
    setBusy(true);
    setError("");
    const name = draft.name.trim();
    const body = {
      description: draft.description.trim(),
      content: draft.content,
      enabled: draft.enabled,
      connectorSlug: draft.connectorSlug.trim(),
      defaultForNamespace: draft.defaultForNamespace,
    };
    try {
      await skillRequest(skill?.name, skill ? "PATCH" : "POST", skill ? body : { name, ...body });
      toast.add({ title: skill ? "Skill updated" : "Skill created", type: "success" });
      // Cache Components keep this form mounted after navigation. Reset so the
      // next Create skill visit starts blank instead of restoring this save.
      if (!skill) {
        setDraft(initial ?? blankSkill);
        setMode("write");
      }
      setError("");
      setBusy(false);
      router.push(`/skills/${encodeURIComponent(skill?.name ?? name)}`);
      router.refresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
      setBusy(false);
    }
  }

  const summaryRows: [string, string][] = [
    ["Path", skillPath(draft.name)],
    ["Lines", lines.toLocaleString()],
    ["Size", formatBytes(bytes)],
    ["Status", draft.enabled ? "Enabled" : "Disabled"],
    ["Connector", draft.connectorSlug || "None"],
    ["Namespace default", draft.defaultForNamespace ? "Yes" : "No"],
  ];

  return (
    <form onSubmit={save} className="grid min-w-0 gap-8 pb-20 xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start xl:pb-0">
      <FieldGroup className="min-w-0">
        <FieldSet className="min-w-0">
          <SectionLegend step={1} title="Details" />
          <div className="grid gap-4 sm:grid-cols-2">
            <Field data-disabled={skill ? true : undefined}>
              <FieldLabel htmlFor="skill-name">Name</FieldLabel>
              <Input
                id="skill-name"
                autoComplete="off"
                className="font-mono"
                required
                pattern={skillNamePattern}
                disabled={Boolean(skill) || busy}
                value={draft.name}
                onChange={(event) => setDraft({ ...draft, name: event.target.value })}
                placeholder="code-review"
              />
              {skill && <FieldDescription>Can&apos;t be renamed.</FieldDescription>}
            </Field>
            <Field>
              <FieldLabel htmlFor="skill-description">Description</FieldLabel>
              <Input
                id="skill-description"
                autoComplete="off"
                disabled={busy}
                value={draft.description}
                onChange={(event) => setDraft({ ...draft, description: event.target.value })}
                placeholder="Review diffs for correctness and style"
              />
            </Field>
          </div>
        </FieldSet>

        <Separator />

        <FieldSet className="min-w-0">
          <SectionLegend step={2} title="Instructions" />
          <div className="flex flex-wrap items-center justify-end gap-3">
            <div className="flex items-center gap-2">
              {!skill && <ImportSkillButton size="sm" onImport={(imported) => { setDraft(imported); setMode("write"); }} />}
              <ToggleGroup
                aria-label="Editor mode"
                value={[mode]}
                onValueChange={(values) => { const next = values[0]; if (next === "write" || next === "preview") setMode(next); }}
                variant="outline"
                size="sm"
                spacing={0}
              >
                <ToggleGroupItem value="write">Write</ToggleGroupItem>
                <ToggleGroupItem value="preview">Preview</ToggleGroupItem>
              </ToggleGroup>
            </div>
          </div>
          <Field data-invalid={tooLarge || undefined}>
            <FieldLabel htmlFor="skill-content" className="sr-only">Instructions</FieldLabel>
            {mode === "write" ? (
              <Textarea
                id="skill-content"
                rows={18}
                className="min-h-96 field-sizing-fixed font-mono"
                aria-invalid={tooLarge || undefined}
                disabled={busy}
                value={draft.content}
                onChange={(event) => setDraft({ ...draft, content: event.target.value })}
                placeholder="# Code review"
              />
            ) : (
              <Card className="min-h-[28rem]">
                <CardContent>
                  {draft.content.trim() ? <MarkdownContent content={draft.content} /> : <p className="text-sm text-muted-foreground">Nothing to preview yet.</p>}
                </CardContent>
              </Card>
            )}
            {tooLarge && <FieldDescription>Must be under 250 KB.</FieldDescription>}
          </Field>
        </FieldSet>

        <Separator />

        <FieldSet className="min-w-0">
          <SectionLegend step={3} title="Delivery" />
          <FieldDescription>Bind a skill on an agent page, or deliver it automatically with the options below.</FieldDescription>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="skill-connector">Connector</FieldLabel>
              <Select
                items={{ __none__: "None", ...(draft.connectorSlug ? { [draft.connectorSlug]: draft.connectorSlug } : {}), ...Object.fromEntries(connectors.map((item) => [item.slug, item.displayName || item.slug])) }}
                value={draft.connectorSlug || "__none__"}
                disabled={busy}
                onValueChange={(next) => { if (next) setDraft({ ...draft, connectorSlug: next === "__none__" ? "" : next }); }}
              >
                <SelectTrigger id="skill-connector" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="__none__">None</SelectItem>
                    {draft.connectorSlug && !connectors.some((item) => item.slug === draft.connectorSlug) && <SelectItem value={draft.connectorSlug}>{draft.connectorSlug}</SelectItem>}
                    {connectors.map((item) => <SelectItem key={item.slug} value={item.slug}>{item.displayName || item.slug}</SelectItem>)}
                  </SelectGroup>
                </SelectContent>
              </Select>
              <FieldDescription>Delivered whenever this connector is bound to a run.</FieldDescription>
            </Field>
            <Field orientation="horizontal" className="sm:pt-6">
              <FieldContent>
                <FieldLabel htmlFor="skill-default">Namespace default</FieldLabel>
                <FieldDescription>Delivered to every agent run in this namespace.</FieldDescription>
              </FieldContent>
              <Switch id="skill-default" checked={draft.defaultForNamespace} disabled={busy} onCheckedChange={(defaultForNamespace) => setDraft({ ...draft, defaultForNamespace })} />
            </Field>
          </div>
        </FieldSet>
      </FieldGroup>

      <div className="flex min-w-0 flex-col gap-2 xl:sticky xl:top-4">
        <Card>
          <CardHeader>
            <CardTitle>Summary</CardTitle>
            <CardAction className="max-w-32 truncate font-mono text-xs text-muted-foreground">{draft.name.trim() || "unnamed"}</CardAction>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <dl className="flex flex-col gap-3 text-xs">
              {summaryRows.map(([label, value]) => (
                <div key={label} className="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between sm:gap-3">
                  <dt className="shrink-0 text-muted-foreground">{label}</dt>
                  <dd className="min-w-0 wrap-anywhere font-mono sm:text-right" title={value}>{value}</dd>
                </div>
              ))}
            </dl>
            <Separator />
            <Field orientation="horizontal">
              <FieldLabel htmlFor="skill-enabled">Enabled</FieldLabel>
              <Switch id="skill-enabled" checked={draft.enabled} disabled={busy} onCheckedChange={(enabled) => setDraft({ ...draft, enabled })} />
            </Field>
            {error && (
              <Alert variant="destructive">
                <AlertDescription>{error}</AlertDescription>
              </Alert>
            )}
          </CardContent>
          <CardFooter className="hidden flex-col gap-2 xl:flex">
            <Button type="submit" className="w-full" disabled={busy || tooLarge || !draft.name.trim()}>
              {busy && <Spinner data-icon="inline-start" />}
              {busy ? "Saving…" : skill ? "Save changes" : "Create skill"}
            </Button>
            <Button className="w-full" variant="outline" nativeButton={false} render={<Link href={cancelHref} />}>Cancel</Button>
          </CardFooter>
        </Card>
      </div>
      <div className="sticky bottom-0 z-20 col-span-full -mx-4 border-t bg-background/95 px-4 py-3 backdrop-blur-sm lg:-mx-8 lg:px-8 xl:hidden">
        <div className="flex gap-2">
          <Button type="submit" className="flex-1" disabled={busy || tooLarge || !draft.name.trim()}>
            {busy && <Spinner data-icon="inline-start" />}
            {busy ? "Saving…" : skill ? "Save changes" : "Create skill"}
          </Button>
          <Button variant="outline" nativeButton={false} render={<Link href={cancelHref} />}>Cancel</Button>
        </div>
      </div>
    </form>
  );
}

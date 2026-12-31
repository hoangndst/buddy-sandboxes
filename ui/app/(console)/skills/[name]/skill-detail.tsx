"use client";
import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { CopySimpleIcon, PencilSimpleIcon, TrashIcon } from "@phosphor-icons/react";
import { RelativeTime } from "@/components/local-time";
import { CopyButton } from "@/components/copy-button";
import { MarkdownContent } from "@/components/markdown-content";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldLabel } from "@/components/ui/field";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { shortSha } from "@/lib/connector-types";
import { copySkillYaml, skillRequest } from "../skill-client";
import { formatBytes, skillPath, skillStats, type Skill } from "../skill-types";

export function SkillHeaderActions({ skill }: { skill: Skill }) {
  const href = `/skills/${encodeURIComponent(skill.name)}`;
  return (
    <div className="flex flex-wrap gap-2">
      <Button variant="outline" onClick={() => void copySkillYaml(skill)}>
        <CopySimpleIcon data-icon="inline-start" aria-hidden="true" />
        Copy YAML
      </Button>
      <Button variant="outline" nativeButton={false} render={<Link href={`/skills/new?from=${encodeURIComponent(skill.name)}`} />}>Duplicate</Button>
      <Button nativeButton={false} render={<Link href={`${href}/edit`} />}>
        <PencilSimpleIcon data-icon="inline-start" aria-hidden="true" />
        Edit
      </Button>
    </div>
  );
}

export function SkillContentView({ skill }: { skill: Skill }) {
  const [mode, setMode] = useState<"rendered" | "source">("rendered");
  const content = skill.content ?? "";
  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle className="font-mono">SKILL.md</CardTitle>
        <CardAction className="flex items-center gap-1">
          <ToggleGroup
            aria-label="Content view"
            value={[mode]}
            onValueChange={(values) => { const next = values[0]; if (next === "rendered" || next === "source") setMode(next); }}
            variant="outline"
            size="sm"
            spacing={0}
          >
            <ToggleGroupItem value="rendered">Preview</ToggleGroupItem>
            <ToggleGroupItem value="source">Source</ToggleGroupItem>
          </ToggleGroup>
          {content && <CopyButton value={content} label="Instructions" />}
        </CardAction>
      </CardHeader>
      <CardContent>
        {!content.trim() ? (
          <Empty>
            <EmptyHeader>
              <EmptyTitle>No instructions yet</EmptyTitle>
            </EmptyHeader>
          </Empty>
        ) : mode === "rendered" ? (
          <MarkdownContent content={content} />
        ) : (
          <pre className="overflow-x-auto whitespace-pre-wrap wrap-anywhere font-mono text-xs leading-relaxed">{content}</pre>
        )}
      </CardContent>
    </Card>
  );
}

export function SkillDetailsCard({ skill }: { skill: Skill }) {
  const router = useRouter();
  const [enabled, setEnabled] = useState(skill.enabled);
  const [saved, setSaved] = useState(skill.enabled);
  if (saved !== skill.enabled) {
    setSaved(skill.enabled);
    setEnabled(skill.enabled);
  }
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const { bytes, lines } = skillStats(skill.content ?? "");
  const path = skillPath(skill.name);

  async function toggle(next: boolean) {
    setSaving(true);
    setEnabled(next);
    try {
      await skillRequest(skill.name, "PATCH", { enabled: next });
      toast.add({ title: next ? "Skill enabled" : "Skill disabled", type: "success" });
      router.refresh();
    } catch (cause) {
      setEnabled(!next);
      toast.add({ title: "Could not update skill", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setSaving(false);
    }
  }

  async function remove() {
    setDeleting(true);
    try {
      await skillRequest(skill.name, "DELETE");
      toast.add({ title: "Skill deleted", type: "success" });
      setConfirmOpen(false);
      router.push("/skills");
      router.refresh();
    } catch (cause) {
      toast.add({ title: "Could not delete skill", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setDeleting(false);
    }
  }

  const rows: [string, React.ReactNode, string?][] = [
    ...(skill.sourceType === "git_pointer" ? [["Source", "Git"] as [string, string]] : []),
    ...(skill.defaultForNamespace ? [["Namespace default", "Yes"] as [string, string]] : []),
    ...(skill.connectorSlug ? [["Connector", skill.connectorSlug, skill.connectorSlug] as [string, string, string]] : []),
    ...(skill.sourceRepo ? [["Repository", skill.sourceRepo, skill.sourceRepo] as [string, string, string]] : []),
    ...(skill.pinnedCommitSha ? [["Commit", shortSha(skill.pinnedCommitSha), skill.pinnedCommitSha] as [string, string, string]] : []),
    ...(skill.subpath ? [["Subpath", skill.subpath, skill.subpath] as [string, string, string]] : []),
    ["Lines", lines.toLocaleString()],
    ["Size", formatBytes(bytes)],
    ...(skill.createdAt ? [["Created", <RelativeTime key="created" value={skill.createdAt} />] as [string, React.ReactNode]] : []),
    ["Updated", <RelativeTime key="updated" value={skill.updatedAt} />],
  ];

  return (
    <Card>
      <CardHeader>
        <CardTitle>Details</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Field orientation="horizontal">
          <FieldLabel htmlFor="skill-detail-enabled">Enabled</FieldLabel>
          <Switch id="skill-detail-enabled" checked={enabled} disabled={saving} onCheckedChange={(next) => void toggle(next)} />
        </Field>
        <Separator />
        <div className="flex flex-col gap-1">
          <span className="text-xs text-muted-foreground">Path in sandbox</span>
          <div className="flex items-center gap-1">
            <code className="min-w-0 flex-1 wrap-anywhere font-mono text-xs" title={path}>{path}</code>
            <CopyButton value={path} label="Path" />
          </div>
        </div>
        <dl className="flex flex-col gap-3 text-xs">
          {rows.map(([label, value, title]) => (
            <div key={label} className="flex items-center justify-between gap-3">
              <dt className="shrink-0 text-muted-foreground">{label}</dt>
              <dd className="min-w-0 truncate font-mono tabular-nums" title={title}>{value}</dd>
            </div>
          ))}
        </dl>
      </CardContent>
      <CardFooter>
        <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
          <AlertDialogTrigger render={<Button variant="destructive" className="w-full" disabled={deleting} />}>
            <TrashIcon data-icon="inline-start" aria-hidden="true" />
            Delete skill
          </AlertDialogTrigger>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>Delete {skill.name}?</AlertDialogTitle>
              <AlertDialogDescription>New tasks will no longer receive this skill. This can&apos;t be undone.</AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel disabled={deleting}>Cancel</AlertDialogCancel>
              <AlertDialogAction variant="destructive" disabled={deleting} onClick={() => void remove()}>
                {deleting && <Spinner data-icon="inline-start" />}
                Delete skill
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </CardFooter>
    </Card>
  );
}

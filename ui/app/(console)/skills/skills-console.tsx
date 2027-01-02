"use client";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useStatusState } from "@/hooks/use-query-state";
import { skillStatuses } from "@/lib/query-state";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { DotsThreeIcon, MagnifyingGlassIcon, PlusIcon, ScrollIcon } from "@phosphor-icons/react";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { formatRelativeTime } from "@/lib/relative-time";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { copySkillYaml, ImportSkillButton, skillRequest } from "./skill-client";
import { skillImportStorageKey, skillStats, starterSkills, type Skill, type SkillDraft } from "./skill-types";

type StatusFilter = (typeof skillStatuses)[number];

export function SkillsConsole() {
  const router = useRouter();
  const [skills, setSkills] = useState<Skill[]>();
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [status, setStatus] = useStatusState(skillStatuses, "all");
  const [pending, setPending] = useState<string>();
  const [target, setTarget] = useState<Skill>();
  const [deleting, setDeleting] = useState(false);

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const response = await gatewayClientFetch("/api/gateway/skills", { cache: "no-store", signal });
    if (!response.ok) throw new Error(await readGatewayError(response));
    const body = (await response.json()) as { skills: Skill[] | null };
    if (!signal?.aborted) {
      setSkills(body.skills ?? []);
      setError("");
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause)); });
    return () => controller.abort();
  }, [refresh]);

  const counts = useMemo(() => {
    const all = skills ?? [];
    const enabled = all.filter((skill) => skill.enabled).length;
    return { all: all.length, enabled, disabled: all.length - enabled };
  }, [skills]);

  const visible = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return (skills ?? [])
      .filter((skill) => status === "all" || (status === "enabled" ? skill.enabled : !skill.enabled))
      .filter((skill) => !needle || skill.name.toLowerCase().includes(needle) || (skill.description ?? "").toLowerCase().includes(needle))
      .sort((a, b) => a.name.localeCompare(b.name));
  }, [skills, query, status]);

  function openImported(draft: SkillDraft) {
    sessionStorage.setItem(skillImportStorageKey, JSON.stringify(draft));
    router.push("/skills/new?source=import");
  }

  async function toggle(skill: Skill, enabled: boolean) {
    setPending(skill.name);
    setSkills((current) => current?.map((item) => (item.id === skill.id ? { ...item, enabled } : item)));
    try {
      await skillRequest(skill.name, "PATCH", { enabled });
      await refresh();
    } catch (cause) {
      setSkills((current) => current?.map((item) => (item.id === skill.id ? { ...item, enabled: skill.enabled } : item)));
      toast.add({ title: "Could not update skill", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setPending(undefined);
    }
  }

  async function remove() {
    if (!target) return;
    setDeleting(true);
    try {
      await skillRequest(target.name, "DELETE");
      toast.add({ title: "Skill deleted", type: "success" });
      setTarget(undefined);
      await refresh();
    } catch (cause) {
      toast.add({ title: "Could not delete skill", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setDeleting(false);
    }
  }

  return (
    <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex min-w-0 flex-col gap-1">
          <h1 className="text-2xl font-medium tracking-tight">Skills</h1>
          <p className="text-sm text-muted-foreground">Reusable instructions for agents in this namespace.</p>
        </div>
        <div className="flex w-full flex-wrap gap-2 *:grow sm:w-auto sm:*:grow-0">
          <ImportSkillButton onImport={openImported} />
          <Button nativeButton={false} render={<Link href="/skills/new" />}>
            <PlusIcon data-icon="inline-start" aria-hidden="true" />
            Create skill
          </Button>
        </div>
      </header>

      {error ? (
        <LoadError title="Could not load skills" message={error} onRetry={() => void refresh().catch((cause) => setError(cause instanceof Error ? cause.message : String(cause)))} />
      ) : !skills ? (
        <TableSkeleton label="Loading skills" />
      ) : skills.length === 0 ? (
        <>
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon"><ScrollIcon aria-hidden="true" /></EmptyMedia>
              <EmptyTitle>No skills yet</EmptyTitle>
              <EmptyDescription>Create a skill to share instructions across agents.</EmptyDescription>
            </EmptyHeader>
            <EmptyContent className="flex-row flex-wrap justify-center">
              <Button variant="outline" nativeButton={false} render={<Link href="/skills/new" />}>
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                Create skill
              </Button>
            </EmptyContent>
          </Empty>
          <div data-stagger className="grid gap-4 sm:grid-cols-3">
            {starterSkills.map((template) => (
              <Card key={template.name} size="sm">
                <CardHeader>
                  <CardTitle className="font-mono">{template.name}</CardTitle>
                  <CardDescription>{template.description}</CardDescription>
                </CardHeader>
                <CardFooter className="mt-auto">
                  <Button variant="link" size="sm" className="h-auto p-0" nativeButton={false} render={<Link prefetch={false} href={`/skills/new?template=${encodeURIComponent(template.name)}`} />}>
                    Use template
                  </Button>
                </CardFooter>
              </Card>
            ))}
          </div>
        </>
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <InputGroup className="w-full sm:max-w-xs">
              <InputGroupAddon>
                <MagnifyingGlassIcon aria-hidden="true" />
              </InputGroupAddon>
              <InputGroupInput type="search" aria-label="Search skills" placeholder="Search skills" value={query} onChange={(event) => setQuery(event.target.value)} />
            </InputGroup>
            <ToggleGroup
              aria-label="Filter by status"
              value={[status]}
              onValueChange={(values) => { const next = values[0]; if (skillStatuses.some((status) => status === next)) setStatus(next as StatusFilter); }}
              variant="outline"
              spacing={0}
            >
              <ToggleGroupItem value="all">All <span className="font-mono tabular-nums text-muted-foreground">{counts.all}</span></ToggleGroupItem>
              <ToggleGroupItem value="enabled">Enabled <span className="font-mono tabular-nums text-muted-foreground">{counts.enabled}</span></ToggleGroupItem>
              <ToggleGroupItem value="disabled">Disabled <span className="font-mono tabular-nums text-muted-foreground">{counts.disabled}</span></ToggleGroupItem>
            </ToggleGroup>
          </div>

          {visible.length === 0 ? (
            <Empty className="border">
              <EmptyHeader>
                <EmptyTitle>No matching skills</EmptyTitle>
                <EmptyDescription>Try a different search or status filter.</EmptyDescription>
              </EmptyHeader>
              <EmptyContent><Button variant="outline" onClick={() => { setQuery(""); setStatus("all"); }}>Clear filters</Button></EmptyContent>
            </Empty>
          ) : (
            <div className="min-w-0 overflow-x-auto rounded-lg border">
              <Table className="table-fixed">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-full min-w-0">Skill</TableHead>
                    <TableHead className="hidden w-44 lg:table-cell xl:w-64">Description</TableHead>
                    <TableHead className="hidden w-24 lg:table-cell">Size</TableHead>
                    <TableHead className="hidden w-24 sm:table-cell">Updated</TableHead>
                    <TableHead className="w-18">Enabled</TableHead>
                    <TableHead className="w-14 text-right"><span className="sr-only">Actions</span></TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {visible.map((skill) => {
                    const href = `/skills/${encodeURIComponent(skill.name)}`;
                    const { lines } = skillStats(skill.content ?? "");
                    return (
                      <TableRow key={skill.id}>
                        <TableCell className="min-w-0 whitespace-normal">
                          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
                            <Link prefetch={false} className="block min-w-0 wrap-anywhere font-mono font-medium hover:underline" href={href} title={skill.name}>{skill.name}</Link>
                            {(skill.defaultForNamespace || skill.connectorSlug || skill.sourceType === "git_pointer") && (
                              <span className="flex min-w-0 max-w-full flex-wrap gap-1">
                                {skill.defaultForNamespace && <Badge variant="secondary" className="max-w-full"><span className="truncate">Namespace default</span></Badge>}
                                {skill.connectorSlug && <Badge variant="outline" className="max-w-full font-mono" title={`Connector ${skill.connectorSlug}`}><span className="truncate">{skill.connectorSlug}</span></Badge>}
                                {skill.sourceType === "git_pointer" && <Badge variant="muted">Git</Badge>}
                              </span>
                            )}
                          </div>
                        </TableCell>
                        <TableCell className="hidden max-w-96 whitespace-normal wrap-anywhere text-muted-foreground lg:table-cell" title={skill.description || undefined}>{skill.description || "-"}</TableCell>
                        <TableCell className="hidden whitespace-nowrap font-mono text-xs tabular-nums text-muted-foreground lg:table-cell">{lines.toLocaleString()} lines</TableCell>
                        <TableCell className="hidden whitespace-nowrap text-muted-foreground sm:table-cell" title={new Date(skill.updatedAt).toLocaleString()}>{formatRelativeTime(skill.updatedAt)}</TableCell>
                        <TableCell>
                          <Switch aria-label={`${skill.enabled ? "Disable" : "Enable"} ${skill.name}`} checked={skill.enabled} disabled={pending === skill.name} onCheckedChange={(enabled) => void toggle(skill, enabled)} />
                        </TableCell>
                        <TableCell className="text-right">
                          <DropdownMenu>
                            <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${skill.name}`} />}>
                              <DotsThreeIcon weight="bold" />
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                              <DropdownMenuGroup>
                                <DropdownMenuItem render={<Link prefetch={false} href={href} />}>View</DropdownMenuItem>
                                <DropdownMenuItem render={<Link prefetch={false} href={`${href}/edit`} />}>Edit</DropdownMenuItem>
                                <DropdownMenuItem render={<Link prefetch={false} href={`/skills/new?from=${encodeURIComponent(skill.name)}`} />}>Duplicate</DropdownMenuItem>
                                <DropdownMenuItem onClick={() => void copySkillYaml(skill)}>Copy YAML</DropdownMenuItem>
                              </DropdownMenuGroup>
                              <DropdownMenuSeparator />
                              <DropdownMenuGroup>
                                <DropdownMenuItem variant="destructive" onClick={() => setTarget(skill)}>Delete</DropdownMenuItem>
                              </DropdownMenuGroup>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          )}
        </>
      )}

      <AlertDialog open={Boolean(target)} onOpenChange={(open) => { if (!open && !deleting) setTarget(undefined); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete {target?.name}?</AlertDialogTitle>
            <AlertDialogDescription>New tasks will no longer receive this skill. This can&apos;t be undone.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={deleting} onClick={() => void remove()}>Delete skill</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { ScrollIcon, MagnifyingGlassIcon } from "@phosphor-icons/react";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { toast } from "@/components/ui/toast";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { apiGet, apiSend, errorMessage } from "@/lib/api-client";
import type { Skill } from "@/app/(console)/skills/skill-types";

export function AgentSkills({ agentId, canManage, connectorSlugs }: { agentId: string; canManage: boolean; connectorSlugs: string[] }) {
  const [skills, setSkills] = useState<Skill[]>();
  const [bound, setBound] = useState<Skill[]>();
  const [error, setError] = useState("");
  const [pending, setPending] = useState<string>();
  const [query, setQuery] = useState("");

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [all, assigned] = await Promise.all([
      apiGet<{ skills: Skill[] | null }>("skills", signal),
      apiGet<{ skills: Skill[] | null }>(`agents/${encodeURIComponent(agentId)}/skills`, signal),
    ]);
    if (signal?.aborted) return;
    setSkills(all.skills ?? []);
    setBound(assigned.skills ?? []);
    setError("");
  }, [agentId]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => { if (!controller.signal.aborted) setError(errorMessage(cause)); });
    return () => controller.abort();
  }, [refresh]);

  const boundIds = useMemo(() => new Set((bound ?? []).map((skill) => skill.id)), [bound]);

  function inherited(skill: Skill) {
    if (!skill.enabled) return undefined;
    if (skill.connectorSlug && connectorSlugs.includes(skill.connectorSlug)) return `From ${skill.connectorSlug}`;
    if (skill.defaultForNamespace) return "Namespace default";
    return undefined;
  }

  async function toggle(skill: Skill, next: boolean) {
    if (!canManage) return;
    setPending(skill.id);
    try {
      await apiSend(`agents/${encodeURIComponent(agentId)}/skills/${encodeURIComponent(skill.id)}`, next ? "PUT" : "DELETE");
      setBound((current) => next ? [...(current ?? []), skill] : (current ?? []).filter((item) => item.id !== skill.id));
    } catch (cause) {
      toast.add({ title: "Could not update skill binding", description: errorMessage(cause), type: "error" });
    } finally {
      setPending(undefined);
    }
  }

  const needle = query.trim().toLowerCase();
  const visible = (skills ?? [])
    .filter((skill) => !needle || `${skill.name} ${skill.description ?? ""}`.toLowerCase().includes(needle))
    .sort((a, b) => a.name.localeCompare(b.name));

  if (error) return <LoadError title="Could not load skills" message={error} onRetry={() => void refresh().catch((cause) => setError(errorMessage(cause)))} />;
  if (skills === undefined || bound === undefined) return <TableSkeleton label="Loading agent skills" rows={2} />;
  if (skills.length === 0) return <Empty className="border"><EmptyHeader><EmptyMedia variant="icon"><ScrollIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No skills</EmptyTitle></EmptyHeader></Empty>;

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <InputGroup className="w-full sm:max-w-xs">
        <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
        <InputGroupInput type="search" aria-label="Search skills" placeholder="Search skills" value={query} onChange={(event) => setQuery(event.target.value)} />
      </InputGroup>
      {visible.length === 0 ? (
        <Empty className="border"><EmptyHeader><EmptyMedia variant="icon"><ScrollIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No matching skills</EmptyTitle></EmptyHeader></Empty>
      ) : (
        <div className="@container min-w-0 overflow-x-auto rounded-lg border">
          <Table className="table-fixed" aria-label="Agent skills">
            <TableHeader>
              <TableRow>
                <TableHead className="w-11"><span className="sr-only">Bound</span></TableHead>
                <TableHead className="w-full min-w-0">Skill</TableHead>
                <TableHead className="hidden w-40 @md:table-cell">Source</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {visible.map((skill) => {
                const source = inherited(skill);
                const badge = !skill.enabled ? <Badge variant="muted">Disabled</Badge> : source ? <Badge variant="secondary" className="max-w-full" title={source}><span className="truncate">{source}</span></Badge> : null;
                return (
                  <TableRow key={skill.id}>
                    <TableCell>
                      <Checkbox
                        aria-label={skill.name}
                        checked={boundIds.has(skill.id)}
                        disabled={!canManage || pending === skill.id}
                        onCheckedChange={(checked) => void toggle(skill, checked === true)}
                      />
                    </TableCell>
                    <TableCell className="min-w-0 whitespace-normal">
                      <Link prefetch={false} className="block truncate font-mono font-medium hover:underline" href={`/skills/${encodeURIComponent(skill.name)}`} title={skill.name}>{skill.name}</Link>
                      {skill.description && <span className="line-clamp-2 wrap-anywhere text-muted-foreground" title={skill.description}>{skill.description}</span>}
                      {badge && <span className="mt-1 block @md:hidden">{badge}</span>}
                    </TableCell>
                    <TableCell className="hidden @md:table-cell">{badge ?? <span className="text-muted-foreground">-</span>}</TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}

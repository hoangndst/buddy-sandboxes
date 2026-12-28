"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { InfoIcon, MagnifyingGlassIcon } from "@phosphor-icons/react";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { connectorGet, connectorSend, errorMessage } from "@/lib/connector-client";
import type { Skill } from "@/app/(console)/skills/skill-types";

export function AgentSkills({ agentId, canManage, connectorSlugs }: { agentId: string; canManage: boolean; connectorSlugs: string[] }) {
  const [skills, setSkills] = useState<Skill[]>();
  const [bound, setBound] = useState<Skill[]>();
  const [error, setError] = useState("");
  const [pending, setPending] = useState<string>();
  const [query, setQuery] = useState("");

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [all, assigned] = await Promise.all([
      connectorGet<{ skills: Skill[] | null }>("skills", signal),
      connectorGet<{ skills: Skill[] | null }>(`agents/${encodeURIComponent(agentId)}/skills`, signal),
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
      await connectorSend(`agents/${encodeURIComponent(agentId)}/skills/${encodeURIComponent(skill.id)}`, next ? "PUT" : "DELETE");
      setBound((current) => next ? [...(current ?? []), skill] : (current ?? []).filter((item) => item.id !== skill.id));
    } catch (cause) {
      toast.add({ title: "Could not update skill binding", description: errorMessage(cause), type: "error" });
    } finally {
      setPending(undefined);
    }
  }

  const delivered = (skills ?? []).filter((skill) => skill.enabled && (boundIds.has(skill.id) || inherited(skill))).length;
  const needle = query.trim().toLowerCase();
  const visible = (skills ?? [])
    .filter((skill) => !needle || `${skill.name} ${skill.description ?? ""}`.toLowerCase().includes(needle))
    .sort((a, b) => a.name.localeCompare(b.name));

  return (
    <Card>
      <CardHeader className="max-sm:grid-cols-1">
        <CardTitle className="flex items-center gap-1">
          Skills
          {skills && bound && <span className="ml-1 font-mono text-xs font-normal tabular-nums text-muted-foreground">{delivered}</span>}
          <Tooltip>
            <TooltipTrigger render={<Button variant="ghost" size="icon-xs" aria-label="How skills are delivered" />}>
              <InfoIcon aria-hidden="true" />
            </TooltipTrigger>
            <TooltipContent>
              <p>Runs receive enabled skills bound to this agent, then skills tied to a bound connector, then namespace defaults.</p>
            </TooltipContent>
          </Tooltip>
        </CardTitle>
        <CardDescription>Check a skill to bind it to this agent. Inherited skills are delivered automatically.</CardDescription>
        <CardAction className="max-sm:col-start-1 max-sm:row-span-1 max-sm:row-start-3 max-sm:justify-self-start">
          <Button variant="ghost" size="sm" nativeButton={false} render={<Link href="/skills" />}>View all skills</Button>
        </CardAction>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {error ? (
          <LoadError title="Could not load skills" message={error} onRetry={() => void refresh().catch((cause) => setError(errorMessage(cause)))} />
        ) : skills === undefined || bound === undefined ? (
          <TableSkeleton label="Loading agent skills" rows={2} />
        ) : skills.length === 0 ? (
          <Empty className="border">
            <EmptyHeader><EmptyTitle>No skills in this namespace</EmptyTitle></EmptyHeader>
          </Empty>
        ) : (
          <>
            <InputGroup className="w-full sm:max-w-xs">
              <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
              <InputGroupInput type="search" aria-label="Search skills" placeholder="Search skills" value={query} onChange={(event) => setQuery(event.target.value)} />
            </InputGroup>
            <ul className="flex flex-col divide-y border">
              {visible.map((skill) => {
                const source = inherited(skill);
                const isBound = boundIds.has(skill.id);
                return (
                  <li key={skill.id} className="flex flex-wrap items-start gap-2 p-3">
                    <Field orientation="horizontal" className="min-w-48 flex-1">
                      <Checkbox
                        id={`skill-${skill.id}`}
                        checked={isBound}
                        disabled={!canManage || pending === skill.id}
                        onCheckedChange={(checked) => void toggle(skill, checked === true)}
                      />
                      <FieldContent className="min-w-0">
                        <FieldLabel htmlFor={`skill-${skill.id}`} className="wrap-anywhere font-mono">{skill.name}</FieldLabel>
                        {skill.description && <FieldDescription className="line-clamp-2">{skill.description}</FieldDescription>}
                      </FieldContent>
                    </Field>
                    <div className="flex flex-wrap items-center gap-1">
                      {isBound && <Badge variant="success">Bound</Badge>}
                      {source && <Badge variant="secondary">{source}</Badge>}
                      {!skill.enabled && <Badge variant="muted">Disabled</Badge>}
                      <Button variant="ghost" size="xs" nativeButton={false} render={<Link href={`/skills/${encodeURIComponent(skill.name)}`} />} aria-label={`View ${skill.name}`}>View</Button>
                    </div>
                  </li>
                );
              })}
              {visible.length === 0 && <li className="p-3 text-muted-foreground">No matching skills.</li>}
            </ul>
          </>
        )}
      </CardContent>
    </Card>
  );
}

"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { TableSkeleton } from "@/components/loading-content";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldContent, FieldLabel } from "@/components/ui/field";
import { toast } from "@/components/ui/toast";
import { connectorGet, connectorSend } from "@/lib/connector-client";
import type { Skill } from "@/app/(console)/skills/skill-types";

export function AgentSkills({ agentId, canManage }: { agentId: string; canManage: boolean }) {
  const [skills, setSkills] = useState<Skill[]>();
  const [bound, setBound] = useState<Skill[]>();
  const [error, setError] = useState("");
  const [pending, setPending] = useState<string>();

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
      .catch((cause) => {
        if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
      });
    return () => controller.abort();
  }, [refresh]);

  const boundIds = useMemo(() => new Set((bound ?? []).map((skill) => skill.id)), [bound]);

  async function toggle(skill: Skill, next: boolean) {
    if (!canManage) return;
    setPending(skill.id);
    try {
      if (next) await connectorSend(`agents/${encodeURIComponent(agentId)}/skills/${encodeURIComponent(skill.id)}`, "PUT");
      else await connectorSend(`agents/${encodeURIComponent(agentId)}/skills/${encodeURIComponent(skill.id)}`, "DELETE");
      await refresh();
    } catch (cause) {
      toast.add({ title: "Could not update skill binding", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setPending(undefined);
    }
  }

  return (
    <Card>
      <CardHeader className="max-sm:grid-cols-1">
        <CardTitle>
          Skills
          {bound ? <span className="ml-2 font-mono text-xs font-normal tabular-nums text-muted-foreground">{bound.length}</span> : null}
        </CardTitle>
        <CardAction>
          <Button variant="ghost" size="sm" nativeButton={false} render={<Link href="/skills" />}>View all skills</Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        {error ? (
          <p className="text-sm text-muted-foreground">{error}</p>
        ) : skills === undefined || bound === undefined ? (
          <TableSkeleton label="Loading agent skills" rows={2} />
        ) : skills.length === 0 ? (
          <Empty>
            <EmptyHeader>
              <EmptyTitle>No skills in this namespace</EmptyTitle>
            </EmptyHeader>
          </Empty>
        ) : (
          <div className="flex flex-col gap-2">
            {skills.map((skill) => (
              <Field key={skill.id} orientation="horizontal">
                <Checkbox
                  id={`skill-${skill.id}`}
                  checked={boundIds.has(skill.id)}
                  disabled={!canManage || pending === skill.id}
                  onCheckedChange={(checked) => void toggle(skill, checked === true)}
                />
                <FieldContent>
                  <FieldLabel htmlFor={`skill-${skill.id}`} className="font-mono">{skill.name}</FieldLabel>
                </FieldContent>
              </Field>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

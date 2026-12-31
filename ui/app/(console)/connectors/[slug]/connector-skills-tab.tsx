"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { ScrollIcon, MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";
import type { Skill } from "@/app/(console)/skills/skill-types";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { apiGet, errorMessage } from "@/lib/api-client";
import { catalogSkills, type Connector, type ConnectorCatalogItem } from "@/lib/connector-types";

export type TemplateState = { item?: ConnectorCatalogItem; missing?: boolean; error?: string };

export function useConnectorSkills(slug: string) {
  const [skills, setSkills] = useState<Skill[]>();
  const [error, setError] = useState("");

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const body = await apiGet<{ skills: Skill[] | null }>("skills", signal);
    if (signal?.aborted) return;
    setSkills((body.skills ?? []).filter((skill) => skill.connectorSlug === slug).sort((a, b) => a.name.localeCompare(b.name)));
    setError("");
  }, [slug]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => { if (!controller.signal.aborted) setError(errorMessage(cause)); });
    return () => controller.abort();
  }, [refresh]);

  const retry = () => {
    setError("");
    void refresh().catch((cause) => setError(errorMessage(cause)));
  };
  return { skills, error, retry };
}

type Row = { key: string; name: string; description?: string; href?: string; source: string; note?: string };

export function ConnectorSkillsTab({ connector, template, skills, error, onRetry }: {
  connector: Connector;
  template?: TemplateState;
  skills?: Skill[];
  error: string;
  onRetry: () => void;
}) {
  const [query, setQuery] = useState("");
  const loading = (!skills && !error) || (Boolean(connector.catalogSlug) && !template);
  if (loading) return <TableSkeleton label="Loading connector skills" rows={2} />;

  const own = skills ?? [];
  const ownNames = new Set(own.filter((skill) => skill.enabled).map((skill) => skill.name));
  const rows: Row[] = [
    ...own.map((skill) => ({
      key: skill.id,
      name: skill.name,
      description: skill.description,
      href: `/skills/${encodeURIComponent(skill.name)}`,
      source: "Namespace",
      note: skill.enabled ? undefined : "Disabled",
    })),
    ...catalogSkills(template?.item).map((skill) => ({
      key: `plugin-${skill.name}`,
      name: skill.name,
      description: skill.description,
      source: "Plugin",
      note: ownNames.has(skill.name) ? "Overridden" : undefined,
    })),
  ];

  const needle = query.trim().toLowerCase();
  const visible = rows.filter((row) => !needle || `${row.name} ${row.description ?? ""}`.toLowerCase().includes(needle));
  const create = (
    <Button variant="outline" size="sm" nativeButton={false} render={<Link href={`/skills/new?connector=${encodeURIComponent(connector.slug)}`} />}>
      <PlusIcon data-icon="inline-start" aria-hidden="true" />
      Create skill
    </Button>
  );

  return (
    <div className="flex min-w-0 flex-col gap-4">
      {error && <LoadError title="Could not load namespace skills" message={error} onRetry={onRetry} />}
      {template?.missing && <p className="text-muted-foreground">Template <span className="font-mono">{connector.catalogSlug}</span> is unavailable.</p>}
      {template?.error && <p className="wrap-anywhere text-muted-foreground">Could not load plugin skills: {template.error}</p>}
      {rows.length === 0 ? (
        !error && (
          <Empty className="border">
            <EmptyHeader><EmptyMedia variant="icon"><ScrollIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No skills</EmptyTitle></EmptyHeader>
            <EmptyContent>{create}</EmptyContent>
          </Empty>
        )
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <InputGroup className="min-w-0 flex-1 sm:max-w-xs">
              <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
              <InputGroupInput type="search" aria-label="Search skills" placeholder="Search skills" value={query} onChange={(event) => setQuery(event.target.value)} />
            </InputGroup>
            {create}
          </div>
          {visible.length === 0 ? (
            <Empty className="border"><EmptyHeader><EmptyMedia variant="icon"><ScrollIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No matching skills</EmptyTitle></EmptyHeader></Empty>
          ) : (
            <div className="@container min-w-0 overflow-x-auto rounded-lg border">
              <Table className="table-fixed" aria-label="Connector skills">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-full min-w-0">Skill</TableHead>
                    <TableHead className="hidden w-48 @md:table-cell">Source</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {visible.map((row) => {
                    const badges = (
                      <span className="flex flex-wrap gap-1">
                        <Badge variant={row.href ? "secondary" : "outline"}>{row.source}</Badge>
                        {row.note && <Badge variant="muted">{row.note}</Badge>}
                      </span>
                    );
                    return (
                      <TableRow key={row.key}>
                        <TableCell className="min-w-0 whitespace-normal">
                          {row.href
                            ? <Link className="block truncate font-mono font-medium hover:underline" href={row.href} title={row.name}>{row.name}</Link>
                            : <span className="block truncate font-mono font-medium" title={row.name}>{row.name}</span>}
                          {row.description && <span className="line-clamp-2 wrap-anywhere text-muted-foreground" title={row.description}>{row.description}</span>}
                          <span className="mt-1 block @md:hidden">{badges}</span>
                        </TableCell>
                        <TableCell className="hidden @md:table-cell">{badges}</TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          )}
        </>
      )}
    </div>
  );
}

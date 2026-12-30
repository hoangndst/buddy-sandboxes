"use client";

import Link from "next/link";
import { ArrowRight, Plus } from "@phosphor-icons/react";
import { Buddy } from "@/components/buddy";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { StatusBadge } from "@/components/status-badge";
import { Ticker } from "@/components/ticker";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { UsageChart } from "@/components/usage-chart";
import { useSystemOverview, type OverviewData } from "@/hooks/use-system-status";
import { systemSnapshot, systemStatus } from "@/lib/buddy-mood";
import { shortSandboxImage } from "@/lib/sandbox-image";
import { sandboxDisplayStatus } from "@/lib/sandbox-status";

// Renders the server's data first, then follows the shared poller.
export function Overview({ initial, namespace }: { initial: OverviewData | null; namespace: string }) {
  const live = useSystemOverview(namespace);
  const data = live.data === undefined ? initial : live.data;
  const system = data && systemSnapshot(data);
  const status = systemStatus(system);
  const celebrate = live.finished && status.mood !== "worried";
  const sandboxes = data?.recentSandboxes ?? [];

  const facts: { label: string; value?: number; of?: number; href: string }[] = [
    { label: "Running sandboxes", value: system?.running, of: system?.sandboxes, href: "/sandboxes" },
    { label: "Active tasks", value: data?.tasksActive, href: "/tasks" },
    { label: "Agents", value: data?.agentsTotal, href: "/agents" },
    { label: "Credentials", value: data?.credentialsTotal, href: "/credentials" },
  ];

  return (
    <div className="flex flex-col gap-6">
      <section aria-label="System status" className="overflow-hidden rounded-lg border">
        <div className="flex flex-wrap items-center gap-x-5 gap-y-3 p-4">
          <Buddy mood={celebrate ? "happy" : status.mood} follow className="h-24" />
          <div className="min-w-0 flex-1 basis-48" aria-live="polite">
            <h2 className="wrap-anywhere text-base font-semibold">{celebrate ? "All tasks finished" : status.title}</h2>
            <p className="text-sm text-muted-foreground">{status.detail}</p>
          </div>
          {status.action && (
            <Link prefetch={false} href={status.href} className={buttonVariants({ variant: "outline" })}>{status.action}</Link>
          )}
        </div>
        <dl className="-mb-px grid grid-cols-2 border-t lg:grid-cols-4">
          {facts.map((fact) => (
            <div key={fact.label} className="relative border-b px-4 py-3 odd:border-r hover:bg-muted/50 lg:border-r lg:last:border-r-0">
              <dt className="text-xs text-muted-foreground">
                <Link prefetch={false} href={fact.href} className="after:absolute after:inset-0">{fact.label}</Link>
              </dt>
              <dd className="text-lg font-semibold">
                {fact.value === undefined ? "-" : <Ticker value={fact.value.toLocaleString("en")} />}
                {fact.of !== undefined && <span className="ml-1 text-sm font-normal text-muted-foreground">of {fact.of.toLocaleString("en")}</span>}
              </dd>
            </div>
          ))}
        </dl>
      </section>

      <section aria-label="Usage" className="grid gap-4 lg:grid-cols-2">
        <UsageChart title="Tasks" measure="tasks" data={data?.series24h} />
        <UsageChart title="Tokens" measure="tokens" data={data?.series24h} />
      </section>

      <section aria-labelledby="recent-sandboxes" className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-4">
          <h2 id="recent-sandboxes" className="text-sm font-semibold">Recent sandboxes</h2>
          <Link href="/sandboxes" className={buttonVariants({ variant: "ghost", size: "sm" })}>
            View all
            <ArrowRight data-icon="inline-end" aria-hidden="true" />
          </Link>
        </div>
        {!data ? (
          <LoadError title="Workspace data is unavailable" message="This page updates by itself when the API answers." />
        ) : (
          <Card>
            <CardContent className="overflow-x-auto p-0">
              {sandboxes.length ? (
                <Table className="table-fixed">
                  <TableHeader>
                    <TableRow>
                      <TableHead className="w-full min-w-0">Name</TableHead>
                      <TableHead className="hidden w-56 lg:table-cell">Image</TableHead>
                      <TableHead className="w-36 whitespace-nowrap">Status</TableHead>
                      <TableHead className="hidden w-28 text-right md:table-cell">Created</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {sandboxes.slice(0, 8).map((sandbox) => (
                      <TableRow key={sandbox.name}>
                        <TableCell className="min-w-0 whitespace-normal">
                          <Link prefetch={false} className="block wrap-anywhere font-medium hover:underline" href={`/sandboxes/${encodeURIComponent(sandbox.name)}`}>{sandbox.name}</Link>
                        </TableCell>
                        <TableCell className="hidden truncate text-muted-foreground lg:table-cell" title={sandbox.image || undefined}>{sandbox.image ? shortSandboxImage(sandbox.image) : "-"}</TableCell>
                        <TableCell><StatusBadge status={sandboxDisplayStatus(sandbox)} /></TableCell>
                        <TableCell className="hidden whitespace-nowrap text-right text-muted-foreground md:table-cell"><RelativeTime value={sandbox.createdAt} /></TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              ) : (
                <Empty>
                  <EmptyHeader>
                    <EmptyTitle>No sandboxes yet</EmptyTitle>
                    <EmptyDescription>Start with a container image or Git repository.</EmptyDescription>
                  </EmptyHeader>
                  <Link className={buttonVariants({ variant: "outline" })} href="/sandboxes/new"><Plus data-icon="inline-start" aria-hidden="true" />Create sandbox</Link>
                </Empty>
              )}
            </CardContent>
          </Card>
        )}
      </section>
    </div>
  );
}

"use client";

import Link from "next/link";
import { ArrowRight, CaretRight, CheckCircle, Clock, MoonStars, Plus, SpinnerGap, WarningCircle } from "@phosphor-icons/react";
import { ActivityChart } from "@/components/activity-chart";
import { Buddy } from "@/components/buddy";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { StatusBadge } from "@/components/status-badge";
import { Ticker } from "@/components/ticker";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useSystemOverview, type OverviewData } from "@/hooks/use-system-status";
import { systemSnapshot, systemStatus, type BuddyMood } from "@/lib/buddy-mood";
import { shortSandboxImage } from "@/lib/sandbox-image";
import { sandboxDisplayStatus } from "@/lib/sandbox-status";
import { cn } from "@/lib/utils";

// The mark next to the status line. Same state as Buddy's face, for people who read faster than they look.
const marks: Record<BuddyMood, { icon: typeof Clock; className: string }> = {
  idle: { icon: CheckCircle, className: "text-success" },
  happy: { icon: CheckCircle, className: "text-success" },
  working: { icon: SpinnerGap, className: "animate-spin text-primary" },
  busy: { icon: SpinnerGap, className: "animate-spin text-primary" },
  waiting: { icon: Clock, className: "text-warning" },
  worried: { icon: WarningCircle, className: "text-destructive" },
  lost: { icon: WarningCircle, className: "text-destructive" },
  sleeping: { icon: MoonStars, className: "text-muted-foreground" },
  shy: { icon: CheckCircle, className: "text-success" },
};

function SandboxPanel({ total, running, mood }: { total?: number; running?: number; mood: BuddyMood }) {
  const known = total !== undefined && running !== undefined;
  const rest = known ? Math.max(0, total - running) : 0;
  return (
    <div className="ink-panel relative min-h-40 overflow-clip px-5 pt-4 pb-5">
      <Link prefetch={false} href="/sandboxes" className="rounded-sm text-sm font-medium outline-none after:absolute after:inset-0 hover:underline focus-visible:ring-2 focus-visible:ring-ring/60">Sandboxes</Link>
      <strong className="block text-4xl/tight font-semibold tracking-tight">{known ? <Ticker value={total.toLocaleString("en")} /> : "-"}</strong>
      <div className="mt-3 max-w-[55%]">
        {known && total > 0 && (
          <div className="grow-x flex h-1.5 gap-0.5" aria-hidden="true">
            {running > 0 && <span className="rounded-full bg-primary transition-[flex-grow] duration-300" style={{ flexGrow: running }} />}
            {rest > 0 && <span className="rounded-full bg-foreground/25 transition-[flex-grow] duration-300" style={{ flexGrow: rest }} />}
          </div>
        )}
        <p className="mt-2 text-xs text-muted-foreground">{!known ? "Waiting for the API" : total ? <><span className="font-medium text-foreground">{running.toLocaleString("en")} running</span>, {rest.toLocaleString("en")} not running</> : "None yet"}</p>
      </div>
      {/* Above the panel's link, so a stroke reaches Buddy. */}
      <Buddy mood={mood} follow className="peek absolute -right-2 bottom-1 z-10 h-36" />
    </div>
  );
}

// Renders the server's data first, then follows the shared poller.
export function Overview({ initial, namespace }: { initial: OverviewData | null; namespace: string }) {
  const live = useSystemOverview(namespace);
  const data = live.data === undefined ? initial : live.data;
  const system = data && systemSnapshot(data);
  const status = systemStatus(system);
  const celebrate = live.finished && status.mood !== "worried";
  const mood = celebrate ? "happy" : status.mood;
  const mark = marks[mood];
  const sandboxes = data?.recentSandboxes ?? [];

  const facts: { label: string; value?: number; href: string }[] = [
    { label: "Active tasks", value: data?.tasksActive, href: "/tasks" },
    { label: "Tasks, all time", value: data?.tasksTotal, href: "/tasks" },
    { label: "Agents", value: data?.agentsTotal, href: "/agents" },
    { label: "Credentials", value: data?.credentialsTotal, href: "/credentials" },
  ];

  return (
    <div className="flex flex-col gap-6">
      <section aria-label="Workspace summary" className="grid items-stretch gap-4 lg:grid-cols-[minmax(0,1fr)_19rem]">
        <ActivityChart data={data?.series24h} />
        <Card className="gap-0 overflow-hidden py-0">
          <SandboxPanel total={system?.sandboxes} running={system?.running} mood={mood} />
          <Link prefetch={false} href={status.href} aria-live="polite" title={status.action} className="group/fact flex items-center gap-2 border-b bg-muted/40 px-5 py-2.5 text-sm outline-none hover:bg-muted focus-visible:bg-muted">
            <mark.icon weight="bold" aria-hidden="true" className={cn("size-4 shrink-0", mark.className)} />
            <span className="min-w-0 flex-1 truncate font-medium">{celebrate ? "All tasks finished" : status.title}</span>
            <CaretRight aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground transition-transform group-hover/fact:translate-x-0.5" />
          </Link>
          <ul className="flex flex-1 flex-col divide-y">
            {facts.map((fact) => (
              <li key={fact.label} className="flex flex-1">
                <Link prefetch={false} href={fact.href} className="group/fact flex w-full items-center gap-2 px-5 py-2.5 text-sm outline-none hover:bg-muted/50 focus-visible:bg-muted">
                  <span className="text-muted-foreground">{fact.label}</span>
                  <span className="ml-auto font-semibold tabular-nums">{fact.value === undefined ? "-" : <Ticker value={fact.value.toLocaleString("en")} />}</span>
                  <CaretRight aria-hidden="true" className="size-3.5 text-muted-foreground transition-transform group-hover/fact:translate-x-0.5" />
                </Link>
              </li>
            ))}
          </ul>
        </Card>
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

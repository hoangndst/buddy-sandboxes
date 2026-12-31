"use client";

import { useEffect, type ReactNode } from "react";
import Link from "next/link";
import { ArrowRightIcon, CaretRightIcon, CheckCircleIcon, ClockIcon, CubeIcon, MoonStarsIcon, PlusIcon, SpinnerGapIcon, WarningCircleIcon } from "@phosphor-icons/react";
import { ActivityChart } from "@/components/activity-chart";
import { Buddy } from "@/components/buddy";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { RollingNumber } from "@/components/rolling-number";
import { StatusBadge } from "@/components/status-badge";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Item, ItemActions, ItemContent, ItemGroup, ItemMedia } from "@/components/ui/item";
import { Progress } from "@/components/ui/progress";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { refreshLiveOverview, seedLiveOverview, useLiveOverview } from "@/hooks/use-live-overview";
import { sandboxCounts, workspaceStatus, type BuddyMood, type OverviewData } from "@/lib/buddy-mood";
import { shortSandboxImage } from "@/lib/sandbox-image";
import { sandboxDisplayStatus } from "@/lib/sandbox-status";

const live = <SpinnerGapIcon aria-hidden="true" className="animate-spin text-primary motion-reduce:animate-none" />;
const marks: Record<Exclude<BuddyMood, "happy">, ReactNode> = {
  idle: <CheckCircleIcon aria-hidden="true" className="text-success-foreground" />,
  working: live,
  busy: live,
  waiting: <ClockIcon aria-hidden="true" className="text-warning-foreground" />,
  worried: <WarningCircleIcon aria-hidden="true" className="text-destructive" />,
  lost: <WarningCircleIcon aria-hidden="true" className="text-destructive" />,
  sleeping: <MoonStarsIcon aria-hidden="true" className="text-muted-foreground" />,
};

const caret = <CaretRightIcon aria-hidden="true" className="size-3.5 text-muted-foreground transition-transform duration-150 group-hover/item:translate-x-0.5" />;
const row = "min-h-10 flex-1 flex-nowrap rounded-none px-4 py-2 focus-visible:ring-inset sm:px-5";

export function Overview({ initial, namespace }: { initial: OverviewData | null; namespace: string }) {
  // Declared before the hook's own effect runs, so the shared poller starts from this data.
  useEffect(() => seedLiveOverview(namespace, initial), [namespace, initial]);
  const shared = useLiveOverview(namespace);
  const data = shared.data === undefined ? initial : shared.data;
  const status = workspaceStatus(data);
  const { mood } = status;
  const counts = data ? sandboxCounts(data) : undefined;
  const sandboxes = data?.recentSandboxes ?? [];

  const facts = data ? [
    { label: "Active tasks", value: data.tasksActive, href: "/tasks" },
    { label: "All tasks", value: data.tasksTotal, href: "/tasks" },
    { label: "Agents", value: data.agentsTotal, href: "/agents" },
    { label: "Credentials", value: data.credentialsTotal, href: "/credentials" },
  ].filter((fact) => typeof fact.value === "number") : [];

  const statusContent = (
    <>
      <ItemMedia variant="icon">{marks[mood]}</ItemMedia>
      <ItemContent className="min-w-0"><span className="truncate text-sm font-medium" aria-live="polite">{status.title}</span></ItemContent>
    </>
  );

  return (
    <div className="flex flex-col gap-8">
      <section aria-label="Workspace summary" className="grid items-stretch gap-4 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <ActivityChart data={data?.series24h} unavailable={!data} />
        <Card className="gap-0 py-0">
          <div className="relative min-h-40 border-b bg-secondary/60 px-4 pt-4 pb-5 sm:px-5">
            <Link prefetch={false} href="/sandboxes" className="text-xs font-medium text-muted-foreground outline-none after:absolute after:inset-0 after:rounded-t-lg hover:text-foreground focus-visible:after:ring-2 focus-visible:after:ring-ring focus-visible:after:ring-inset">
              Sandboxes
            </Link>
            <strong className="mt-1 block font-mono text-3xl/tight font-normal tabular-nums">
              {counts ? <RollingNumber value={counts.total.toLocaleString("en")} /> : "-"}
            </strong>
            <div className="mt-4 flex max-w-[calc(100%-8.5rem)] flex-col gap-2">
              {counts && counts.total > 0 && (
                <Progress value={(counts.running / counts.total) * 100} aria-label="Running sandboxes" className="motion-grow-x [&_[data-slot=progress-track]]:h-1.5 [&_[data-slot=progress-track]]:bg-foreground/15" />
              )}
              <p className="text-xs text-muted-foreground">
                {!counts ? "Unavailable" : counts.total ? <><span className="font-medium text-foreground tabular-nums">{counts.running.toLocaleString("en")}</span> running</> : "None yet"}
              </p>
            </div>
            <Buddy mood={mood} interactive className="motion-rise absolute right-1 bottom-1 z-10 h-36" />
          </div>
          <ItemGroup role="presentation" className="flex-1 gap-0 divide-y">
            {data ? (
              <Item variant="muted" className={row} render={<Link prefetch={false} href={status.href} />}>
                {statusContent}
                <ItemActions>{caret}</ItemActions>
              </Item>
            ) : (
              <Item variant="muted" className={row}>{statusContent}</Item>
            )}
            {facts.map((fact) => (
              <Item key={fact.label} className={row} render={<Link prefetch={false} href={fact.href} />}>
                <ItemContent className="text-sm text-muted-foreground transition-colors group-hover/item:text-foreground">{fact.label}</ItemContent>
                <ItemActions>
                  <span className="font-mono text-sm tabular-nums"><RollingNumber value={fact.value!.toLocaleString("en")} /></span>
                  {caret}
                </ItemActions>
              </Item>
            ))}
          </ItemGroup>
        </Card>
      </section>

      <section aria-labelledby="recent-sandboxes" className="flex flex-col gap-3">
        <div className="flex items-center justify-between gap-4">
          <h2 id="recent-sandboxes" className="text-base font-medium">Recent sandboxes</h2>
          <Link href="/sandboxes" className={buttonVariants({ variant: "ghost", size: "sm" })}>
            View all
            <ArrowRightIcon data-icon="inline-end" aria-hidden="true" className="transition-transform group-hover/button:translate-x-0.5" />
          </Link>
        </div>
        {!data ? (
          <LoadError title="Workspace data is unavailable" message="The console keeps retrying in the background." onRetry={() => void refreshLiveOverview()} />
        ) : (
          <Card className="py-0">
            <CardContent className="p-0">
              {sandboxes.length ? (
                <Table className="table-fixed">
                  <TableHeader>
                    <TableRow>
                      <TableHead className="w-full min-w-0">Sandbox</TableHead>
                      <TableHead className="hidden w-56 lg:table-cell">Image</TableHead>
                      <TableHead className="w-32 whitespace-nowrap">Status</TableHead>
                      <TableHead className="hidden w-28 text-right md:table-cell">Created</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {sandboxes.slice(0, 8).map((sandbox) => (
                      <TableRow key={sandbox.name}>
                        <TableCell className="min-w-0 whitespace-normal">
                          <Link prefetch={false} className="block wrap-anywhere font-medium hover:text-primary hover:underline" href={`/sandboxes/${encodeURIComponent(sandbox.name)}`} title={sandbox.name}>{sandbox.name}</Link>
                        </TableCell>
                        <TableCell className="hidden truncate text-muted-foreground lg:table-cell" title={sandbox.image || undefined}>{sandbox.image ? shortSandboxImage(sandbox.image) : "-"}</TableCell>
                        <TableCell className="whitespace-nowrap"><StatusBadge status={sandboxDisplayStatus(sandbox)} /></TableCell>
                        <TableCell className="hidden whitespace-nowrap text-right text-muted-foreground md:table-cell"><RelativeTime value={sandbox.createdAt} /></TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              ) : (
                <Empty>
                  <EmptyHeader>
                    <EmptyMedia variant="icon"><CubeIcon aria-hidden="true" /></EmptyMedia>
                    <EmptyTitle>No sandboxes yet</EmptyTitle>
                    <EmptyDescription>Start with a container image or Git repository.</EmptyDescription>
                  </EmptyHeader>
                  <EmptyContent>
                    <Link className={buttonVariants({ variant: "outline" })} href="/sandboxes/new"><PlusIcon data-icon="inline-start" aria-hidden="true" />Create sandbox</Link>
                  </EmptyContent>
                </Empty>
              )}
            </CardContent>
          </Card>
        )}
      </section>
    </div>
  );
}

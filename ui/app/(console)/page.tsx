import { Suspense } from "react";
import { ConsoleLoading } from "@/app/console-loading";
import { LoadError } from "@/components/load-error";
import { StatusBadge } from "@/components/status-badge";
import { sandboxDisplayStatus } from "@/lib/sandbox-status";
import { shortSandboxImage } from "@/lib/sandbox-image";
import { RelativeTime } from "@/components/local-time";
import { ActivityChart, type ActivityPoint } from "@/components/activity-chart";
import { PageHeader } from "@/components/page-header";
export const instant = false;

import Image from "next/image";
import Link from "next/link";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { ArrowRight, CaretRight, ListChecks, Plus } from "@phosphor-icons/react/dist/ssr";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

type Sandbox = { name: string; phase?: string; suspensionPhase?: string; suspend?: boolean; image?: string; createdAt?: string; namespace?: string; credentialId?: string | null; credentialName?: string | null; credentialService?: string | null };
type OverviewData = {
  namespace: string;
  sandboxesTotal: number;
  sandboxesRunning: number;
  tasksTotal: number;
  tasksActive: number;
  agentsTotal: number;
  credentialsTotal: number;
  series24h?: ActivityPoint[];
  recentSandboxes?: Sandbox[];
};

export const metadata = { title: "Overview" };

export default function Home() {
  return <Suspense fallback={<ConsoleLoading view="overview" label="Loading overview" />}><Overview /></Suspense>;
}

async function Overview() {
  await connection();
  let sandboxes: Sandbox[] = [];
  let sandboxesTotal = 0;
  let running = 0;
  let taskCount = 0;
  let tasksActive = 0;
  let agentsTotal = 0;
  let credentialsTotal = 0;
  let series: ActivityPoint[] = [];
  let failed = false;
  try {
    const overview = await gatewayGet<OverviewData>("overview");
    if (!overview) redirect("/login");
    sandboxes = overview.recentSandboxes ?? [];
    sandboxesTotal = overview.sandboxesTotal ?? sandboxes.length;
    running =
      sandboxesTotal <= sandboxes.length
        ? sandboxes.filter(
            (s) => sandboxDisplayStatus(s).toLowerCase() === "running",
          ).length
        : (overview.sandboxesRunning ?? 0);
    taskCount = overview.tasksTotal ?? 0;
    tasksActive = overview.tasksActive ?? 0;
    agentsTotal = overview.agentsTotal ?? 0;
    credentialsTotal = overview.credentialsTotal ?? 0;
    series = overview.series24h ?? [];
  } catch (error) {
    if (error && typeof error === "object" && "digest" in error) throw error;
    failed = true;
  }
  const idle = Math.max(0, sandboxesTotal - running);
  const facts: { label: string; value: number; href: string }[] = [
    { label: "Active tasks", value: tasksActive, href: "/tasks" },
    { label: "Tasks, all time", value: taskCount, href: "/tasks" },
    { label: "Agents", value: agentsTotal, href: "/agents" },
    { label: "Credentials", value: credentialsTotal, href: "/credentials" },
  ];
  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full max-w-7xl flex-col gap-6">
        <PageHeader
          title="Overview"
          className="mb-0"
          description={failed ? undefined : `${running} of ${sandboxesTotal} sandboxes running`}
          actions={
            <>
              <Link className={buttonVariants({ variant: "outline" })} href="/tasks/new"><ListChecks data-icon="inline-start" aria-hidden="true" />Submit task</Link>
              <Link className={buttonVariants()} href="/sandboxes/new"><Plus data-icon="inline-start" aria-hidden="true" />Create sandbox</Link>
            </>
          }
        />

        <section className="grid items-stretch gap-6 lg:grid-cols-[minmax(0,1fr)_19rem]" aria-label="Workspace summary">
          <ActivityChart data={series} failed={failed} />
          <Card className="gap-0 py-0">
            <div className="ink-panel relative flex flex-col gap-4 overflow-hidden px-5 pt-5 pb-6">
              <Image src="/buddy.svg" width={132} height={132} alt="" aria-hidden="true" className="absolute -right-4 -bottom-5 origin-bottom transition-[rotate] duration-300 hover:-rotate-6 motion-safe:animate-peek" />
              <div className="flex flex-col gap-0.5">
                <span className="text-sm font-medium">Sandboxes</span>
                <strong className="animate-value text-4xl/tight font-semibold tracking-tight tabular-nums">{failed ? "-" : sandboxesTotal}</strong>
              </div>
              {!failed && (
                <div className="flex max-w-40 flex-col gap-2">
                  {sandboxesTotal > 0 && (
                    <div className="flex h-2 origin-left animate-grow-x gap-0.5 overflow-hidden rounded-full" aria-hidden="true">
                      {running > 0 && <span className="rounded-full bg-sidebar-primary" style={{ flexGrow: running }} />}
                      {idle > 0 && <span className="rounded-full bg-sidebar-foreground/25" style={{ flexGrow: idle }} />}
                    </div>
                  )}
                  <span className="text-xs text-muted-foreground"><span className="font-medium text-foreground">{running} running</span>, {idle} not running</span>
                </div>
              )}
            </div>
            <ul className="flex flex-1 flex-col divide-y">
              {facts.map((fact) => (
                <li key={fact.label} className="flex flex-1">
                  <Link prefetch={false} href={fact.href} className="group/fact flex w-full items-center gap-2 px-5 py-2.5 text-sm transition-colors outline-none hover:bg-muted/50 focus-visible:bg-muted">
                    <span className="text-muted-foreground">{fact.label}</span>
                    <span className="ml-auto font-semibold tabular-nums">{failed ? "-" : fact.value.toLocaleString("en")}</span>
                    <CaretRight size={14} aria-hidden="true" className="text-muted-foreground transition-transform group-hover/fact:translate-x-0.5" />
                  </Link>
                </li>
              ))}
            </ul>
          </Card>
        </section>

        <section className="flex flex-col gap-3" aria-labelledby="recent-sandboxes">
          <div className="flex items-center justify-between gap-4">
            <h2 id="recent-sandboxes" className="text-base font-semibold">Recent sandboxes</h2>
            <Link href="/sandboxes" className={buttonVariants({ variant: "ghost", size: "sm" })}>View all<ArrowRight data-icon="inline-end" aria-hidden="true" /></Link>
          </div>
          {failed ? (
            <LoadError title="Workspace data is unavailable" message="Refresh the page to try again." />
          ) : sandboxes.length ? (
            <Card>
              <CardContent className="overflow-x-auto p-0">
                <Table className="table-fixed">
                  <TableHeader>
                    <TableRow>
                      <TableHead className="w-full min-w-0">Sandbox</TableHead>
                      <TableHead className="hidden w-56 lg:table-cell">Image</TableHead>
                      <TableHead className="w-36 whitespace-nowrap">Phase</TableHead>
                      <TableHead className="hidden w-28 text-right md:table-cell">Created</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {sandboxes.slice(0, 8).map((sandbox) => (
                      <TableRow key={sandbox.name}>
                        <TableCell className="min-w-0 whitespace-normal">
                          <Link prefetch={false} className="block wrap-anywhere font-medium hover:text-primary hover:underline" href={`/sandboxes/${encodeURIComponent(sandbox.name)}`} title={sandbox.name}>{sandbox.name}</Link>
                        </TableCell>
                        <TableCell className="hidden truncate font-mono text-xs text-muted-foreground lg:table-cell" title={sandbox.image || undefined}>{sandbox.image ? shortSandboxImage(sandbox.image) : "-"}</TableCell>
                        <TableCell className="whitespace-nowrap"><StatusBadge status={sandboxDisplayStatus(sandbox)} /></TableCell>
                        <TableCell className="hidden whitespace-nowrap text-right text-muted-foreground md:table-cell">{sandbox.createdAt ? <RelativeTime value={sandbox.createdAt} /> : "-"}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </CardContent>
            </Card>
          ) : (
            <Card>
              <CardContent>
                <Empty>
                  <EmptyHeader>
                    <EmptyTitle>No sandboxes yet</EmptyTitle>
                    <EmptyDescription>Start with a container image or Git repository.</EmptyDescription>
                  </EmptyHeader>
                  <Link className={buttonVariants()} href="/sandboxes/new"><Plus data-icon="inline-start" aria-hidden="true" />Create sandbox</Link>
                </Empty>
              </CardContent>
            </Card>
          )}
        </section>
      </div>
    </ConsoleLayout>
  );
}

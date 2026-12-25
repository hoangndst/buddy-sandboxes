import { Suspense } from "react";
import { ConsoleLoading } from "@/app/console-loading";
import { LoadError } from "@/components/load-error";
import { StatusBadge } from "@/components/status-badge";
import { sandboxDisplayStatus } from "@/lib/sandbox-status";
import { formatCompactNumber, formatRelativeTime } from "@/lib/relative-time";
import { UsageSparkline, type SparklinePoint } from "@/components/usage-sparkline";
export const instant = false;

import Link from "next/link";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { ArrowRight, Plus } from "@phosphor-icons/react/dist/ssr";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader } from "@/components/ui/card";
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
  series24h?: SparklinePoint[];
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
  let series: SparklinePoint[] = [];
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
    series = overview.series24h ?? [];
  } catch (error) {
    if (error && typeof error === "object" && "digest" in error) throw error;
    failed = true;
  }
  const tasks24h = series.reduce((sum, point) => sum + (point.tasks ?? 0), 0);
  const tokens24h = series.reduce((sum, point) => sum + (point.tokens ?? 0), 0);
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl">
    <header className="mb-8 flex flex-col justify-between gap-6 sm:flex-row sm:items-end">
      <div className="min-w-0"><h1 className="text-3xl font-medium tracking-tight">Overview</h1></div>
      <Link className={buttonVariants()} href="/sandboxes/new"><Plus data-icon="inline-start" aria-hidden="true"/>Create sandbox</Link>
    </header>
    <section className="mb-8 grid gap-4 sm:grid-cols-3" aria-label="Workspace summary">
      <Card>
        <CardHeader>
          <CardDescription>Sandboxes</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-2">
          <strong className="font-mono text-3xl font-normal tabular-nums">{failed ? "-" : sandboxesTotal}</strong>
          {!failed && <span className="text-xs text-muted-foreground">{running} running</span>}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardDescription>Tasks (24h)</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-2">
          <strong className="font-mono text-3xl font-normal tabular-nums">{failed ? "-" : tasks24h.toLocaleString()}</strong>
          {!failed && <span className="text-xs text-muted-foreground">{taskCount.toLocaleString()} all time, {tasksActive} active</span>}
          {!failed && series.length > 0 && <UsageSparkline data={series} dataKey="tasks" label="Tasks per hour, last 24 hours" />}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardDescription>Tokens (24h)</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-2">
          <strong className="font-mono text-3xl font-normal tabular-nums">{failed ? "-" : formatCompactNumber(tokens24h)}</strong>
          {!failed && <span className="text-xs text-muted-foreground">Input, output, and cached</span>}
          {!failed && series.length > 0 && <UsageSparkline data={series} dataKey="tokens" label="Tokens per hour, last 24 hours" />}
        </CardContent>
      </Card>
    </section>
    <div className="mb-3 mt-8 flex items-baseline justify-between gap-4"><h2 className="text-base font-medium">Recent sandboxes</h2><Link href="/sandboxes" className="text-sm text-primary hover:underline">View all <ArrowRight className="ml-1 inline" size={16} aria-hidden="true"/></Link></div>
    {failed ? <LoadError title="Workspace data is unavailable" message="Refresh the page to try again." /> : sandboxes.length ? <Card><CardContent className="overflow-x-auto p-0"><Table className="table-fixed"><TableHeader><TableRow><TableHead className="w-full min-w-0">Sandbox</TableHead><TableHead className="hidden w-56 lg:table-cell">Image</TableHead><TableHead className="w-28 whitespace-nowrap">Phase</TableHead><TableHead className="hidden w-24 text-right md:table-cell">Created</TableHead></TableRow></TableHeader><TableBody>{sandboxes.slice(0, 8).map((sandbox) => <TableRow key={sandbox.name}><TableCell className="min-w-0 whitespace-normal"><Link prefetch={false} className="block wrap-anywhere font-medium hover:text-primary hover:underline" href={`/sandboxes/${encodeURIComponent(sandbox.name)}`} title={sandbox.name}>{sandbox.name}</Link></TableCell><TableCell className="hidden truncate text-muted-foreground lg:table-cell" title={sandbox.image || undefined}>{sandbox.image ? sandbox.image.split("/").pop() || sandbox.image : "-"}</TableCell><TableCell className="whitespace-nowrap"><StatusBadge status={sandboxDisplayStatus(sandbox)}/></TableCell><TableCell className="hidden whitespace-nowrap text-right text-muted-foreground md:table-cell" title={sandbox.createdAt ? new Date(sandbox.createdAt).toLocaleString() : undefined}>{sandbox.createdAt ? formatRelativeTime(sandbox.createdAt) : "-"}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card> : <Card><CardContent><Empty><EmptyHeader><EmptyTitle>No sandboxes yet</EmptyTitle><EmptyDescription>Start with a container image or Git repository.</EmptyDescription></EmptyHeader><Link className={buttonVariants()} href="/sandboxes/new"><Plus data-icon="inline-start" aria-hidden="true"/>Create sandbox</Link></Empty></CardContent></Card>}
  </div></ConsoleLayout>;
}

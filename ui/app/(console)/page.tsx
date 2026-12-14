import { Suspense } from "react";
import { ConsoleLoading } from "@/app/console-loading";
import { StatusBadge } from "@/components/status-badge";
export const instant = false;

import Link from "next/link";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { ArrowRight, Plus } from "@phosphor-icons/react/dist/ssr";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ToastOnMount } from "@/components/toast-on-mount";

type Sandbox = { name: string; phase?: string; image?: string; createdAt?: string; namespace?: string; credentialId?: string | null; credentialName?: string | null; credentialService?: string | null };
type OverviewData = {
  namespace: string;
  sandboxesTotal: number;
  sandboxesRunning: number;
  tasksTotal: number;
  tasksActive: number;
  agentsTotal: number;
  credentialsTotal: number;
  recentSandboxes?: Sandbox[];
};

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
  let failed = false;
  try {
    const overview = await gatewayGet<OverviewData>("overview");
    if (!overview) redirect("/login");
    sandboxes = overview.recentSandboxes ?? [];
    sandboxesTotal = overview.sandboxesTotal ?? sandboxes.length;
    running = overview.sandboxesRunning ?? 0;
    taskCount = overview.tasksTotal ?? 0;
    tasksActive = overview.tasksActive ?? 0;
  } catch (error) {
    if (error && typeof error === "object" && "digest" in error) throw error;
    failed = true;
  }
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl">
    <header className="mb-8 flex flex-col justify-between gap-6 sm:flex-row sm:items-end">
      <div className="min-w-0"><h1 className="text-3xl font-medium tracking-tight">Your workspaces</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">A live view of the sandbox environments available to your team.</p></div>
      <Link className={buttonVariants()} href="/sandboxes/new"><Plus data-icon="inline-start" aria-hidden="true"/>New sandbox</Link>
    </header>
    <section className="mb-8 grid gap-4 sm:grid-cols-3" aria-label="Workspace summary">
      {[["Sandboxes", failed ? "-" : sandboxesTotal, "Across your namespace"], ["Running now", failed ? "-" : running, "Ready for work"], ["Tasks tracked", failed ? "-" : taskCount, tasksActive ? `${tasksActive} active` : "Recent and active runs"]].map(([label, value, note]) => <Card key={label}><CardContent className="grid gap-2"><span className="text-sm text-muted-foreground">{label}</span><strong className="font-mono text-3xl font-normal tabular-nums">{value}</strong><span className="text-xs text-muted-foreground">{note}</span></CardContent></Card>)}
    </section>
    <div className="mb-3 mt-8 flex items-baseline justify-between gap-4"><h2 className="text-base font-medium">Recent sandboxes</h2><Link href="/sandboxes" className="text-sm text-primary hover:underline">View all <ArrowRight className="ml-1 inline" size={16} aria-hidden="true"/></Link></div>
    {failed ? <ToastOnMount title="Workspace data is unavailable" description="Buddy API did not return the overview. Try again in a moment."/> : sandboxes.length ? <Card className="overflow-x-auto"><CardContent className="p-0"><Table className="min-w-[620px]"><TableHeader><TableRow><TableHead>Sandbox</TableHead><TableHead>Image</TableHead><TableHead>Status</TableHead><TableHead className="text-right">Namespace</TableHead></TableRow></TableHeader><TableBody>{sandboxes.slice(0, 8).map((sandbox) => <TableRow key={sandbox.name}><TableCell><Link className="font-medium hover:text-primary hover:underline" href={`/sandboxes/${encodeURIComponent(sandbox.name)}`}>{sandbox.name}</Link></TableCell><TableCell className="max-w-72 truncate text-muted-foreground">{sandbox.image || "-"}</TableCell><TableCell><StatusBadge status={sandbox.phase}/></TableCell><TableCell className="text-right text-muted-foreground">{sandbox.namespace || "-"}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card> : <Card><CardContent><Empty><EmptyHeader><EmptyTitle>No sandboxes yet</EmptyTitle><EmptyDescription>Create a clean environment from a container image, or seed it from a Git repository.</EmptyDescription></EmptyHeader><Link className={buttonVariants()} href="/sandboxes/new"><Plus data-icon="inline-start" aria-hidden="true"/>Create a sandbox</Link></Empty></CardContent></Card>}
  </div></ConsoleLayout>;
}

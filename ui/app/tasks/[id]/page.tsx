import { StatusBadge } from "@/components/status-badge";
import { MarkdownContent } from "@/components/markdown-content";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { gatewayGet } from "@/lib/gateway";

export const instant = false;

type Task = {
  id: string;
  workspaceName: string;
  prompt: string;
  status: string;
  namespace: string;
  agentId?: string;
  targetBranch?: string;
  maxAttempts: number;
  maxTotalTokens?: number;
  maxCostCents?: number;
  maxTurns?: number;
  usedInputTokens?: number;
  usedOutputTokens?: number;
  usedCachedTokens?: number;
  usedTurns?: number;
  usedCostCents?: number;
  testOracle?: string[];
  createdAt: string;
  updatedAt: string;
};
type Execution = {
  id: string;
  attemptNumber: number;
  status: string;
  sandboxName?: string;
  usedInputTokens?: number;
  usedOutputTokens?: number;
  usedCachedTokens?: number;
  usedTurns?: number;
  usedCostCents?: number;
  errorMessage?: string;
  createdAt: string;
  startedAt?: string;
  completedAt?: string;
};

function date(value?: string) {
  return value ? new Date(value).toLocaleString() : "-";
}

export default async function TaskDetailPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const [task, executions] = await Promise.all([
    gatewayGet<Task>(`tasks/${encodeURIComponent(id)}`),
    gatewayGet<{ executions?: Execution[] }>(`tasks/${encodeURIComponent(id)}/executions`),
  ]);
  if (!task || !executions) redirect("/login");
  if (!task.id) notFound();
  const agent = task.agentId ? await gatewayGet<{ name?: string }>(`agents/${encodeURIComponent(task.agentId)}`).catch(() => null) : null;
  const agentLabel = agent?.name || task.agentId || "-";
  const rows = executions.executions ?? [];
  const workspaceLabel = task.workspaceName || "Scratch workspace";
  const totalTokens = (task.usedInputTokens ?? 0) + (task.usedOutputTokens ?? 0) + (task.usedCachedTokens ?? 0);
  const costLabel = `$${((task.usedCostCents ?? 0) / 100).toFixed(4)}${task.maxCostCents ? ` / $${(task.maxCostCents / 100).toFixed(2)}` : ""}`;
  const tokensLabel = `${totalTokens.toLocaleString()}${task.maxTotalTokens ? ` / ${task.maxTotalTokens.toLocaleString()}` : ""}`;
  const turnsLabel = `${task.usedTurns ?? 0}${task.maxTurns ? ` / ${task.maxTurns}` : ""}`;
  const breadcrumb = <Breadcrumb><BreadcrumbList><BreadcrumbItem><BreadcrumbLink render={<Link href="/tasks"/>}>Tasks</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem><BreadcrumbPage>{workspaceLabel}</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>;

  return <ConsoleLayout breadcrumb={breadcrumb}><div className="mx-auto w-full max-w-7xl">
    <header className="mb-6 flex flex-wrap items-start justify-between gap-4 border-b pb-5">
      <div className="min-w-0"><h1 className="break-words text-3xl font-medium tracking-tight">{workspaceLabel}</h1><p className="mt-2 break-all font-mono text-xs text-muted-foreground">{task.id}</p></div>
      <StatusBadge status={task.status}/>
    </header>

    <div className="grid items-start gap-8 lg:grid-cols-[minmax(0,1fr)_16rem]">
      <aside className="order-2 min-w-0 lg:sticky lg:top-6" aria-label="Task information">
        <Card>
          <CardHeader><CardTitle>Task information</CardTitle></CardHeader>
          <CardContent><dl className="grid gap-4 text-sm">
            {[
              ["Namespace", task.namespace],
              ["Agent", agentLabel],
              ["Target branch", task.targetBranch || "-"],
              ["Max attempts", String(task.maxAttempts)],
              ["Total tokens", tokensLabel],
              ["Cached tokens", String((task.usedCachedTokens ?? 0).toLocaleString())],
              ["Turns", turnsLabel],
              ["Cost", costLabel],
              ["Test oracle", task.testOracle?.length ? task.testOracle.join(", ") : "-"],
              ["Submitted", date(task.createdAt)],
              ["Updated", date(task.updatedAt)],
            ].map(([label, value]) => <div key={label} className="min-w-0"><dt className="mb-1 text-xs text-muted-foreground">{label}</dt><dd className="break-words">{label === "Agent" && task.agentId ? <Link className="hover:underline" href={`/agents/${encodeURIComponent(task.agentId)}`}>{value}</Link> : value}</dd></div>)}
          </dl></CardContent>
        </Card>
      </aside>

      <div className="order-1 grid min-w-0 gap-8">
        <Card>
          <CardHeader><CardTitle>Prompt</CardTitle></CardHeader>
          <CardContent><MarkdownContent content={task.prompt || "No prompt provided."}/></CardContent>
        </Card>

        <section className="min-w-0" aria-labelledby="attempts-heading">
          <div className="mb-4 flex items-baseline justify-between gap-4"><h2 id="attempts-heading" className="text-base font-medium">Execution attempts</h2><span className="font-mono text-xs tabular-nums text-muted-foreground">{rows.length}</span></div>
          {rows.length ? <div className="overflow-x-auto border-y"><Table className="min-w-[840px]"><TableHeader><TableRow><TableHead>Attempt</TableHead><TableHead>Status</TableHead><TableHead>Usage</TableHead><TableHead>Sandbox</TableHead><TableHead>Created</TableHead><TableHead>Started</TableHead><TableHead>Completed</TableHead></TableRow></TableHeader><TableBody>{rows.map((execution) => {
            const execTokens = (execution.usedInputTokens ?? 0) + (execution.usedOutputTokens ?? 0) + (execution.usedCachedTokens ?? 0);
            const execCost = `$${((execution.usedCostCents ?? 0) / 100).toFixed(4)}`;
            return <TableRow key={execution.id}><TableCell><Link className="font-medium hover:underline" href={`/executions/${encodeURIComponent(execution.id)}`}>{execution.attemptNumber}</Link><span className="block font-mono text-xs text-muted-foreground">{execution.id}</span></TableCell><TableCell><StatusBadge status={execution.status}/></TableCell><TableCell className="whitespace-nowrap font-mono text-xs text-muted-foreground">{execTokens.toLocaleString()} tok · {execCost} · {execution.usedTurns ?? 0}t</TableCell><TableCell>{execution.sandboxName ? <Link className="hover:underline" href={`/sandboxes/${encodeURIComponent(execution.sandboxName)}`}>{execution.sandboxName}</Link> : "-"}</TableCell><TableCell className="text-muted-foreground">{date(execution.createdAt)}</TableCell><TableCell className="whitespace-nowrap text-muted-foreground">{date(execution.startedAt)}</TableCell><TableCell className="whitespace-nowrap text-muted-foreground">{date(execution.completedAt)}</TableCell></TableRow>;
          })}</TableBody></Table></div> : <Empty className="border-y py-8"><EmptyHeader><EmptyTitle>No execution attempts</EmptyTitle><EmptyDescription>This task has not started yet.</EmptyDescription></EmptyHeader></Empty>}
        </section>
      </div>
    </div>
  </div></ConsoleLayout>;
}

export const instant = false;

import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ArrowLeft } from "@phosphor-icons/react/dist/ssr";
import { ConsoleLayout } from "@/app/console-layout";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { gatewayGet } from "@/lib/gateway";

type Task = { id: string; workspaceName: string; prompt: string; status: string; namespace: string; agentProfileId?: string; targetBranch?: string; maxAttempts: number; createdAt: string; updatedAt: string };
type Execution = { id: string; attemptNumber: number; status: string; sandboxName?: string; createdAt: string; startedAt?: string; completedAt?: string };

export default async function TaskDetailPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const [task, executions] = await Promise.all([
    gatewayGet<Task>(`tasks/${encodeURIComponent(id)}`),
    gatewayGet<{ executions?: Execution[] }>(`tasks/${encodeURIComponent(id)}/executions`),
  ]);
  if (!task || !executions) redirect("/login");
  if (!task.id) notFound();
  const rows = executions.executions ?? [];
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><div className="mb-6"><Link className={buttonVariants({ variant: "outline", size: "sm" })} href="/tasks"><ArrowLeft data-icon="inline-start" aria-hidden="true"/>Back to tasks</Link></div><header className="mb-8 flex flex-wrap items-center gap-3"><h1 className="text-3xl font-medium tracking-tight">Task</h1><Badge variant={task.status === "running" ? "secondary" : "outline"}>{task.status}</Badge></header>
    <Card className="mb-6"><CardHeader><CardTitle>{task.workspaceName}</CardTitle><CardDescription>{task.id}</CardDescription></CardHeader><CardContent className="grid gap-4 sm:grid-cols-2"><div><h2 className="mb-2 text-sm font-medium">Prompt</h2><p className="whitespace-pre-wrap text-sm text-muted-foreground">{task.prompt}</p></div><div className="grid content-start gap-2 text-sm"><p>Namespace: {task.namespace}</p><p>Agent profile: {task.agentProfileId ?? "Default"}</p><p>Target branch: {task.targetBranch ?? "Default"}</p><p>Max attempts: {task.maxAttempts}</p><p>Updated: {new Date(task.updatedAt).toLocaleString()}</p></div></CardContent></Card>
    <Card><CardHeader><CardTitle>Execution attempts</CardTitle><CardDescription>Inspect worker runs and their output.</CardDescription></CardHeader><CardContent>{rows.length ? <div className="overflow-x-auto"><Table className="min-w-[600px]"><TableHeader><TableRow><TableHead>Attempt</TableHead><TableHead>Status</TableHead><TableHead>Sandbox</TableHead><TableHead>Created</TableHead><TableHead>Started</TableHead></TableRow></TableHeader><TableBody>{rows.map((execution) => <TableRow key={execution.id}><TableCell><Link className="font-medium hover:underline" href={`/executions/${encodeURIComponent(execution.id)}`}>{execution.attemptNumber}</Link><span className="block font-mono text-xs text-muted-foreground">{execution.id}</span></TableCell><TableCell><Badge variant={execution.status === "running" ? "secondary" : "outline"}>{execution.status}</Badge></TableCell><TableCell>{execution.sandboxName ?? "—"}</TableCell><TableCell>{new Date(execution.createdAt).toLocaleString()}</TableCell><TableCell>{execution.startedAt ? new Date(execution.startedAt).toLocaleString() : "—"}</TableCell></TableRow>)}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No execution attempts</EmptyTitle><EmptyDescription>This task has not started an execution yet.</EmptyDescription></EmptyHeader></Empty>}</CardContent></Card>
    </div></ConsoleLayout>;
}

import { StatusBadge } from "@/components/status-badge";
export const instant = false;

import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { ExecutionLogs } from "@/app/executions/execution-logs";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { gatewayGet } from "@/lib/gateway";

type Execution = { id: string; taskId: string; attemptNumber: number; status: string; workspaceName: string; sandboxName?: string; exitCode?: number; errorMessage?: string; verificationPassed?: boolean; verificationOutput?: string; diffStat?: string; createdAt: string; startedAt?: string; completedAt?: string };

export default async function ExecutionPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const execution = await gatewayGet<Execution>(`executions/${encodeURIComponent(id)}`);
  if (!execution) redirect("/login");
  if (!execution.id) notFound();
  const breadcrumb = (
    <Breadcrumb>
      <BreadcrumbList>
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/tasks" />}>Tasks</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem><BreadcrumbLink render={<Link href={`/tasks/${encodeURIComponent(execution.taskId)}`} />}>{execution.workspaceName || "Scratch workspace"}</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem><BreadcrumbPage>Execution {execution.attemptNumber}</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return <ConsoleLayout breadcrumb={breadcrumb}><div className="mx-auto w-full min-w-0 max-w-7xl"><header className="mb-8 flex flex-wrap items-center gap-3"><h1 className="text-3xl font-medium tracking-tight">Execution {execution.attemptNumber}</h1><StatusBadge status={execution.status}/></header>
    <Card className="mb-6 min-w-0"><CardHeader><CardTitle>{execution.workspaceName || "Scratch workspace"}</CardTitle><CardDescription className="break-all font-mono text-xs">{execution.id}</CardDescription></CardHeader><CardContent className="grid min-w-0 gap-2 text-sm sm:grid-cols-2"><p className="min-w-0 break-all">Task: {execution.taskId}</p><p className="min-w-0 break-all">Sandbox: {execution.sandboxName ?? "-"}</p><p>Exit code: {execution.exitCode ?? "-"}</p><p>Verification: {execution.verificationPassed === undefined ? "-" : execution.verificationPassed ? "Passed" : "Failed"}</p><p>Created: {new Date(execution.createdAt).toLocaleString()}</p><p>Started: {execution.startedAt ? new Date(execution.startedAt).toLocaleString() : "-"}</p><p>Completed: {execution.completedAt ? new Date(execution.completedAt).toLocaleString() : "-"}</p>{execution.errorMessage && <p className="min-w-0 break-words sm:col-span-2">Error: {execution.errorMessage}</p>}{execution.diffStat && <p className="min-w-0 break-words sm:col-span-2">Diff: {execution.diffStat}</p>}</CardContent></Card>
    <ExecutionLogs id={execution.id}/>
    {execution.verificationOutput && <Card className="mt-6 min-w-0"><CardHeader><CardTitle>Verification output</CardTitle></CardHeader><CardContent className="min-w-0"><pre className="max-h-96 w-full overflow-auto whitespace-pre-wrap [overflow-wrap:anywhere] bg-muted p-4 font-mono text-xs leading-5">{execution.verificationOutput}</pre></CardContent></Card>}
  </div></ConsoleLayout>;
}

export const instant = false;

import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ArrowLeft } from "@phosphor-icons/react/dist/ssr";
import { ConsoleLayout } from "@/app/console-layout";
import { ExecutionLogs } from "@/app/executions/execution-logs";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { gatewayGet } from "@/lib/gateway";

type Execution = { id: string; taskId: string; attemptNumber: number; status: string; workspaceName: string; sandboxName?: string; exitCode?: number; errorMessage?: string; verificationPassed?: boolean; verificationOutput?: string; diffStat?: string; createdAt: string; startedAt?: string; completedAt?: string };

export default async function ExecutionPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const execution = await gatewayGet<Execution>(`executions/${encodeURIComponent(id)}`);
  if (!execution) redirect("/login");
  if (!execution.id) notFound();
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><div className="mb-6"><Link className={buttonVariants({ variant: "outline", size: "sm" })} href={`/tasks/${encodeURIComponent(execution.taskId)}`}><ArrowLeft data-icon="inline-start" aria-hidden="true"/>Back to task</Link></div><header className="mb-8 flex flex-wrap items-center gap-3"><h1 className="text-3xl font-medium tracking-tight">Execution {execution.attemptNumber}</h1><Badge variant={execution.status === "running" ? "secondary" : "outline"}>{execution.status}</Badge></header>
    <Card className="mb-6"><CardHeader><CardTitle>{execution.workspaceName}</CardTitle><CardDescription>{execution.id}</CardDescription></CardHeader><CardContent className="grid gap-2 text-sm sm:grid-cols-2"><p>Task: {execution.taskId}</p><p>Sandbox: {execution.sandboxName ?? "—"}</p><p>Exit code: {execution.exitCode ?? "—"}</p><p>Verification: {execution.verificationPassed === undefined ? "—" : execution.verificationPassed ? "Passed" : "Failed"}</p><p>Created: {new Date(execution.createdAt).toLocaleString()}</p><p>Started: {execution.startedAt ? new Date(execution.startedAt).toLocaleString() : "—"}</p><p>Completed: {execution.completedAt ? new Date(execution.completedAt).toLocaleString() : "—"}</p>{execution.errorMessage && <p className="sm:col-span-2">Error: {execution.errorMessage}</p>}{execution.diffStat && <p className="sm:col-span-2">Diff: {execution.diffStat}</p>}</CardContent></Card>
    <ExecutionLogs id={execution.id}/>
    {execution.verificationOutput && <Card className="mt-6"><CardHeader><CardTitle>Verification output</CardTitle></CardHeader><CardContent><pre className="max-h-96 overflow-auto bg-muted p-4 font-mono text-xs leading-5">{execution.verificationOutput}</pre></CardContent></Card>}
  </div></ConsoleLayout>;
}

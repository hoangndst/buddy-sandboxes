import { StatusBadge } from "@/components/status-badge";
export const instant = false;

import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { TaskBreadcrumb } from "@/app/tasks/task-breadcrumb";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { gatewayGet } from "@/lib/gateway";

type Task = { id: string; workspaceName: string; prompt: string; status: string; namespace: string; agentId?: string; targetBranch?: string; maxAttempts: number; createdAt: string; updatedAt: string };
type Execution = { id: string; attemptNumber: number; status: string; sandboxName?: string; createdAt: string; startedAt?: string; completedAt?: string };

function date(value?: string) {
  return value ? new Date(value).toLocaleString() : "—";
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
  const rows = executions.executions ?? [];

  return <ConsoleLayout breadcrumb={<TaskBreadcrumb workspaceName={task.workspaceName}/> }><div className="mx-auto w-full max-w-7xl">
    <header className="mb-8 flex flex-wrap items-end justify-between gap-4 border-b pb-5">
      <div className="min-w-0"><p className="mb-1 text-xs text-muted-foreground">Task</p><h1 className="break-words text-3xl font-medium tracking-tight">{task.workspaceName}</h1><p className="mt-2 break-all font-mono text-xs text-muted-foreground">{task.id}</p></div>
      <StatusBadge status={task.status}/>
    </header>

    <div className="grid gap-x-10 gap-y-8 xl:grid-cols-[minmax(0,1fr)_18rem] xl:items-start">
      <section className="min-w-0" aria-labelledby="task-prompt-heading">
        <h2 id="task-prompt-heading" className="text-base font-medium">Prompt</h2>
        <p className="mt-4 max-w-4xl whitespace-pre-wrap break-words text-sm leading-6">{task.prompt || "No prompt provided."}</p>
      </section>

      <aside className="border-t pt-5 xl:row-span-2 xl:border-l xl:border-t-0 xl:pl-7 xl:pt-0" aria-labelledby="task-details-heading">
        <h2 id="task-details-heading" className="text-base font-medium">Task details</h2>
        <dl className="mt-4 divide-y text-sm">
          {[["Namespace", task.namespace], ["Agent", task.agentId || "—"], ["Target branch", task.targetBranch || "—"], ["Max attempts", String(task.maxAttempts)], ["Submitted", date(task.createdAt)], ["Updated", date(task.updatedAt)]].map(([label, value]) => <div key={label} className="grid gap-1 py-3 first:pt-0"><dt className="text-xs text-muted-foreground">{label}</dt><dd className="break-words">{value}</dd></div>)}
        </dl>
      </aside>

      <section className="min-w-0" aria-labelledby="attempts-heading">
        <div className="mb-4 flex items-baseline justify-between gap-4"><h2 id="attempts-heading" className="text-base font-medium">Execution attempts</h2><span className="font-mono text-xs tabular-nums text-muted-foreground">{rows.length}</span></div>
        {rows.length ? <div className="overflow-x-auto border-y"><Table className="min-w-[640px]"><TableHeader><TableRow><TableHead>Attempt</TableHead><TableHead>Status</TableHead><TableHead>Sandbox</TableHead><TableHead>Created</TableHead><TableHead>Started</TableHead></TableRow></TableHeader><TableBody>{rows.map((execution) => <TableRow key={execution.id}><TableCell><Link className="font-medium hover:underline" href={`/executions/${encodeURIComponent(execution.id)}`}>{execution.attemptNumber}</Link><span className="block font-mono text-xs text-muted-foreground">{execution.id}</span></TableCell><TableCell><StatusBadge status={execution.status}/></TableCell><TableCell>{execution.sandboxName ? <Link className="hover:underline" href={`/sandboxes/${encodeURIComponent(execution.sandboxName)}`}>{execution.sandboxName}</Link> : "—"}</TableCell><TableCell className="text-muted-foreground">{date(execution.createdAt)}</TableCell><TableCell className="text-muted-foreground">{date(execution.startedAt)}</TableCell></TableRow>)}</TableBody></Table></div> : <Empty className="border-y py-8"><EmptyHeader><EmptyTitle>No execution attempts</EmptyTitle><EmptyDescription>This task has not started yet.</EmptyDescription></EmptyHeader></Empty>}
      </section>
    </div>
  </div></ConsoleLayout>;
}

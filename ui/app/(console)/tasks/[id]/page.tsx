import { CredentialName } from "@/components/credential-name";
import type { CredentialBinding } from "@/lib/credential-label";
import { StatusBadge } from "@/components/status-badge";
import { MarkdownContent } from "@/components/markdown-content";
import { CopyResponseButton } from "@/components/copy-response-button";
import { TaskActions } from "@/app/(console)/tasks/[id]/task-actions";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Chats, Clock, FolderSimple, ListChecks, Robot } from "@phosphor-icons/react/dist/ssr";
import { DetailMeta } from "@/components/detail-meta";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { gatewayGet } from "@/lib/gateway";
import { LocalTime } from "@/components/local-time";

export const instant = false;

type Task = CredentialBinding & {
  agentName?: string;
  threadId?: string | null;
  id: string;
  workspaceName: string;
  prompt: string;
  status: string;
  namespace: string;
  agentId?: string;
  credentialId?: string;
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
type Execution = CredentialBinding & {
  id: string;
  attemptNumber: number;
  status: string;
  sandboxName?: string;
  resolvedCredentialId?: string;
  usedInputTokens?: number;
  usedOutputTokens?: number;
  usedCachedTokens?: number;
  usedTurns?: number;
  usedCostCents?: number;
  errorMessage?: string;
  response?: string;
  createdAt: string;
  startedAt?: string;
  completedAt?: string;
};

function date(value?: string) {
  return value ? <LocalTime value={value} /> : "-";
}

export async function generateMetadata({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  try {
    const task = await gatewayGet<Task>(`tasks/${encodeURIComponent(id)}`);
    if (task?.workspaceName) return { title: task.workspaceName };
  } catch {
    // Let the page handle auth/error redirects.
  }
  return { title: `Task ${id}` };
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
  const agentLabel = task.agentName || (task.agentId ? "Unnamed agent" : "-");
  const rows = executions.executions ?? [];
  const latestResponseExecution = [...rows].reverse().find((execution) => Boolean(execution.response?.trim()));
  const taskResponse = latestResponseExecution?.response;
  const hasTaskResponse = Boolean(taskResponse?.trim());
  const terminalTask = new Set(["succeeded", "failed", "cancelled", "canceled", "budgetexceeded", "testtamperingdetected"]).has(task.status.trim().toLowerCase());
  const workspaceLabel = task.workspaceName || "Scratch workspace";
  const totalTokens = (task.usedInputTokens ?? 0) + (task.usedOutputTokens ?? 0) + (task.usedCachedTokens ?? 0);
  const usedCost = task.usedCostCents ?? 0;
  const costLabel = `${usedCost === 0 ? (totalTokens > 0 ? "Not tracked" : "-") : `$${(usedCost / 100).toFixed(4)}`}${task.maxCostCents ? ` / $${(task.maxCostCents / 100).toFixed(2)}` : ""}`;
  const tokensLabel = `${totalTokens.toLocaleString()}${task.maxTotalTokens ? ` / ${task.maxTotalTokens.toLocaleString()}` : ""}`;
  const turnsLabel = `${task.usedTurns ?? 0}${task.maxTurns ? ` / ${task.maxTurns}` : ""}`;
  const breadcrumb = <Breadcrumb className="min-w-0"><BreadcrumbList className="flex-nowrap whitespace-nowrap"><BreadcrumbItem><BreadcrumbLink render={<Link href="/tasks"/>}>Tasks</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem className="min-w-0 flex-1"><BreadcrumbPage className="truncate">{workspaceLabel}</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>;

  return <ConsoleLayout breadcrumb={breadcrumb}><div className="mx-auto w-full max-w-7xl">
    <header className="mb-6 flex flex-col gap-4">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="flex min-w-0 flex-col gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <h1 className="break-words text-2xl font-medium tracking-tight">{workspaceLabel}</h1>
            <StatusBadge status={task.status}/>
          </div>
          <DetailMeta
            items={[
              { icon: ListChecks, label: "Task", value: task.id, valueClassName: "break-all" },
              ...(agentLabel !== "-" ? [{ icon: Robot, label: "Agent", value: agentLabel }] : []),
              ...(task.namespace ? [{ icon: FolderSimple, label: "Namespace", value: task.namespace }] : []),
              { icon: Clock, label: "Created", value: date(task.createdAt), valueClassName: "whitespace-nowrap" },
            ]}
          />
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {task.threadId && (
            <Button variant="outline" size="sm" nativeButton={false} render={<Link href={`/threads/${encodeURIComponent(task.threadId)}`}/>}>
              <Chats data-icon="inline-start" aria-hidden="true"/>
              Open thread
            </Button>
          )}
          <TaskActions id={task.id} status={task.status} terminal={terminalTask}/>
        </div>
      </div>
      <Separator/>
    </header>

    <div className="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_18rem]">
      <div className="grid min-w-0 gap-8">
        <section className="min-w-0" aria-label="Prompt">
          <Card className="min-w-0">
            <CardHeader className="border-b">
              <CardTitle>Prompt</CardTitle>
            </CardHeader>
            <CardContent className="min-w-0 overflow-x-auto"><MarkdownContent content={task.prompt || "No prompt provided."}/></CardContent>
          </Card>
        </section>

        {(latestResponseExecution || (rows.length > 0 && terminalTask)) && (
          <section className="min-w-0" aria-label="Response">
            <Card className="flex min-w-0 flex-col">
              <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-2 border-b">
                <CardTitle className="min-w-0">Response</CardTitle>
                <div className="flex min-w-0 max-w-full flex-wrap items-center justify-end gap-2">
                  <Badge variant="outline" className="max-w-full min-w-0 shrink" title={agentLabel}>{agentLabel}</Badge>
                  {hasTaskResponse && <CopyResponseButton content={taskResponse!}/>}
                </div>
              </CardHeader>
              <CardContent className="flex min-w-0 flex-col">
                {hasTaskResponse ? (
                  <div className="max-h-[70dvh] min-w-0 overflow-auto">
                    <MarkdownContent content={taskResponse!}/>
                  </div>
                ) : (
                  <p className="text-sm text-muted-foreground">No response. Check the run logs.</p>
                )}
              </CardContent>
            </Card>
          </section>
        )}

        <section className="min-w-0" aria-labelledby="attempts-heading">
          <div className="mb-4 flex items-baseline justify-between gap-4"><h2 id="attempts-heading" className="text-base font-medium">Execution attempts</h2><span className="font-mono text-xs tabular-nums text-muted-foreground">{rows.length}</span></div>
          {rows.length ? <div className="min-w-0 overflow-x-auto rounded-lg border-y border-x-(length:--frame-edge)"><Table className="table-fixed"><TableHeader><TableRow><TableHead className="w-full min-w-0">Attempt</TableHead><TableHead className="w-28 whitespace-nowrap">Status</TableHead><TableHead className="hidden w-40 lg:table-cell xl:w-48">Usage</TableHead><TableHead className="hidden w-36 2xl:table-cell">Credential</TableHead><TableHead className="hidden w-40 xl:table-cell">Sandbox</TableHead><TableHead className="hidden w-40 2xl:table-cell">Created</TableHead></TableRow></TableHeader><TableBody>{rows.map((execution) => {
            const execTokens = (execution.usedInputTokens ?? 0) + (execution.usedOutputTokens ?? 0) + (execution.usedCachedTokens ?? 0);
            const execUsedCost = execution.usedCostCents ?? 0;
            const execCost = execUsedCost === 0 ? (execTokens > 0 ? "Not tracked" : "-") : `$${(execUsedCost / 100).toFixed(4)}`;
            return <TableRow key={execution.id}><TableCell className="min-w-0"><Link prefetch={false} className="font-medium hover:underline" href={`/executions/${encodeURIComponent(execution.id)}`}>Attempt {execution.attemptNumber}</Link><span className="block break-all font-mono text-xs text-muted-foreground" title={execution.id}>{execution.id}</span></TableCell><TableCell><StatusBadge status={execution.status}/></TableCell><TableCell className="hidden font-mono text-xs text-muted-foreground lg:table-cell"><span className="block" title={`${execTokens.toLocaleString()} tok, ${execCost}, ${execution.usedTurns ?? 0} turns`}>{execTokens.toLocaleString()} tok</span><span className="block wrap-anywhere text-muted-foreground">{execCost}, {execution.usedTurns ?? 0} turns</span></TableCell><TableCell className="hidden min-w-0 whitespace-normal break-all font-mono text-xs text-muted-foreground 2xl:table-cell"><CredentialName binding={execution} id={execution.resolvedCredentialId} fallback="-"/></TableCell><TableCell className="hidden min-w-0 whitespace-normal xl:table-cell">{execution.sandboxName ? <Link prefetch={false} className="block break-all hover:underline" href={`/sandboxes/${encodeURIComponent(execution.sandboxName)}`} title={execution.sandboxName}>{execution.sandboxName}</Link> : "-"}</TableCell><TableCell className="hidden whitespace-nowrap text-muted-foreground 2xl:table-cell">{date(execution.createdAt)}</TableCell></TableRow>;
          })}</TableBody></Table></div> : <Empty className="border-y border-x-(length:--frame-edge) py-8"><EmptyHeader><EmptyMedia variant="icon"><ListChecks aria-hidden="true" /></EmptyMedia><EmptyTitle>No execution attempts</EmptyTitle><EmptyDescription>This task has not started yet.</EmptyDescription></EmptyHeader></Empty>}
        </section>
      </div>

      <aside className="min-w-0" aria-label="Task information">
        <Card>
          <CardHeader><CardTitle>Task information</CardTitle></CardHeader>
          <CardContent>
            <dl className="flex flex-col gap-3 text-sm">
              {[
                ["Namespace", task.namespace],
                ["Agent", agentLabel],
                ["Provider credential", <CredentialName key="credential" binding={task} id={task.credentialId} fallback="-"/>],
                ["Target branch", task.targetBranch || "-"],
                ["Max attempts", String(task.maxAttempts)],
                ["Total tokens", tokensLabel],
                ["Cached tokens", String((task.usedCachedTokens ?? 0).toLocaleString())],
                ["Turns", turnsLabel],
                ["Cost", costLabel],
                ["Test oracle", task.testOracle?.length ? task.testOracle.join(", ") : "-"],
                ["Submitted", date(task.createdAt)],
                ["Updated", date(task.updatedAt)],
              ].map(([label, value]) => (
                <div key={String(label)} className="meta-row">
                  <dt className="text-muted-foreground">{label}</dt>
                  <dd className="min-w-0">{label === "Agent" && task.agentId ? <Link prefetch={false} className="hover:underline" href={`/agents/${encodeURIComponent(task.agentId)}`}>{value}</Link> : value}</dd>
                </div>
              ))}
            </dl>
          </CardContent>
        </Card>
      </aside>

    </div>
  </div></ConsoleLayout>;
}

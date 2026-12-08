import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { ExecutionLogs } from "@/app/executions/execution-logs";
import { ExecutionWorkspace } from "@/app/executions/execution-workspace";
import { MarkdownContent } from "@/components/markdown-content";
import { StatusBadge } from "@/components/status-badge";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { gatewayGet } from "@/lib/gateway";

export const instant = false;

type Execution = { id: string; taskId: string; attemptNumber: number; status: string; workspaceName: string; sandboxName?: string; exitCode?: number; errorMessage?: string; verificationPassed?: boolean; verificationOutput?: string; diffStat?: string; response?: string; createdAt: string; startedAt?: string; completedAt?: string };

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
  const hasResponse = Boolean(execution.response?.trim());
  const hasVerificationOutput = Boolean(execution.verificationOutput);
  const details = [
    { label: "Execution", value: execution.id },
    { label: "Task", value: execution.taskId },
    { label: "Sandbox", value: execution.sandboxName ?? "-" },
    { label: "Exit code", value: String(execution.exitCode ?? "-") },
    { label: "Verification", value: execution.verificationPassed === undefined ? "-" : execution.verificationPassed ? "Passed" : "Failed" },
    { label: "Created", value: new Date(execution.createdAt).toLocaleString() },
    { label: "Started", value: execution.startedAt ? new Date(execution.startedAt).toLocaleString() : "-" },
    { label: "Completed", value: execution.completedAt ? new Date(execution.completedAt).toLocaleString() : "-" },
    ...(execution.errorMessage ? [{ label: "Error", value: execution.errorMessage, wide: true }] : []),
    ...(execution.diffStat ? [{ label: "Diff", value: execution.diffStat, wide: true }] : []),
  ];
  return <ConsoleLayout breadcrumb={breadcrumb} fullWidth><div className="mx-auto flex h-full min-h-0 w-full max-w-[1600px] flex-1 flex-col gap-4">
    <header className="flex shrink-0 flex-wrap items-center gap-3"><h1 className="text-3xl font-medium tracking-tight">Execution {execution.attemptNumber}</h1><StatusBadge status={execution.status}/></header>
    <ExecutionWorkspace details={details}>
      <Tabs defaultValue={hasResponse ? "response" : "logs"} className="min-h-0 flex-1">
        <TabsList className="shrink-0">
          <TabsTrigger value="response">Response</TabsTrigger>
          <TabsTrigger value="logs">Execution logs</TabsTrigger>
          {hasVerificationOutput && <TabsTrigger value="verification">Verification</TabsTrigger>}
        </TabsList>
        <TabsContent value="response" className="flex min-h-0 flex-1 flex-col">
          <Card className="flex min-h-[18rem] min-w-0 flex-1 flex-col">
            <CardHeader className="shrink-0">
              <CardTitle>Response</CardTitle>
              <CardDescription>Final output returned by the agent.</CardDescription>
            </CardHeader>
            <CardContent className="min-h-0 flex-1 overflow-y-auto">
              {hasResponse ? (
                <MarkdownContent content={execution.response!} />
              ) : (
                <Empty className="py-8">
                  <EmptyHeader>
                    <EmptyTitle>No structured response</EmptyTitle>
                    <EmptyDescription>This execution did not produce a response file. Check the Execution logs tab.</EmptyDescription>
                  </EmptyHeader>
                </Empty>
              )}
            </CardContent>
          </Card>
        </TabsContent>
        <TabsContent value="logs" className="flex min-h-0 flex-1 flex-col">
          <ExecutionLogs id={execution.id} className="h-full min-h-[18rem] flex-1"/>
        </TabsContent>
        {hasVerificationOutput && (
          <TabsContent value="verification" className="flex min-h-0 flex-1 flex-col">
            <Card className="flex min-h-[18rem] min-w-0 flex-1 flex-col">
              <CardHeader className="shrink-0"><CardTitle>Verification output</CardTitle></CardHeader>
              <CardContent className="flex min-h-0 min-w-0 flex-1 flex-col">
                <pre className="min-h-0 w-full flex-1 overflow-auto whitespace-pre-wrap [overflow-wrap:anywhere] bg-muted p-4 font-mono text-xs leading-5">{execution.verificationOutput}</pre>
              </CardContent>
            </Card>
          </TabsContent>
        )}
      </Tabs>
    </ExecutionWorkspace>
  </div></ConsoleLayout>;
}

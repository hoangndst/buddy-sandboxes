import { CredentialName } from "@/components/credential-name";
import type { CredentialBinding } from "@/lib/credential-label";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { ExecutionActivity } from "../execution-activity";
import { ExecutionLogs } from "@/app/(console)/executions/execution-logs";
import { ExecutionWorkspace } from "@/app/(console)/executions/execution-workspace";
import { CopyResponseButton } from "@/components/copy-response-button";
import { MarkdownContent } from "@/components/markdown-content";
import { StatusBadge } from "@/components/status-badge";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { gatewayGet } from "@/lib/gateway";
import { LocalTime } from "@/components/local-time";
import { ExecutionErrorSummary } from "@/components/execution-failure";
import { isFailedOutcome } from "@/lib/execution-events";

export const instant = false;

type Execution = CredentialBinding & { id: string; taskId: string; attemptNumber: number; status: string; workspaceName: string; sandboxName?: string; resolvedCredentialId?: string; exitCode?: number; errorMessage?: string; verificationPassed?: boolean; verificationOutput?: string; diffStat?: string; response?: string; createdAt: string; startedAt?: string; completedAt?: string };

export async function generateMetadata({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  try {
    const execution = await gatewayGet<Execution>(`executions/${encodeURIComponent(id)}`);
    if (execution?.attemptNumber) return { title: `Execution ${execution.attemptNumber}` };
  } catch {
    // Let the page handle auth/error redirects.
  }
  return { title: `Execution ${id}` };
}

export default async function ExecutionPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const execution = await gatewayGet<Execution>(`executions/${encodeURIComponent(id)}`);
  if (!execution) redirect("/login");
  if (!execution.id) notFound();
  const breadcrumb = (
    <Breadcrumb className="min-w-0">
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/tasks" />}>Tasks</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem className="min-w-0 flex-1"><BreadcrumbLink className="truncate" render={<Link href={`/tasks/${encodeURIComponent(execution.taskId)}`} />}>{execution.workspaceName || "Scratch workspace"}</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem><BreadcrumbPage>Execution {execution.attemptNumber}</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  const hasResponse = Boolean(execution.response?.trim());
  const hasVerificationOutput = Boolean(execution.verificationOutput);
  const isActive = ["pending", "queued", "starting", "scheduled", "running", "verifying", "waking", "waiting_for_input", "waiting_for_input_detached"].includes(execution.status.toLowerCase());
  const failed = isFailedOutcome(execution.status);
  const details = [
    { label: "Execution", value: execution.id },
    { label: "Task", value: execution.taskId },
    { label: "Sandbox", value: execution.sandboxName ?? "-" },
    { label: "Resolved credential", value: <CredentialName binding={execution} id={execution.resolvedCredentialId} fallback="-"/>, wide: true },
    { label: "Exit code", value: String(execution.exitCode ?? "-") },
    { label: "Verification", value: execution.verificationPassed === undefined ? "-" : execution.verificationPassed ? "Passed" : "Failed" },
    { label: "Created", value: <LocalTime value={execution.createdAt} /> },
    { label: "Started", value: execution.startedAt ? <LocalTime value={execution.startedAt} /> : "-" },
    { label: "Completed", value: execution.completedAt ? <LocalTime value={execution.completedAt} /> : "-" },
    ...(execution.errorMessage ? [{ label: "Error", value: <ExecutionErrorSummary message={execution.errorMessage} />, wide: true }] : []),
    ...(execution.diffStat ? [{ label: "Diff", value: execution.diffStat, wide: true }] : []),
  ];
  return <ConsoleLayout breadcrumb={breadcrumb} fullWidth><div className="mx-auto flex h-full min-h-0 w-full max-w-[1600px] flex-1 flex-col gap-4">
    <header className="flex shrink-0 flex-wrap items-center gap-3"><h1 className="text-xl font-medium tracking-tight">Execution {execution.attemptNumber}</h1><StatusBadge status={execution.status}/></header>
    <ExecutionWorkspace
      details={details}
      activity={<ExecutionActivity id={execution.id} live={isActive} initialStatus={execution.status} errorMessage={execution.errorMessage} debugDetails />}
      defaultTab={isActive ? "activity" : hasResponse ? "response" : failed && !hasVerificationOutput ? "activity" : "logs"}
      hasVerificationOutput={hasVerificationOutput}
      response={
        <Card className="flex min-h-[18rem] min-w-0 flex-1 flex-col">
          {hasResponse && <CardHeader className="flex shrink-0 flex-row justify-end"><CopyResponseButton content={execution.response!}/></CardHeader>}
          <CardContent className="flex min-h-0 min-w-0 flex-1 flex-col">
            {hasResponse ? (
              <div className="min-h-0 min-w-0 flex-1 overflow-auto">
                <MarkdownContent content={execution.response!} />
              </div>
            ) : (
              <Empty className="items-start py-6 text-left">
                <EmptyHeader className="items-start">
                  <EmptyTitle>{isActive ? "Response not available yet" : "No response returned"}</EmptyTitle>
                  <EmptyDescription>
                    {isActive ? "The execution is still running. Check Logs for current output." : failed ? "This execution failed before returning a response. Check Activity for details." : "Check Logs for output from this execution."}
                  </EmptyDescription>
                </EmptyHeader>
              </Empty>
            )}
          </CardContent>
        </Card>
      }
      logs={<ExecutionLogs id={execution.id} className="h-full min-h-[18rem] flex-1" />}
      verification={hasVerificationOutput ? (
        <Card className="flex min-h-[18rem] min-w-0 flex-1 flex-col">
          <CardContent className="flex min-h-0 min-w-0 flex-1 flex-col">
            <pre className="min-h-0 w-full flex-1 overflow-auto whitespace-pre-wrap [overflow-wrap:anywhere] rounded-md bg-muted p-4 font-mono text-xs leading-5">{execution.verificationOutput}</pre>
          </CardContent>
        </Card>
      ) : undefined}
    />
  </div></ConsoleLayout>;
}

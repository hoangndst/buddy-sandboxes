import Link from "next/link";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { canManageNamespace } from "@/lib/console-access";
import { getConsoleIdentity } from "@/lib/console-identity";
import { applyTaskKeys, threadTaskKeysPath } from "@/lib/replay-prompt";
import { Transcript, type ThreadData } from "../thread";
import { ThreadBreadcrumbTitle } from "../rename-thread";
export const instant = false;
export const metadata = { title: "Thread" };
export default async function ThreadPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  await connection();
  const { id } = await params;
  const threadRequest = gatewayGet<ThreadData>(
    "threads/" + encodeURIComponent(id),
  );
  const tasksRequest = (async () => {
    const tasks: { id?: string; idempotencyKey?: string }[] = [];
    for (let offset = 0; offset < 500; offset += 100) {
      const page = await gatewayGet<{ tasks?: { id?: string; idempotencyKey?: string }[] | null }>(
        threadTaskKeysPath(id, offset),
      );
      const rows = page?.tasks ?? [];
      tasks.push(...rows);
      if (rows.length < 100) break;
    }
    return tasks;
  })().catch(() => [] as { id?: string; idempotencyKey?: string }[]);
  const [data, tasks] = await Promise.all([threadRequest, tasksRequest]);
  if (!data) redirect("/login");
  data.turns = applyTaskKeys(data.turns ?? [], tasks);
  const identity = await getConsoleIdentity();
  const canRevokeGrants = canManageNamespace(identity);
  let agentHarnessId: string | undefined;
  if (data.thread.agentId) {
    try {
      const agent = await gatewayGet<{ harnessId?: string }>(
        "agents/" + encodeURIComponent(data.thread.agentId),
      );
      agentHarnessId = agent?.harnessId;
    } catch {
      agentHarnessId = undefined;
    }
  }
  return (
    <ConsoleLayout
      fullWidth
      flush
      breadcrumb={
        <Breadcrumb className="min-w-0">
          <BreadcrumbList className="flex-nowrap whitespace-nowrap">
            <BreadcrumbItem className="shrink-0">
              <BreadcrumbLink render={<Link href="/threads" />}>
                Threads
              </BreadcrumbLink>
            </BreadcrumbItem>
            {data.thread.agentName && (
              <>
                <BreadcrumbSeparator className="hidden sm:block" />
                <BreadcrumbItem className="hidden min-w-0 sm:inline-flex">
                  <BreadcrumbLink
                    className="truncate"
                    render={
                      <Link
                        href={
                          data.thread.agentId
                            ? `/threads?agent=${encodeURIComponent(data.thread.agentId)}`
                            : "/threads"
                        }
                      />
                    }
                  >
                    {data.thread.agentName}
                  </BreadcrumbLink>
                </BreadcrumbItem>
              </>
            )}
            <BreadcrumbSeparator />
            <BreadcrumbItem className="min-w-0">
              <ThreadBreadcrumbTitle thread={{ id: data.thread.id, title: data.thread.title, updatedAt: data.thread.updatedAt }} />
            </BreadcrumbItem>
          </BreadcrumbList>
        </Breadcrumb>
      }
    >
      <Transcript key={id} {...data} agentHarnessId={agentHarnessId} canRevokeGrants={canRevokeGrants} />
    </ConsoleLayout>
  );
}

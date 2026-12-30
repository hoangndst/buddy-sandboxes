import Link from "next/link";
import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import type { Agent } from "@/app/(console)/agents/agent-types";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { getConsoleIdentity } from "@/lib/console-identity";
import { gatewayGet } from "@/lib/gateway";
import { getSession } from "@/lib/session";
import { threadsApiPath, threadStatusFilter } from "@/lib/thread-list";
import type { Thread } from "./thread-state";
import { ThreadsBrowser } from "./threads-browser";

export const instant = false;
export const metadata = { title: "Threads" };

export default async function Threads({
  searchParams,
}: {
  searchParams: Promise<{ agent?: string; status?: string; page?: string }>;
}) {
  await connection();
  const query = await searchParams;
  const requestedAgent = typeof query.agent === "string" ? query.agent : "";
  const page = Math.max(1, Number.parseInt(query.page ?? "", 10) || 1);
  const status = threadStatusFilter(query.status);

  const [session, freshIdentity, agentsRes, recentRes, prefetchedThreadsRes] = await Promise.all([
    getSession(),
    getConsoleIdentity(),
    gatewayGet<{ agents?: Agent[]; items?: Agent[] }>("agents"),
    gatewayGet<{ threads: Thread[] }>("threads?limit=100"),
    requestedAgent
      ? gatewayGet<{ threads: Thread[]; total: number }>(
          threadsApiPath({ agentId: requestedAgent, status, page }),
        )
      : Promise.resolve(undefined),
  ]);
  if (!agentsRes) redirect("/login");
  const rawAgents = agentsRes.agents ?? agentsRes.items ?? [];
  const latestByAgent = new Map<string, number>();
  for (const t of recentRes?.threads ?? []) {
    if (!t.agentId) continue;
    const ts = new Date(t.updatedAt || 0).getTime();
    if (Number.isFinite(ts) && ts > (latestByAgent.get(t.agentId) ?? 0)) {
      latestByAgent.set(t.agentId, ts);
    }
  }
  const agents = [...rawAgents].sort((a, b) => {
    const ta = latestByAgent.get(a.id) ?? 0;
    const tb = latestByAgent.get(b.id) ?? 0;
    if (ta !== tb) return tb - ta;
    return a.name.localeCompare(b.name);
  });
  const activeAgent =
    (requestedAgent ? agents.find((a) => a.id === requestedAgent) : undefined) ??
    agents[0];
  const agent = activeAgent?.id ?? "";

  const threadsRes =
    agent && agent === requestedAgent && prefetchedThreadsRes !== undefined
      ? prefetchedThreadsRes
      : agent
        ? await gatewayGet<{ threads: Thread[]; total: number }>(
            threadsApiPath({ agentId: agent, status, page }),
          )
        : { threads: [] as Thread[], total: 0 };
  if (!threadsRes) redirect("/login");
  const identity = freshIdentity ?? session.identity;

  return (
    <ConsoleLayout
      fullWidth
      breadcrumb={
        activeAgent ? (
          <Breadcrumb>
            <BreadcrumbList>
              <BreadcrumbItem>
                <BreadcrumbLink render={<Link href="/threads" />}>
                  Threads
                </BreadcrumbLink>
              </BreadcrumbItem>
              <BreadcrumbSeparator />
              <BreadcrumbItem className="min-w-0">
                <BreadcrumbPage className="truncate">
                  {activeAgent.name}
                </BreadcrumbPage>
              </BreadcrumbItem>
            </BreadcrumbList>
          </Breadcrumb>
        ) : undefined
      }
    >
      <ThreadsBrowser
        agents={agents}
        threads={threadsRes.threads}
        total={threadsRes.total}
        selectedAgentId={agent}
        namespace={session.activeNamespace || identity?.activeNamespace || identity?.namespace || ""}
        status={status}
        page={page}
      />
    </ConsoleLayout>
  );
}

import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { agentChoices } from "@/lib/agent-choices";
import { canManageNamespace } from "@/lib/console-access";
import { requireConsoleSession } from "@/lib/console-identity";
import { gatewayGet } from "@/lib/gateway";
import { agentThreadsPath, isComplete, oversizedBatch, readThreadView, selectedThreadAgent, sortAgentsByActivity, threadBatchSize, threadPagePath, toThreadBatch, type ThreadBatch } from "@/lib/thread-list";
import type { Thread } from "./thread-state";
import { ThreadsBreadcrumb, ThreadsBrowser } from "./threads-browser";

export const instant = false;
export const metadata = { title: "Threads" };

type Query = Promise<{ agent?: string; status?: string; page?: string }>;

async function load(path: string) {
  const response = await gatewayGet<{ threads?: Thread[] | null; total?: number }>(path);
  if (!response) redirect("/login");
  return toThreadBatch(response);
}

export default async function Threads({ searchParams }: { searchParams: Query }) {
  const session = await requireConsoleSession();
  const view = readThreadView(await searchParams);
  const [agentsRes, recent] = await Promise.all([
    gatewayGet<{ agents?: Agent[]; items?: Agent[] }>("agents"),
    load(`threads?limit=${threadBatchSize}`),
  ]);
  if (!agentsRes) redirect("/login");
  // The browser needs only these fields.
  const listed = agentsRes.agents ?? agentsRes.items ?? [];
  const namespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace || "";
  const usable = new Set(agentChoices(listed, namespace).map((item) => item.id));
  const agents = sortAgentsByActivity(listed, recent.threads)
    .map(({ id, name, harnessId, modelName, threadCount }) => ({ id, name, harnessId, modelName, threadCount, usable: usable.has(id) }));
  const agent = selectedThreadAgent(agents, view.agentId);
  const agentId = agent?.id ?? "";

  // With more than one batch of threads, load the selected agent's threads and learn who may see them all.
  const batches: Record<string, ThreadBatch<Thread>> = {};
  let seesAll = false;
  if (agentId && !isComplete(recent)) {
    const path = agentThreadsPath(agentId);
    const oversized = oversizedBatch<Thread>(agent?.threadCount);
    const early = oversized ? undefined : await load(path);
    seesAll = canManageNamespace(session.identity);
    const batch = early ?? (seesAll && oversized ? oversized : await load(path));
    batches[path] = batch;
    if (!isComplete(batch)) {
      const pagePath = threadPagePath({ ...view, agentId });
      batches[pagePath] = await load(pagePath);
    }
  }

  return (
    <ConsoleLayout fullWidth flush breadcrumb={<ThreadsBreadcrumb agents={agents.map(({ id, name }) => ({ id, name }))} />}>
      <ThreadsBrowser
        agents={agents}
        recent={recent}
        batches={batches}
        seesAll={seesAll}
      />
    </ConsoleLayout>
  );
}

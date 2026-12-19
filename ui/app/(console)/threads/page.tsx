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
import { gatewayGet } from "@/lib/gateway";
import type { Thread } from "./thread-state";
import { ThreadsBrowser } from "./threads-browser";

export const instant = false;
export const metadata = { title: "Threads" };

export default async function Threads({
  searchParams,
}: {
  searchParams: Promise<{ agent?: string; page?: string }>;
}) {
  await connection();
  const query = await searchParams;
  const agent = typeof query.agent === "string" ? query.agent : "";
  const page = Math.max(1, Number.parseInt(query.page ?? "", 10) || 1);
  const offset = (page - 1) * 20;

  const [threadsRes, agentsRes] = await Promise.all([
    gatewayGet<{ threads: Thread[]; total: number }>(
      "threads?" +
        new URLSearchParams({
          ...(agent ? { agentId: agent } : {}),
          limit: "20",
          offset: String(offset),
        }),
    ),
    gatewayGet<{ agents?: Agent[]; items?: Agent[] }>("agents"),
  ]);
  if (!threadsRes) redirect("/login");
  const agents = agentsRes?.agents ?? agentsRes?.items ?? [];
  const activeAgent = agent ? agents.find((a) => a.id === agent) : undefined;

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
        page={page}
      />
    </ConsoleLayout>
  );
}

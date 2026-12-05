import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentBreadcrumb } from "@/app/agents/agent-breadcrumb";
import { AgentForm } from "@/app/agents/agent-form";
import type { Agent } from "@/app/agents/agent-types";
import { gatewayGet } from "@/lib/gateway";
import { getSession } from "@/lib/session";

export const instant = false;

export default async function EditAgentPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const [agent, session] = await Promise.all([gatewayGet<Agent>(`agents/${encodeURIComponent(id)}`), getSession()]);
  if (!agent) redirect("/login");
  if (!agent.id) notFound();
  const canManage = session.identity?.role === "admin" || (agent.ownerKind !== "platform" && Boolean(session.identity?.namespace) && agent.ownerNamespace === session.identity?.namespace);
  if (!canManage) notFound();
  return <ConsoleLayout breadcrumb={<AgentBreadcrumb name={agent.name} id={agent.id} leaf="Edit"/>}><div className="mx-auto w-full max-w-3xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Edit {agent.name}</h1><p className="mt-2 font-mono text-xs text-muted-foreground">{agent.id}</p></header><AgentForm agent={agent} canManage={session.identity?.role === "admin"}/></div></ConsoleLayout>;
}

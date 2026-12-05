import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentBreadcrumb } from "@/app/agents/agent-breadcrumb";
import { AgentDetailActions } from "@/app/agents/agent-detail-actions";
import type { Agent } from "@/app/agents/agent-types";
import { HarnessIcon } from "@/app/agents/harness-icon";
import { harnessNames } from "@/app/agents/harness-names";
import { StatusBadge } from "@/components/status-badge";
import { gatewayGet } from "@/lib/gateway";
import { getSession } from "@/lib/session";

export const instant = false;

export default async function AgentDetailPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const [agent, session] = await Promise.all([gatewayGet<Agent>(`agents/${encodeURIComponent(id)}`), getSession()]);
  if (!agent) redirect("/login");
  if (!agent.id) notFound();
  const canEdit = session.identity?.role === "admin" || (agent.ownerKind !== "platform" && Boolean(session.identity?.namespace) && agent.ownerNamespace === session.identity?.namespace);
  return <ConsoleLayout breadcrumb={<AgentBreadcrumb name={agent.name}/>}><div className="mx-auto w-full max-w-5xl">
    <header className="mb-8 flex flex-wrap items-start justify-between gap-4 border-b pb-6"><div><div className="mb-3 flex items-center gap-3"><HarnessIcon id={agent.harnessId}/><span className="text-sm text-muted-foreground">{harnessNames[agent.harnessId] || agent.harnessId}</span><StatusBadge status={agent.enabled === false ? "disabled" : "enabled"} label={agent.enabled === false ? "Disabled" : "Enabled"}/></div><h1 className="text-3xl font-medium tracking-tight">{agent.name}</h1><p className="mt-2 font-mono text-xs text-muted-foreground">{agent.id}</p></div>{canEdit && <AgentDetailActions id={agent.id}/>}</header>
    <div className="grid gap-8 md:grid-cols-[minmax(0,1fr)_16rem]"><section className="min-w-0"><h2 className="font-medium">Instructions</h2><p className="mt-3 whitespace-pre-wrap text-sm leading-6 text-muted-foreground">{agent.description || "No description."}</p>{agent.systemPrompt && <div className="mt-8"><h2 className="font-medium">System prompt</h2><pre className="mt-3 max-h-[32rem] overflow-auto whitespace-pre-wrap break-words border bg-muted/40 p-4 font-mono text-xs leading-5">{agent.systemPrompt}</pre></div>}{agent.verificationCommand && <div className="mt-8"><h2 className="font-medium">Verification command</h2><code className="mt-3 block break-all border bg-muted/40 p-4 text-xs">{agent.verificationCommand}</code></div>}</section><aside className="border-t pt-5 md:border-l md:border-t-0 md:pl-6 md:pt-0"><h2 className="font-medium">Configuration</h2><dl className="mt-3 divide-y text-sm">{[["Harness", harnessNames[agent.harnessId] || agent.harnessId], ["Model", agent.modelName], ["Max steps", agent.maxSteps ?? "—"], ["Timeout", agent.timeoutSeconds ? `${agent.timeoutSeconds}s` : "—"], ["Verify timeout", agent.verificationTimeoutSeconds ? `${agent.verificationTimeoutSeconds}s` : "—"]].map(([label, value]) => <div className="grid gap-1 py-3 first:pt-0" key={label}><dt className="text-xs text-muted-foreground">{label}</dt><dd>{value}</dd></div>)}</dl></aside></div>
  </div></ConsoleLayout>;
}

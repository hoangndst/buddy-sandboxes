import { ExportAgent } from "@/components/export-agent";
import { CredentialName } from "@/components/credential-name";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { MarkdownContent } from "@/components/markdown-content";
import { StatusBadge } from "@/components/status-badge";
import { Button } from "@/components/ui/button";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { getConsoleIdentity } from "@/lib/console-identity";
import { attributionLabel } from "@/lib/credential-label";
import { gatewayGet } from "@/lib/gateway";
import { getSession } from "@/lib/session";

export const instant = false;

function formatDuration(seconds: number) {
  if (seconds < 60) return `${seconds}s`;
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  const rest = seconds % 60;
  const parts: string[] = [];
  if (hours) parts.push(`${hours}h`);
  if (minutes) parts.push(`${minutes}m`);
  if (rest) parts.push(`${rest}s`);
  return parts.join(" ");
}

export async function generateMetadata({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  try {
    const agent = await gatewayGet<Agent>(`agents/${encodeURIComponent(id)}`);
    if (agent?.name) return { title: agent.name };
  } catch {
    // Let the page handle auth/error redirects.
  }
  return { title: "Agent" };
}

export default async function AgentDetailPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const [agent, session, identity] = await Promise.all([gatewayGet<Agent>(`agents/${encodeURIComponent(id)}`), getSession(), getConsoleIdentity()]);
  if (!agent) redirect("/login");
  if (!agent.id) notFound();
  const currentIdentity = identity ?? session.identity;
  const activeNamespace = session.activeNamespace || currentIdentity?.activeNamespace || currentIdentity?.namespace || "";
  const namespaceRole = currentIdentity?.activeNamespaceRole ?? "member";
  const canEdit = currentIdentity?.role === "admin" || (agent.ownerKind !== "platform" && Boolean(activeNamespace) && agent.ownerNamespace === activeNamespace && (agent.ownerKind !== "namespace" || namespaceRole === "owner" || namespaceRole === "admin"));
  const breadcrumb = <Breadcrumb className="min-w-0"><BreadcrumbList className="flex-nowrap whitespace-nowrap"><BreadcrumbItem><BreadcrumbLink render={<Link href="/agents"/>}>Agents</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem className="min-w-0 flex-1"><BreadcrumbPage className="truncate">{agent.name}</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>;
  return <ConsoleLayout breadcrumb={breadcrumb}><article className="mx-auto w-full max-w-7xl">
    <header className="mb-8 flex flex-wrap items-start justify-between gap-4 border-b pb-6"><div className="min-w-0"><div className="mb-3 flex items-center gap-2"><HarnessIcon id={agent.harnessId}/><span className="text-sm text-muted-foreground">{harnessNames[agent.harnessId] || agent.harnessId}</span><StatusBadge status={agent.enabled === false ? "disabled" : "enabled"} label={agent.enabled === false ? "Disabled" : "Enabled"}/></div><h1 className="wrap-anywhere text-3xl font-medium tracking-tight">{agent.name}</h1><p className="mt-2 wrap-anywhere font-mono text-xs text-muted-foreground">{agent.id}</p></div><div className="flex flex-wrap gap-2"><ExportAgent agent={agent}/><Button variant="outline" nativeButton={false} render={<Link href={"/threads?agent="+encodeURIComponent(agent.id)}/>}>Threads</Button>{canEdit && <Button nativeButton={false} render={<Link href={`/agents/${encodeURIComponent(agent.id)}/edit`}/>}>Edit</Button>}</div></header>
    <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_18rem]">
      <section className="grid min-w-0 gap-6" aria-label="Agent instructions">{agent.description && <section className="min-w-0" aria-labelledby="agent-description-heading"><h2 id="agent-description-heading" className="mb-4 text-base font-medium">Description</h2><Card className="min-w-0"><CardContent><div className="max-h-64 overflow-auto"><MarkdownContent content={agent.description}/></div></CardContent></Card></section>}{agent.systemPrompt && <section className="min-w-0" aria-labelledby="agent-prompt-heading"><h2 id="agent-prompt-heading" className="mb-4 text-base font-medium">System prompt</h2><Card className="min-w-0"><CardContent><div className="max-h-[32rem] overflow-auto"><MarkdownContent content={agent.systemPrompt}/></div></CardContent></Card></section>}{agent.verificationCommand && <Card><CardHeader><CardTitle>Verification command</CardTitle></CardHeader><CardContent><code className="block break-all font-mono text-xs">{agent.verificationCommand}</code></CardContent></Card>}</section>
      <aside className="min-w-0" aria-label="Agent configuration"><Card><CardHeader><CardTitle>Configuration</CardTitle></CardHeader><CardContent><Table className="table-fixed"><TableBody>{[["Owner", agent.ownerKind === "namespace" ? "Namespace" : agent.ownerKind === "platform" ? "Platform" : "Personal"], ["Namespace", agent.ownerNamespace || "-"], ...(attributionLabel(agent) ? [["Created by", attributionLabel(agent)]] : []), ["Provider credential", <CredentialName key="credential" binding={agent} id={agent.credentialId} fallback="Not assigned"/>], ["Model", agent.modelName ? <code key="model" className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{agent.modelName}</code> : "-"], ["Max steps", agent.maxSteps ?? "-"], ["Timeout", agent.timeoutSeconds ? formatDuration(agent.timeoutSeconds) : "-"], ["Verification timeout", agent.verificationTimeoutSeconds ? formatDuration(agent.verificationTimeoutSeconds) : "-"]].map(([label, value]) => <TableRow key={String(label)}><TableCell className="whitespace-normal pl-0 text-muted-foreground">{label}</TableCell><TableCell className="wrap-anywhere whitespace-normal pr-0 text-right">{value}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card></aside>
    </div>
  </article></ConsoleLayout>;
}

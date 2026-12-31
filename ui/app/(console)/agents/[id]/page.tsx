import { ExportAgent } from "@/components/export-agent";
import { CredentialName } from "@/components/credential-name";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { StatusBadge } from "@/components/status-badge";
import { Button } from "@/components/ui/button";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Card, CardAction, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyContent, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Separator } from "@/components/ui/separator";
import { CopyButton } from "@/components/copy-button";
import { TextAlignLeftIcon, ChatsIcon, FolderSimple, Hash, PencilSimpleIcon } from "@phosphor-icons/react/dist/ssr";
import { DetailMeta } from "@/components/detail-meta";
import { RelativeTime } from "@/components/local-time";
import { AgentEnabledSwitch, AgentMarkdownCard, DeleteAgentButton } from "./agent-detail";
import { AgentSchedules } from "./agent-schedules";
import { AgentAccessTabs } from "./agent-access";
import { canManageNamespace } from "@/lib/console-access";
import { requireConsoleSession } from "@/lib/console-identity";
import { attributionLabel } from "@/lib/credential-label";
import { gatewayGet } from "@/lib/gateway";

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
  await connection();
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
  const [agent, session] = await Promise.all([gatewayGet<Agent>(`agents/${encodeURIComponent(id)}`), requireConsoleSession()]);
  if (!agent) redirect("/login");
  if (!agent.id) notFound();
  const currentIdentity = session.identity;
  const activeNamespace = session.activeNamespace || currentIdentity?.activeNamespace || currentIdentity?.namespace || "";
  const namespaceRole = currentIdentity?.activeNamespaceRole ?? "member";
  const canEdit = currentIdentity?.role === "admin" || (agent.ownerKind !== "platform" && Boolean(activeNamespace) && agent.ownerNamespace === activeNamespace && (agent.ownerKind !== "namespace" || namespaceRole === "owner" || namespaceRole === "admin"));
  const breadcrumb = <Breadcrumb className="min-w-0"><BreadcrumbList className="flex-nowrap whitespace-nowrap"><BreadcrumbItem><BreadcrumbLink render={<Link href="/agents"/>}>Agents</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem className="min-w-0 flex-1"><BreadcrumbPage className="truncate">{agent.name}</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>;
  const ownerLabel = agent.ownerKind === "namespace" ? "Namespace" : agent.ownerKind === "platform" ? "Platform" : "Personal";
  const rows: [string, React.ReactNode][] = [
    ["Owner", ownerLabel],
    ["Namespace", agent.ownerNamespace || "-"],
    ...(attributionLabel(agent) ? [["Created by", attributionLabel(agent)] as [string, React.ReactNode]] : []),
    ["Credential", <CredentialName key="credential" binding={agent} id={agent.credentialId} fallback="Not assigned"/>],
    ["Model", agent.modelName ? <code key="model" className="font-mono">{agent.modelName}</code> : "Runtime default"],
    ["Max steps", agent.maxSteps ?? "-"],
    ["Timeout", agent.timeoutSeconds ? formatDuration(agent.timeoutSeconds) : "-"],
    ["Verify timeout", agent.verificationTimeoutSeconds ? formatDuration(agent.verificationTimeoutSeconds) : "-"],
  ];
  const activity: [string, React.ReactNode][] = [
    ...(agent.threadCount !== undefined ? [["Threads", agent.threadCount.toLocaleString()] as [string, React.ReactNode]] : []),
    ...(agent.taskCount !== undefined ? [["Tasks", agent.taskCount.toLocaleString()] as [string, React.ReactNode]] : []),
    ...(agent.lastActiveAt ? [["Last active", <RelativeTime key="active" value={agent.lastActiveAt} />] as [string, React.ReactNode]] : []),
  ];
  const hasInstructions = Boolean(agent.identity || agent.systemPrompt);
  return <ConsoleLayout breadcrumb={breadcrumb}><article className="mx-auto flex w-full max-w-6xl flex-col gap-6">
    <header className="flex flex-wrap items-end justify-between gap-4">
      <div className="flex min-w-0 flex-col gap-2">
        <div className="flex items-center gap-2"><HarnessIcon id={agent.harnessId}/><span className="text-sm text-muted-foreground">{harnessNames[agent.harnessId] || agent.harnessId}</span><StatusBadge status={agent.enabled === false ? "disabled" : "enabled"} label={agent.enabled === false ? "Disabled" : "Enabled"}/></div>
        <h1 className="wrap-anywhere text-2xl font-medium tracking-tight">{agent.name}</h1>
        <DetailMeta
          items={[
            { icon: Hash, label: "Agent", value: agent.id, valueClassName: "wrap-anywhere" },
            ...(agent.ownerNamespace ? [{ icon: FolderSimple, label: "Namespace", value: agent.ownerNamespace }] : []),
          ]}
        />
      </div>
      <div className="flex flex-wrap gap-2">
        <ExportAgent agent={agent}/>
        <Button variant="outline" nativeButton={false} render={<Link href={"/threads?agent="+encodeURIComponent(agent.id)}/>}><ChatsIcon data-icon="inline-start" aria-hidden="true"/>Threads</Button>
        {canEdit && <Button nativeButton={false} render={<Link href={`/agents/${encodeURIComponent(agent.id)}/edit`}/>}><PencilSimpleIcon data-icon="inline-start" aria-hidden="true"/>Edit</Button>}
      </div>
    </header>
    <div className="grid min-w-0 gap-6 xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start">
      <section className="flex min-w-0 flex-col gap-6" aria-label="Agent overview">
        <AgentAccessTabs agentId={agent.id} canManage={canManageNamespace(currentIdentity)} overview={<>
        {agent.description && <AgentMarkdownCard title="Description" content={agent.description}/>}
        {agent.identity && <AgentMarkdownCard title="Identity" content={agent.identity} source preserveBreaks/>}
        {agent.systemPrompt && <AgentMarkdownCard title="Soul (Persona & Tone)" content={agent.systemPrompt} source/>}
        {!hasInstructions && <Empty className="border"><EmptyHeader><EmptyMedia variant="icon"><TextAlignLeftIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No identity or soul yet</EmptyTitle></EmptyHeader>{canEdit && <EmptyContent><Button variant="outline" nativeButton={false} render={<Link href={`/agents/${encodeURIComponent(agent.id)}/edit`}/>}>Add identity and soul</Button></EmptyContent>}</Empty>}
        {agent.verificationCommand && <Card><CardHeader><CardTitle>Verification command</CardTitle><CardAction><CopyButton value={agent.verificationCommand} label="Command"/></CardAction></CardHeader><CardContent><code className="block break-all font-mono text-xs">{agent.verificationCommand}</code></CardContent></Card>}
        <AgentSchedules agentId={agent.id} />
        </>} />
      </section>
      <aside className="flex min-w-0 flex-col gap-4 xl:sticky xl:top-18" aria-label="Agent configuration">
        <Card>
          <CardHeader><CardTitle>Details</CardTitle></CardHeader>
          <CardContent className="flex flex-col gap-4">
            {canEdit && <><AgentEnabledSwitch id={agent.id} enabled={agent.enabled !== false}/><Separator /></>}
            <dl className="flex flex-col gap-3 text-xs">
              {rows.map(([label, value]) => <div key={label} className="flex items-start justify-between gap-3"><dt className="shrink-0 text-muted-foreground">{label}</dt><dd className="min-w-0 wrap-anywhere text-right">{value}</dd></div>)}
            </dl>
            {activity.length > 0 && <><Separator /><dl className="flex flex-col gap-3 text-xs">
              {activity.map(([label, value]) => <div key={label} className="flex items-center justify-between gap-3"><dt className="shrink-0 text-muted-foreground">{label}</dt><dd className="min-w-0 wrap-anywhere text-right font-mono tabular-nums">{value}</dd></div>)}
            </dl></>}
          </CardContent>
          {canEdit && <CardFooter><DeleteAgentButton id={agent.id} name={agent.name}/></CardFooter>}
        </Card>
      </aside>
    </div>
  </article></ConsoleLayout>;
}

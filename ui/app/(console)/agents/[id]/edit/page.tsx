import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentForm } from "@/app/(console)/agents/agent-form";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { Separator } from "@/components/ui/separator";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { FolderSimple, Hash } from "@phosphor-icons/react/dist/ssr";
import { DetailMeta } from "@/components/detail-meta";
import { gatewayGet } from "@/lib/gateway";
import { getSession } from "@/lib/session";
import { getConsoleIdentity } from "@/lib/console-identity";

export const instant = false;

export default async function EditAgentPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const [agent, session, identity] = await Promise.all([gatewayGet<Agent>(`agents/${encodeURIComponent(id)}`), getSession(), getConsoleIdentity()]);
  if (!agent) redirect("/login");
  if (!agent.id) notFound();
  const activeNamespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace || "";
  const currentIdentity = identity ?? session.identity;
  const namespaceRole = currentIdentity?.activeNamespaceRole ?? "member";
  const canManage = currentIdentity?.role === "admin" || (agent.ownerKind !== "platform" && Boolean(activeNamespace) && agent.ownerNamespace === activeNamespace && (agent.ownerKind !== "namespace" || namespaceRole === "owner" || namespaceRole === "admin"));
  if (!canManage) notFound();
  const breadcrumb = <Breadcrumb className="min-w-0"><BreadcrumbList className="flex-nowrap whitespace-nowrap"><BreadcrumbItem><BreadcrumbLink render={<Link href="/agents"/>}>Agents</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem className="min-w-0 flex-1"><BreadcrumbLink className="truncate" render={<Link href={`/agents/${encodeURIComponent(agent.id)}`}/>}>{agent.name}</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem><BreadcrumbPage>Edit</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>;
  return <ConsoleLayout breadcrumb={breadcrumb}><div className="mx-auto flex w-full max-w-6xl flex-col gap-6"><header className="flex flex-col gap-2"><h1 className="wrap-anywhere text-3xl font-medium tracking-tight">Edit {agent.name}</h1><DetailMeta items={[{ icon: Hash, label: "Agent", value: agent.id, valueClassName: "wrap-anywhere" }, ...(agent.ownerNamespace ? [{ icon: FolderSimple, label: "Namespace", value: agent.ownerNamespace }] : [])]} /></header><Separator /><AgentForm agent={agent} canManage={currentIdentity?.role === "admin"} namespace={activeNamespace} namespaceRole={namespaceRole}/></div></ConsoleLayout>;
}

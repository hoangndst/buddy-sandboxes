import Link from "next/link";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentForm } from "@/app/agents/agent-form";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { gatewayGet } from "@/lib/gateway";
import { getSession } from "@/lib/session";

export const instant = false;

export default async function NewAgentPage() {
  await connection();
  const session = await getSession();
  const namespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace || "";
  const namespaceRole = session.identity?.activeNamespaceRole ?? "member";
  const membership = namespace && namespaceRole !== "member" ? await gatewayGet<{ items?: unknown[] }>(`namespaces/${encodeURIComponent(namespace)}/members`) : null;
  const sharedNamespace = (membership?.items?.length ?? 0) > 1;
  const breadcrumb = <Breadcrumb><BreadcrumbList><BreadcrumbItem><BreadcrumbLink render={<Link href="/agents"/>}>Agents</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem><BreadcrumbPage>Create agent</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>;
  return <ConsoleLayout breadcrumb={breadcrumb}><div className="mx-auto w-full max-w-3xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Create an agent</h1><p className="mt-2 text-sm text-muted-foreground">Set the runtime, model, and instructions for this agent.</p></header><AgentForm canManage={session.identity?.role === "admin"} namespace={namespace} namespaceRole={namespaceRole} sharedNamespace={sharedNamespace}/></div></ConsoleLayout>;
}

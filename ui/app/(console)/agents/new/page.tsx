import Link from "next/link";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentForm } from "@/app/(console)/agents/agent-form";
import { Separator } from "@/components/ui/separator";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { getConsoleIdentity } from "@/lib/console-identity";
import { gatewayGet } from "@/lib/gateway";
import { getSession } from "@/lib/session";

export const instant = false;

export const metadata = { title: "Create agent" };

export default async function NewAgentPage() {
  await connection();
  const [session, freshIdentity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const identity = freshIdentity ?? session.identity;
  const namespace = identity?.activeNamespace || identity?.namespace || "";
  const active = identity?.namespaces?.find((item) => item.name === namespace);
  const namespaceRole = identity?.activeNamespaceRole ?? active?.role ?? "member";
  const needsMembers = Boolean(namespace) && active?.isShared === undefined && active?.memberCount === undefined;
  const members = needsMembers
    ? await gatewayGet<{ items?: unknown[] }>(`namespaces/${encodeURIComponent(namespace)}/members`)
    : null;
  const sharedNamespace = active?.isShared ?? (active?.memberCount !== undefined
    ? active.memberCount > 1
    : (members?.items?.length ?? 0) > 1);
  const breadcrumb = <Breadcrumb><BreadcrumbList><BreadcrumbItem><BreadcrumbLink render={<Link href="/agents"/>}>Agents</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem><BreadcrumbPage>Create agent</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>;
  return <ConsoleLayout breadcrumb={breadcrumb}><div className="mx-auto flex w-full max-w-6xl flex-col gap-6"><header className="flex flex-col gap-2"><h1 className="text-3xl font-medium tracking-tight">Create agent</h1><p className="text-sm text-muted-foreground">Configure a reusable agent that runs tasks in sandboxes.</p></header><Separator /><AgentForm canManage={identity?.role === "admin"} namespace={namespace} namespaceRole={namespaceRole} sharedNamespace={sharedNamespace}/></div></ConsoleLayout>;
}

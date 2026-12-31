import { Suspense } from "react";
import Link from "next/link";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentForm } from "@/app/(console)/agents/agent-form";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { SettingsSkeleton } from "@/components/loading-content";
import { getConsoleIdentity, requireConsoleSession } from "@/lib/console-identity";
import { gatewayGet } from "@/lib/gateway";

export const metadata = { title: "Create agent" };

const breadcrumb = <Breadcrumb><BreadcrumbList><BreadcrumbItem><BreadcrumbLink render={<Link href="/agents"/>}>Agents</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem><BreadcrumbPage>Create agent</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>;

export default async function NewAgentPage() {
  await requireConsoleSession();
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-col gap-2"><h1 className="text-2xl font-medium tracking-tight">Create agent</h1></header>
        <Suspense fallback={<SettingsSkeleton />}>
          <NewAgentForm />
        </Suspense>
      </div>
    </ConsoleLayout>
  );
}

async function NewAgentForm() {
  const session = await requireConsoleSession();
  // Namespace membership can exceed the session cookie, so the form waits for whoami.
  const identity = await getConsoleIdentity() ?? session.identity;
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
  return <AgentForm canManage={identity?.role === "admin"} namespace={namespace} namespaceRole={namespaceRole} sharedNamespace={sharedNamespace}/>;
}

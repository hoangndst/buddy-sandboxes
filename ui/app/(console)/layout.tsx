import { Fragment, Suspense } from "react";
import { redirect } from "next/navigation";
import { AppSidebar, AppSidebarFallback } from "@/components/app-sidebar";
import { SidebarProvider } from "@/components/ui/sidebar";
import { TooltipProvider } from "@/components/ui/tooltip";
import { getConsoleIdentity, namespaceDisplayName, requireConsoleSession } from "@/lib/console-identity";
import type { UserIdentity } from "@/lib/session";

export default function ConsoleGroupLayout({ children }: { children: React.ReactNode }) {
  return (
    <TooltipProvider>
      <SidebarProvider>
        <Suspense fallback={<AppSidebarFallback />}>
          <AuthenticatedConsole>{children}</AuthenticatedConsole>
        </Suspense>
      </SidebarProvider>
    </TooltipProvider>
  );
}

async function AuthenticatedConsole({ children }: { children: React.ReactNode }) {
  const session = await requireConsoleSession();

  const namespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace;
  const fallback = session.identity ? sidebarIdentity(session.identity, namespace) : undefined;
  return (
    <>
      <Suspense fallback={<AppSidebarFallback identity={fallback} pending />}>
        <ConsoleSidebar namespace={namespace} fallback={session.identity} />
      </Suspense>
      {/* Remount resource state on a namespace change, keeping the sidebar provider intact. */}
      <Fragment key={namespace}>{children}</Fragment>
    </>
  );
}

function sidebarIdentity(identity: UserIdentity, selected?: string) {
  const namespace = selected || identity.activeNamespace || identity.namespace || "Namespace";
  return {
    user: identity.user || identity.username || identity.email,
    role: identity.role,
    namespace,
    namespaceRole: identity.activeNamespaceRole,
    namespaceLabel: namespaceDisplayName(identity, namespace) || namespace,
    namespaces: identity.namespaces ?? [],
    ownedNamespaces: identity.ownedNamespaces,
    effectiveMaxOwnedNamespaces: identity.effectiveMaxOwnedNamespaces,
  };
}

async function ConsoleSidebar({ namespace, fallback }: { namespace?: string; fallback?: UserIdentity }) {
  const identity = await getConsoleIdentity() ?? fallback;
  if (!identity) redirect("/login");
  return <AppSidebar identity={sidebarIdentity(identity, namespace)} />;
}

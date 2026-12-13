import { getConsoleIdentity, namespaceDisplayName } from "@/lib/console-identity";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { getSession } from "@/lib/session";
import { AppSidebar } from "@/components/app-sidebar";
import { ConsoleShell } from "@/app/console-shell";

export async function ConsoleLayout({ children, breadcrumb, fullWidth = false }: { children: React.ReactNode; breadcrumb?: React.ReactNode; fullWidth?: boolean }) {
  await connection();
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt) redirect("/login");
  const identity = await getConsoleIdentity() ?? session.identity;
  const namespace = identity?.activeNamespace || session.activeNamespace || identity?.namespace || "Namespace";
  const user = identity?.user || identity?.username || "Buddy user";
  const sidebar = (
    <AppSidebar key={namespace} identity={{
      role: identity?.role,
      user,
      namespace,
      namespaceRole: identity?.activeNamespaceRole,
      namespaceLabel: namespaceDisplayName(identity, namespace) || namespace,
      namespaces: identity?.namespaces ?? [],
    }} />
  );
  return (
    <ConsoleShell namespace={namespace} sidebar={sidebar} breadcrumb={breadcrumb} fullWidth={fullWidth}>
      {children}
    </ConsoleShell>
  );
}

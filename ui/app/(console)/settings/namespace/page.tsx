import { getConsoleIdentity, namespaceDisplayName } from "@/lib/console-identity";
import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { NamespaceSettings } from "@/app/(console)/settings/namespace-settings";
import { getSession } from "@/lib/session";

export const instant = false;

export default async function NamespaceSettingsPage() {
  await connection();
  const session = await getSession();
  const identity = await getConsoleIdentity() ?? session.identity;
  const namespace = identity?.activeNamespace || session.activeNamespace || identity?.namespace;
  if (!namespace) redirect("/");
  const role = identity?.activeNamespaceRole ?? "member";
  const canViewAudit = role === "owner" || role === "admin" || identity?.role === "admin";
  return (
    <ConsoleLayout>
      <div className="mx-auto w-full max-w-3xl">
        <header className="mb-6">
          <h1 className="text-3xl font-medium tracking-tight">Namespace settings</h1>
        </header>
        <NamespaceSettings
          key={namespace + role}
          namespace={namespace}
          role={role}
          canViewAudit={canViewAudit}
          userId={identity?.id}
          namespaces={identity?.namespaces ?? []}
          savedName={namespaceDisplayName(identity, namespace)}
        />
      </div>
    </ConsoleLayout>
  );
}

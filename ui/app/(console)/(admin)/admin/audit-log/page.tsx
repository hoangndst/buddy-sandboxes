import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { AuditLog } from "@/app/(console)/namespace/audit-log/audit-log";
import { gatewayGet } from "@/lib/gateway";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { getConsoleIdentity } from "@/lib/console-identity";

export const instant = false;

export default async function AdminAuditPage({
  searchParams,
}: {
  searchParams: Promise<{ namespace?: string | string[] }>;
}) {
  await connection();
  const identity = await getConsoleIdentity();
  if (identity?.role !== "admin") redirect("/");
  const { namespace: query } = await searchParams;
  const users = await gatewayGet<{ items?: { namespace?: string }[] }>("admin/users").catch(() => null);
  const names = new Map<string, string>();
  for (const user of users?.items ?? []) {
    if (user.namespace) names.set(user.namespace, user.namespace);
  }
  for (const item of identity.namespaces ?? []) {
    names.set(item.name, item.displayName || item.name);
  }
  const active = identity.activeNamespace || identity.namespace;
  if (active && !names.has(active)) names.set(active, active);
  const requested = typeof query === "string" ? query.trim() : "";
  if (requested && !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(requested)) redirect("/admin/audit-log");
  if (requested && !names.has(requested)) names.set(requested, requested);
  const options = Array.from(names, ([value, label]) => ({ value, label }))
    .sort((a, b) => a.label.localeCompare(b.label));
  const namespace = requested || active || options[0]?.value;

  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
        <h1 className="text-3xl font-medium tracking-tight">Audit log</h1>
        {!users && <p role="status">Could not load namespaces from user accounts.</p>}
        {namespace ? (
          <AuditLog key={namespace} namespace={namespace} namespaces={options} />
        ) : (
          <Empty><EmptyHeader><EmptyTitle>No namespaces available</EmptyTitle></EmptyHeader></Empty>
        )}
      </div>
    </ConsoleLayout>
  );
}

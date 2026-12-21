import { getConsoleIdentity } from "@/lib/console-identity";
import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { AuditLog } from "./audit-log";
import { getSession } from "@/lib/session";

export const instant = false;

export const metadata = { title: "Namespace audit log" };

export default async function AuditPage() {
  await connection();
  const [session, freshIdentity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const identity = freshIdentity ?? session.identity;
  const namespace =
    identity?.activeNamespace || session.activeNamespace || identity?.namespace;
  if (!namespace) redirect("/");
  const role = identity?.activeNamespaceRole ?? "member";
  const canViewAudit =
    role === "owner" || role === "admin";
  if (!canViewAudit) redirect("/");
  return (
    <ConsoleLayout>
      <div className="mx-auto w-full min-w-0 max-w-7xl">
        <header className="mb-6">
          <h1 className="text-3xl font-medium tracking-tight">Namespace audit log</h1>
          <p className="mt-2 text-sm text-muted-foreground">
            Last 90 days
          </p>
        </header>
        <AuditLog key={namespace} namespace={namespace} />
      </div>
    </ConsoleLayout>
  );
}

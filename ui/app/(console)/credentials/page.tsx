export const instant = false;

import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { CredentialsConsole } from "@/app/(console)/credentials/credentials-console";
import { getSession } from "@/lib/session";
import { getConsoleIdentity } from "@/lib/console-identity";

export default async function CredentialsPage() {
  await connection();
  const [session, identity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const currentIdentity = identity ?? session.identity;
  const namespaceRole = currentIdentity?.activeNamespaceRole ?? "member";
  const canManageNamespace = currentIdentity?.role === "admin" || namespaceRole === "owner" || namespaceRole === "admin";
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Credentials</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Configure model provider and Git credentials for your namespace. Secret values are write-only.</p></header><CredentialsConsole canManageNamespace={canManageNamespace}/></div></ConsoleLayout>;
}

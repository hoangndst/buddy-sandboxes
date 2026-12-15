export const instant = false;

import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentsConsole } from "@/app/(console)/agents/agents-console";
import { getSession } from "@/lib/session";
import { getConsoleIdentity } from "@/lib/console-identity";

export default async function AgentsPage() {
  await connection();
  const [session, identity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const currentIdentity = identity ?? session.identity;
  const canManage = currentIdentity?.role === "admin";
  const namespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace || "";
  const canManageNamespace = canManage || currentIdentity?.activeNamespaceRole === "owner" || currentIdentity?.activeNamespaceRole === "admin";
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Agents</h1><p className="mt-2 max-w-prose text-sm text-muted-foreground">Configure agents for task runs.</p></header><AgentsConsole canManage={canManage} canManageNamespace={canManageNamespace} namespace={namespace}/></div></ConsoleLayout>;
}

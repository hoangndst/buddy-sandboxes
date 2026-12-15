export const instant = false;

import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentsConsole } from "@/app/(console)/agents/agents-console";
import { getSession } from "@/lib/session";
import { getConsoleIdentity } from "@/lib/console-identity";

export const metadata = { title: "Agents" };

export default async function AgentsPage() {
  await connection();
  const [session, identity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const currentIdentity = identity ?? session.identity;
  const canManage = currentIdentity?.role === "admin";
  const namespace = currentIdentity?.activeNamespace || session.activeNamespace || currentIdentity?.namespace || "";
  const canManageNamespace = canManage || currentIdentity?.activeNamespaceRole === "owner" || currentIdentity?.activeNamespaceRole === "admin";
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><AgentsConsole canManage={canManage} canManageNamespace={canManageNamespace} namespace={namespace}/></div></ConsoleLayout>;
}

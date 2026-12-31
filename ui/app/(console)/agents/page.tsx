import { ConsoleLayout } from "@/app/console-layout";
import { AgentsConsole } from "@/app/(console)/agents/agents-console";
import { requireConsoleSession } from "@/lib/console-identity";

export const metadata = { title: "Agents" };

export default async function AgentsPage() {
  const session = await requireConsoleSession();
  const identity = session.identity;
  const canManage = identity?.role === "admin";
  const namespace = identity?.activeNamespace || session.activeNamespace || identity?.namespace || "";
  const canManageNamespace = canManage || identity?.activeNamespaceRole === "owner" || identity?.activeNamespaceRole === "admin";
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><AgentsConsole canManage={canManage} canManageNamespace={canManageNamespace} namespace={namespace}/></div></ConsoleLayout>;
}

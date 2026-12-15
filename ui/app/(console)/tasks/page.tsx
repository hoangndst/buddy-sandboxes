export const instant = false;

import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { TasksConsole } from "@/app/(console)/tasks/tasks-console";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";

export default async function TasksPage() {
  await connection();
  const session = await getSession();
  const identity = await getConsoleIdentity() ?? session.identity;
  const role = identity?.activeNamespaceRole ?? "member";
  const canManageNamespace = role === "owner" || role === "admin" || identity?.role === "admin";
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><TasksConsole userId={identity?.id} canManageNamespace={canManageNamespace}/></div></ConsoleLayout>;
}

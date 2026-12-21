export const instant = false;

import { redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { TasksConsole } from "@/app/(console)/tasks/tasks-console";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";

export const metadata = { title: "Tasks" };

export default async function TasksPage() {
  await connection();
  const [session, freshIdentity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const identity = freshIdentity ?? session.identity;
  const namespace = identity?.activeNamespace || session.activeNamespace || identity?.namespace;
  if (!namespace) redirect("/");
  const role = identity?.activeNamespaceRole ?? "member";
  const canManageNamespace = role === "owner" || role === "admin" || identity?.role === "admin";
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><TasksConsole namespace={namespace} userId={identity?.id} canManageNamespace={canManageNamespace}/></div></ConsoleLayout>;
}

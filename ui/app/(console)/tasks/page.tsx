import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { TasksConsole } from "@/app/(console)/tasks/tasks-console";
import { requireConsoleSession } from "@/lib/console-identity";

export const metadata = { title: "Tasks" };

export default async function TasksPage() {
  const session = await requireConsoleSession();
  const identity = session.identity;
  const namespace = identity?.activeNamespace || session.activeNamespace || identity?.namespace;
  if (!namespace) redirect("/");
  const role = identity?.activeNamespaceRole ?? "member";
  const canManageNamespace = role === "owner" || role === "admin" || identity?.role === "admin";
  return <ConsoleLayout><TasksConsole namespace={namespace} userId={identity?.id} canManageNamespace={canManageNamespace}/></ConsoleLayout>;
}

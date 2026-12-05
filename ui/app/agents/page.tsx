export const instant = false;

import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentsConsole } from "@/app/agents/agents-console";
import { getSession } from "@/lib/session";

export default async function AgentsPage() {
  await connection();
  const session = await getSession();
  const canManage = session.identity?.role === "admin";
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Agents</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Manage agent configurations and runtime harnesses.</p></header><AgentsConsole canManage={canManage} namespace={session.identity?.namespace}/></div></ConsoleLayout>;
}

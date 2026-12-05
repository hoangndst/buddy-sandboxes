import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AgentBreadcrumb } from "@/app/agents/agent-breadcrumb";
import { AgentForm } from "@/app/agents/agent-form";
import { getSession } from "@/lib/session";

export const instant = false;

export default async function NewAgentPage() {
  await connection();
  const session = await getSession();
  return <ConsoleLayout breadcrumb={<AgentBreadcrumb leaf="Create agent"/>}><div className="mx-auto w-full max-w-3xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Create an agent</h1><p className="mt-3 text-sm text-muted-foreground">Configure the harness and instructions used for task runs.</p></header><AgentForm canManage={session.identity?.role === "admin"}/></div></ConsoleLayout>;
}

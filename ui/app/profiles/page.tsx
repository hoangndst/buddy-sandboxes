export const instant = false;

import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { ProfilesConsole } from "@/app/profiles/profiles-console";
import { getSession } from "@/lib/session";

export default async function ProfilesPage() {
  await connection();
  const session = await getSession();
  const canManage = session.identity?.role === "admin";
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Agent profiles</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Inspect harness profiles and configure which agent settings tasks use.</p></header><ProfilesConsole canManage={canManage}/></div></ConsoleLayout>;
}

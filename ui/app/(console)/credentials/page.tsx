export const instant = false;

import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { CredentialsHub } from "@/app/(console)/credentials/credentials-hub";
import { getSession } from "@/lib/session";
import { getConsoleIdentity } from "@/lib/console-identity";
import { canManageNamespace as canManage } from "@/lib/console-access";

export const metadata = { title: "Credentials" };

export default async function CredentialsPage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  await connection();
  const [session, identity, params] = await Promise.all([getSession(), getConsoleIdentity(), searchParams]);
  const currentIdentity = identity ?? session.identity;
  const canManageNamespace = canManage(currentIdentity);
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Credentials</h1></header><CredentialsHub canManageNamespace={canManageNamespace} initialTab={params.tab === "connectors" ? "connectors" : "keys"}/></div></ConsoleLayout>;
}

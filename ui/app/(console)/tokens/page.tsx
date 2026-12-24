import { connection } from "next/server";
import { getConsoleIdentity } from "@/lib/console-identity";
export const instant = false;

import { ConsoleLayout } from "@/app/console-layout";
import { TokensConsole } from "@/app/(console)/tokens/tokens-console";

export const metadata = { title: "Tokens & sessions" };

export default async function TokensPage({ searchParams }: PageProps<"/tokens">) {
  await connection();
  const [params, identity] = await Promise.all([searchParams, getConsoleIdentity()]);
  const githubLinked = typeof params.githubLinked === "string" ? params.githubLinked : undefined;
  const githubError = typeof params.githubError === "string" ? params.githubError : undefined;
  return <ConsoleLayout><div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6"><header><h1 className="text-3xl font-medium tracking-tight">Tokens & sessions</h1></header><TokensConsole externalIdentities={identity ? identity.externalIdentities ?? [] : null} githubLinked={githubLinked} githubError={githubError}/></div></ConsoleLayout>;
}

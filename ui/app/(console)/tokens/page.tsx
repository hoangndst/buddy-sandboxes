import { connection } from "next/server";
import { getConsoleIdentity } from "@/lib/console-identity";
export const instant = false;

import { ConsoleLayout } from "@/app/console-layout";
import { TokensConsole } from "@/app/(console)/tokens/tokens-console";

export default async function TokensPage({ searchParams }: PageProps<"/tokens">) {
  await connection();
  const [params, identity] = await Promise.all([searchParams, getConsoleIdentity()]);
  const githubLinked = typeof params.githubLinked === "string" ? params.githubLinked : undefined;
  const githubError = typeof params.githubError === "string" ? params.githubError : undefined;
  return <ConsoleLayout><div className="mx-auto w-full max-w-5xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Tokens & sessions</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Manage your credentials and the identity providers linked to your Buddy account.</p></header><TokensConsole externalIdentities={identity ? identity.externalIdentities ?? [] : null} githubLinked={githubLinked} githubError={githubError}/></div></ConsoleLayout>;
}

import { ConsoleLayout } from "@/app/console-layout";
import { TokensConsole } from "@/app/(console)/tokens/tokens-console";
import { requireConsoleSession } from "@/lib/console-identity";

export const metadata = { title: "Tokens & sessions" };

export default async function TokensPage({ searchParams }: PageProps<"/tokens">) {
  const [params, session] = await Promise.all([searchParams, requireConsoleSession()]);
  const identity = session.identity;
  const githubLinked = typeof params.githubLinked === "string" ? params.githubLinked : undefined;
  const githubError = typeof params.githubError === "string" ? params.githubError : undefined;
  return <ConsoleLayout><div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6"><header><h1 className="text-2xl font-medium tracking-tight">Tokens & sessions</h1></header><TokensConsole externalIdentities={identity ? identity.externalIdentities ?? [] : null} githubLinked={githubLinked} githubError={githubError}/></div></ConsoleLayout>;
}

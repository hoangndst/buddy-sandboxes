import { ConsoleLayout } from "@/app/console-layout";
import { CredentialsHub } from "@/app/(console)/credentials/credentials-hub";
import { canManageNamespace as canManage } from "@/lib/console-access";
import { requireConsoleSession } from "@/lib/console-identity";

export const metadata = { title: "Credentials" };

export default async function CredentialsPage() {
  const session = await requireConsoleSession();
  const canManageNamespace = canManage(session.identity);
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-6"><h1 className="text-2xl font-medium tracking-tight">Credentials</h1></header><CredentialsHub canManageNamespace={canManageNamespace}/></div></ConsoleLayout>;
}

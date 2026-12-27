import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { canManageNamespace, isPlatformAdmin } from "@/lib/console-access";
import { ConnectorsConsole } from "./connectors-console";

export const instant = false;
export const metadata = { title: "Connectors" };

export default async function ConnectorsPage() {
  await connection();
  const [session, identity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const currentIdentity = identity ?? session.identity;
  const namespace = session.activeNamespace || currentIdentity?.activeNamespace || currentIdentity?.namespace || "";
  return (
    <ConsoleLayout>
      <ConnectorsConsole
        key={namespace}
        canManageNamespace={canManageNamespace(currentIdentity)}
        platformAdmin={isPlatformAdmin(currentIdentity)}
      />
    </ConsoleLayout>
  );
}

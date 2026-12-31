import { ConsoleLayout } from "@/app/console-layout";
import { canManageNamespace, isPlatformAdmin } from "@/lib/console-access";
import { requireConsoleSession } from "@/lib/console-identity";
import { ConnectorsConsole } from "./connectors-console";

export const metadata = { title: "Connectors" };

export default async function ConnectorsPage() {
  const session = await requireConsoleSession();
  const identity = session.identity;
  const namespace = session.activeNamespace || identity?.activeNamespace || identity?.namespace || "";
  return (
    <ConsoleLayout>
      <ConnectorsConsole
        key={namespace}
        canManageNamespace={canManageNamespace(identity)}
        platformAdmin={isPlatformAdmin(identity)}
      />
    </ConsoleLayout>
  );
}

import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { NamespaceSettings } from "@/app/settings/namespace-settings";
import { getSession } from "@/lib/session";

export const instant = false;

export default async function NamespaceSettingsPage() {
  await connection();
  const session = await getSession();
  const namespace =
    session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace;
  if (!namespace) redirect("/");
  const role = session.identity?.activeNamespaceRole ?? "member";
  return (
    <ConsoleLayout>
      <div className="mx-auto w-full max-w-3xl">
        <header className="mb-6">
          <h1 className="text-3xl font-medium tracking-tight">Namespace settings</h1>
        </header>
        <NamespaceSettings
          key={namespace + role}
          namespace={namespace}
          role={role}
          userId={session.identity?.id}
        />
      </div>
    </ConsoleLayout>
  );
}

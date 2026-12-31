import { Suspense } from "react";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { SettingsSkeleton } from "@/components/loading-content";
import { getConsoleIdentity, namespaceDisplayName, requireConsoleSession } from "@/lib/console-identity";
import { NamespaceSettings } from "./namespace-settings";

export const metadata = { title: "Namespace settings" };

export default async function NamespaceSettingsPage() {
  await requireConsoleSession();
  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-6">
        <header>
          <h1 className="text-2xl font-medium tracking-tight">Namespace settings</h1>
        </header>
        <Suspense fallback={<SettingsSkeleton />}>
          <NamespaceSettingsBody />
        </Suspense>
      </div>
    </ConsoleLayout>
  );
}

async function NamespaceSettingsBody() {
  const session = await requireConsoleSession();
  // The membership list can exceed the session cookie, so settings wait for whoami.
  const identity = await getConsoleIdentity() ?? session.identity;
  const namespace = identity?.activeNamespace || session.activeNamespace || identity?.namespace;
  if (!namespace) redirect("/");
  const role = identity?.activeNamespaceRole ?? "member";
  return (
    <NamespaceSettings
      key={namespace + role}
      namespace={namespace}
      role={role}
      userId={identity?.id}
      namespaces={identity?.namespaces ?? []}
      savedName={namespaceDisplayName(identity, namespace)}
    />
  );
}

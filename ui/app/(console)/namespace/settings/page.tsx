import { getConsoleIdentity, namespaceDisplayName } from "@/lib/console-identity";
import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { Separator } from "@/components/ui/separator";
import { NamespaceSettings } from "./namespace-settings";
import { getSession } from "@/lib/session";

export const instant = false;

export const metadata = { title: "Namespace settings" };

export default async function NamespaceSettingsPage() {
  await connection();
  const [session, freshIdentity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const identity = freshIdentity ?? session.identity;
  const namespace = identity?.activeNamespace || session.activeNamespace || identity?.namespace;
  if (!namespace) redirect("/");
  const role = identity?.activeNamespaceRole ?? "member";
  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-6">
        <header>
          <h1 className="text-3xl font-medium tracking-tight">Namespace settings</h1>
        </header>
        <Separator />
        <NamespaceSettings
          key={namespace + role}
          namespace={namespace}
          role={role}
          userId={identity?.id}
          namespaces={identity?.namespaces ?? []}
          savedName={namespaceDisplayName(identity, namespace)}
        />
      </div>
    </ConsoleLayout>
  );
}

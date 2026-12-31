import { ConsoleLayout } from "@/app/console-layout";
import { requireConsoleSession } from "@/lib/console-identity";
import { AdminSettingsConsole } from "./settings-console";

export const instant = false;

export const metadata = { title: "Administration settings" };

export default async function AdminSettingsPage() {
  const { identity } = await requireConsoleSession();
  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
        <h1 className="text-2xl font-medium tracking-tight">Administration settings</h1>
        <AdminSettingsConsole viewer={identity?.id ? { id: identity.id, name: identity.user || identity.email } : undefined} />
      </div>
    </ConsoleLayout>
  );
}

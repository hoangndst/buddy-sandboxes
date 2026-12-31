import { ConsoleLayout } from "@/app/console-layout";
import { AccountSettings } from "./account-settings";
import { requireConsoleSession } from "@/lib/console-identity";

export const metadata = { title: "Account settings" };

export default async function SettingsPage() {
  const session = await requireConsoleSession();
  const account = session.identity ?? { email: "", user: "" };
  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-6">
        <header>
          <h1 className="text-2xl font-medium tracking-tight">Account settings</h1>
        </header>
        <AccountSettings identity={account} />
      </div>
    </ConsoleLayout>
  );
}

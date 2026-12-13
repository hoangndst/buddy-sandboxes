import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { AccountSettings } from "@/app/settings/account-settings";
import { gatewayGet } from "@/lib/gateway";
import { getSession, type UserIdentity } from "@/lib/session";

export const instant = false;

export default async function SettingsPage() {
  await connection();
  const [identity, session] = await Promise.all([gatewayGet<UserIdentity>("auth/whoami"), getSession()]);
  const account = identity ?? session.identity ?? { email: "", user: "" };
  return (
    <ConsoleLayout>
      <div className="mx-auto w-full max-w-3xl">
        <header className="mb-6">
          <h1 className="text-3xl font-medium tracking-tight">Account settings</h1>
        </header>
        <AccountSettings identity={account} />
      </div>
    </ConsoleLayout>
  );
}

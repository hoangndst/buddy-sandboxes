import { ConsoleLayout } from "@/app/console-layout";
import { AdminSettingsConsole } from "./settings-console";

export const instant = false;

export const metadata = { title: "Administration settings" };

export default function AdminSettingsPage() {
  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
        <h1 className="text-page-title">Administration settings</h1>
        <AdminSettingsConsole />
      </div>
    </ConsoleLayout>
  );
}

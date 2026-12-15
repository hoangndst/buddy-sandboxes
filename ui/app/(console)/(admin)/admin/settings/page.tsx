import { ConsoleLayout } from "@/app/console-layout";
import { AdminSettingsConsole } from "./settings-console";

export const instant = false;

export const metadata = { title: "Administration settings" };

export default function AdminSettingsPage() {
  return (
    <ConsoleLayout>
      <div className="mx-auto w-full min-w-0 max-w-7xl">
        <h1 className="mb-6 text-3xl font-medium tracking-tight">Administration settings</h1>
        <AdminSettingsConsole />
      </div>
    </ConsoleLayout>
  );
}

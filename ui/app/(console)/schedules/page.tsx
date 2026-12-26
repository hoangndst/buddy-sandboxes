import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { SchedulesConsole } from "./schedules-console";

export const instant = false;
export const metadata = { title: "Schedules" };

export default async function SchedulesPage() {
  await connection();
  const [session, identity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const namespace =
    session.activeNamespace || identity?.activeNamespace || identity?.namespace || "";
  return (
    <ConsoleLayout>
      <SchedulesConsole key={namespace} />
    </ConsoleLayout>
  );
}

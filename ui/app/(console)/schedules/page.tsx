import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { getSession } from "@/lib/session";
import { SchedulesConsole } from "./schedules-console";

export const instant = false;
export const metadata = { title: "Schedules" };

export default async function SchedulesPage() {
  await connection();
  // The namespace only keys this list, so the session copy is enough.
  const session = await getSession();
  const namespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace || "";
  return (
    <ConsoleLayout>
      <SchedulesConsole key={namespace} />
    </ConsoleLayout>
  );
}

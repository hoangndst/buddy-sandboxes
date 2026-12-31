import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { getSession } from "@/lib/session";
import { SkillsConsole } from "./skills-console";
export const instant = false;
export const metadata = { title: "Skills" };
export default async function SkillsPage() {
  await connection();
  // The namespace only keys this list, so the session copy is enough.
  const session = await getSession();
  const namespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace || "";
  return (
    <ConsoleLayout>
      <SkillsConsole key={namespace} />
    </ConsoleLayout>
  );
}

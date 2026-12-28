import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { SkillsConsole } from "./skills-console";
export const instant = false;
export const metadata = { title: "Skills" };
export default async function SkillsPage() {
  await connection();
  const [session, identity] = await Promise.all([
    getSession(),
    getConsoleIdentity(),
  ]);
  const namespace =
    session.activeNamespace ||
    identity?.activeNamespace ||
    identity?.namespace ||
    "";
  return (
    <ConsoleLayout>
      <SkillsConsole key={namespace} />
    </ConsoleLayout>
  );
}

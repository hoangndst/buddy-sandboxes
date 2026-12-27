import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { canManageNamespace } from "@/lib/console-access";
import { SkillsConsole } from "./skills-console";
export const instant = false;
export const metadata = { title: "Skills" };
export default async function SkillsPage() {
  await connection();
  const [session, identity] = await Promise.all([
    getSession(),
    getConsoleIdentity(),
  ]);
  const currentIdentity = identity ?? session.identity;
  const namespace =
    session.activeNamespace ||
    currentIdentity?.activeNamespace ||
    currentIdentity?.namespace ||
    "";
  return (
    <ConsoleLayout>
      <SkillsConsole key={namespace} canManage={canManageNamespace(currentIdentity)} />
    </ConsoleLayout>
  );
}

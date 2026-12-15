import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { HarnessesConsole, type Harness } from "@/app/(console)/agents/harnesses-console";
import { gatewayGet } from "@/lib/gateway";

export const instant = false;

export const metadata = { title: "Runtimes" };

export default async function RuntimesPage() {
  await connection();
  const data = await gatewayGet<{ items?: Harness[] }>("admin/harnesses");
  if (!data) redirect("/login");
  return (
    <ConsoleLayout>
      <div className="mx-auto w-full min-w-0 max-w-7xl">
        <HarnessesConsole harnesses={data.items ?? []} />
      </div>
    </ConsoleLayout>
  );
}

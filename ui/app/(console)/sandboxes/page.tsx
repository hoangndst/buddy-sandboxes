import Link from "next/link";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { Plus } from "@phosphor-icons/react/dist/ssr";
import { ConsoleLayout } from "@/app/console-layout";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { gatewayGet } from "@/lib/gateway";
import { sandboxDisplayStatus } from "@/lib/sandbox-status";
import { SandboxesList, type SandboxListItem } from "./sandboxes-list";

export const instant = false;
export const metadata = { title: "Sandboxes" };

export default async function SandboxesPage() {
  await connection();
  const data = await gatewayGet<{ items?: SandboxListItem[]; total?: number }>(
    "sandboxes",
  );
  if (!data) redirect("/login");
  const items = data.items ?? [];
  const running = items.filter(
    (item) => sandboxDisplayStatus(item).toLowerCase() === "running",
  ).length;

  return (
    <ConsoleLayout>
      <div className="mx-auto w-full max-w-7xl">
        <PageHeader
          title="Sandboxes"
          description={items.length ? `${running} of ${items.length} running` : undefined}
          actions={
            <Button nativeButton={false} render={<Link href="/sandboxes/new" />}>
              <Plus data-icon="inline-start" aria-hidden="true" />
              Create sandbox
            </Button>
          }
        />
        <SandboxesList items={items} />
      </div>
    </ConsoleLayout>
  );
}

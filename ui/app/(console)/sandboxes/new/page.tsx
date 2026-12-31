export const instant = false;

import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { CreateSandboxForm } from "@/app/(console)/sandboxes/new/create-form";
import { SandboxBreadcrumb } from "@/app/(console)/sandboxes/[name]/sandbox-breadcrumb";
import { getSession } from "@/lib/session";

export const metadata = { title: "Create sandbox" };

export default async function NewSandboxPage() {
  await connection();
  const session = await getSession();
  return (
    <ConsoleLayout breadcrumb={<SandboxBreadcrumb create/>}>
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-col gap-2">
          <h1 className="text-2xl font-medium tracking-tight">Create sandbox</h1>
        </header>
        <CreateSandboxForm namespace={session.activeNamespace ?? ""}/>
      </div>
    </ConsoleLayout>
  );
}

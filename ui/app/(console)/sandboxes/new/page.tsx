export const instant = false;

import { ConsoleLayout } from "@/app/console-layout";
import { CreateSandboxForm } from "@/app/(console)/sandboxes/new/create-form";
import { SandboxBreadcrumb } from "@/app/(console)/sandboxes/[name]/sandbox-breadcrumb";

export default function NewSandboxPage() {
  return <ConsoleLayout breadcrumb={<SandboxBreadcrumb create/>}><div className="mx-auto w-full max-w-3xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Create a sandbox</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Choose a Buddy agent image, then optionally clone a repository into the workspace.</p></header><CreateSandboxForm/></div></ConsoleLayout>;
}

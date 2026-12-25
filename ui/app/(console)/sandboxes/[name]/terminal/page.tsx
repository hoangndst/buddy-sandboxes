import { StatusBadge } from "@/components/status-badge";
export const instant = false;

import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ArrowLeft } from "@phosphor-icons/react/dist/ssr";
import { ConsoleLayout } from "@/app/console-layout";
import { SandboxBreadcrumb } from "@/app/(console)/sandboxes/[name]/sandbox-breadcrumb";
import { BrowserTerminal } from "@/app/(console)/sandboxes/[name]/browser-terminal";
import { Button } from "@/components/ui/button";
import { gatewayGet } from "@/lib/gateway";
import { buddyApiUrl } from "@/lib/session";

type Sandbox = { name: string; phase?: string; workspace?: { mountPath?: string }; effectiveWorkspace?: { mountPath: string } };

export default async function SandboxTerminalPage({ params }: { params: Promise<{ name: string }> }) {
  await connection();
  const { name } = await params;
  const sandbox = await gatewayGet<Sandbox>(`sandboxes/${encodeURIComponent(name)}`);
  if (!sandbox) redirect("/login");
  if (!sandbox.name) notFound();
  const running = sandbox.phase?.toLowerCase() === "running";

  return <ConsoleLayout breadcrumb={<SandboxBreadcrumb name={sandbox.name} terminal/>} fullWidth><div className="mx-auto flex h-full min-h-0 w-full max-w-[1600px] flex-1 flex-col gap-2">
    <header className="mb-2 flex flex-wrap items-center justify-between gap-4">
      <div className="flex min-w-0 flex-wrap items-center gap-3"><h1 className="text-xl font-medium">Terminal</h1><StatusBadge status={sandbox.phase}/><span className="min-w-0 truncate font-mono text-xs text-muted-foreground">{sandbox.name}</span></div>
      <Button nativeButton={false} variant="outline" size="sm" render={<Link href={`/sandboxes/${encodeURIComponent(name)}`}/>}><ArrowLeft data-icon="inline-start" aria-hidden="true"/>Back to sandbox</Button>
    </header>
    <BrowserTerminal name={sandbox.name} wsOrigin={buddyApiUrl("/").origin} enabled={running} hostClassName="min-h-0 flex-1" workingDir={sandbox.effectiveWorkspace?.mountPath ?? sandbox.workspace?.mountPath ?? "/workspace"}/>
  </div></ConsoleLayout>;
}

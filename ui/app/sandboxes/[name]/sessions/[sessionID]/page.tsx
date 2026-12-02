export const instant = false;

import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ArrowLeft } from "@phosphor-icons/react/dist/ssr";
import { BrowserTerminal } from "@/app/sandboxes/[name]/browser-terminal";
import { ConsoleLayout } from "@/app/console-layout";
import { SandboxBreadcrumb } from "@/app/sandboxes/[name]/sandbox-breadcrumb";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { gatewayGet } from "@/lib/gateway";
import { buddyApiUrl } from "@/lib/session";

type Sandbox = { name: string; phase?: string };
type Session = { id: string; state: string; command: string[]; workingDir: string };

export default async function SandboxSessionPage({ params }: { params: Promise<{ name: string; sessionID: string }> }) {
  await connection();
  const { name, sessionID } = await params;
  const [sandbox, session] = await Promise.all([
    gatewayGet<Sandbox>(`sandboxes/${encodeURIComponent(name)}`),
    gatewayGet<Session>(`sandboxes/${encodeURIComponent(name)}/sessions/${encodeURIComponent(sessionID)}`),
  ]);
  if (!sandbox || !session) redirect("/login");
  if (!sandbox.name || !session.id) notFound();
  const running = sandbox.phase?.toLowerCase() === "running";

  return <ConsoleLayout breadcrumb={<SandboxBreadcrumb name={sandbox.name} terminal leaf="Process session"/>} fullWidth><div className="mx-auto flex h-full min-h-0 w-full max-w-[1600px] flex-1 flex-col gap-2">
    <header className="mb-2 flex flex-wrap items-center justify-between gap-4">
      <div className="flex flex-wrap items-center gap-3"><h1 className="text-xl font-medium">Process session</h1><Badge variant={session.state === "running" ? "secondary" : "outline"}>{session.state}</Badge><span className="font-mono text-xs text-muted-foreground">{session.id}</span></div>
      <Button nativeButton={false} variant="outline" size="sm" render={<Link href={`/sandboxes/${encodeURIComponent(name)}`}/>}> <ArrowLeft data-icon="inline-start" aria-hidden="true"/>Back to sandbox</Button>
    </header>
    <p className="text-sm text-muted-foreground">{session.command.join(" ")} · {session.workingDir}</p>
    <BrowserTerminal name={sandbox.name} wsOrigin={buddyApiUrl("/").origin} enabled={running} hostClassName="min-h-0 flex-1" sessionId={session.id}/>
  </div></ConsoleLayout>;
}

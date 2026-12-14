import { StatusBadge } from "@/components/status-badge";
export const instant = false;

import Link from "next/link";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { Plus } from "@phosphor-icons/react/dist/ssr";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

type Sandbox = { name: string; phase?: string; image?: string; namespace?: string; createdAt?: string; credentialId?: string | null; credentialName?: string | null; credentialService?: string | null };

function formatSandboxCredential(sandbox: Sandbox) {
  if (sandbox.credentialName) return sandbox.credentialService ? `${sandbox.credentialName} (${sandbox.credentialService})` : sandbox.credentialName;
  if (sandbox.credentialId) return sandbox.credentialId;
  return "-";
}

export default async function SandboxesPage() {
  await connection();
  const data = await gatewayGet<{ items?: Sandbox[]; total?: number }>("sandboxes");
  if (!data) redirect("/login");
  const items = data.items ?? [];
  const running = items.filter((item) => item.phase?.toLowerCase() === "running").length;
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl">
    <header className="mb-8 flex flex-col justify-between gap-6 sm:flex-row sm:items-end"><div><h1 className="text-3xl font-medium tracking-tight">Sandboxes</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Isolated environments for building, testing, and running agent work.</p></div><Link className={buttonVariants()} href="/sandboxes/new"><Plus data-icon="inline-start" aria-hidden="true"/>New sandbox</Link></header>
    <section className="mb-8 grid gap-4 sm:grid-cols-3" aria-label="Sandbox totals">
      {[["Total environments", data.total ?? items.length, "Visible in your namespace"], ["Running", running, "Currently ready"], ["Other states", Math.max(0, items.length - running), "Pending, suspended, or stopped"]].map(([label, value, note]) => <Card key={label}><CardContent className="grid gap-2"><span className="text-sm text-muted-foreground">{label}</span><strong className="font-mono text-3xl font-normal tabular-nums">{value}</strong><span className="text-xs text-muted-foreground">{note}</span></CardContent></Card>)}
    </section>
    <div className="mb-3 flex items-baseline justify-between gap-4"><h2 className="text-base font-medium">All environments</h2><p className="text-sm text-muted-foreground">{items.length} shown</p></div>
    {items.length ? <Card className="overflow-x-auto"><CardContent className="p-0"><Table className="min-w-[780px]"><TableHeader><TableRow><TableHead>Name</TableHead><TableHead>Container image</TableHead><TableHead>Credential</TableHead><TableHead>Phase</TableHead><TableHead>Namespace</TableHead><TableHead className="text-right">Created</TableHead></TableRow></TableHeader><TableBody>{items.map((item) => <TableRow key={item.name}><TableCell><Link className="font-medium hover:text-primary hover:underline" href={`/sandboxes/${encodeURIComponent(item.name)}`}>{item.name}</Link></TableCell><TableCell className="max-w-80 truncate text-muted-foreground">{item.image || "-"}</TableCell><TableCell className="max-w-52 truncate text-muted-foreground">{formatSandboxCredential(item)}</TableCell><TableCell><StatusBadge status={item.phase}/></TableCell><TableCell className="text-muted-foreground">{item.namespace || "-"}</TableCell><TableCell className="text-right text-muted-foreground">{item.createdAt ? new Date(item.createdAt).toLocaleDateString() : "-"}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card> : <Card><CardContent><Empty><EmptyHeader><EmptyTitle>Create your first sandbox</EmptyTitle><EmptyDescription>Choose a container image and optionally connect a Git repository.</EmptyDescription></EmptyHeader><Link className={buttonVariants()} href="/sandboxes/new"><Plus data-icon="inline-start" aria-hidden="true"/>Create sandbox</Link></Empty></CardContent></Card>}
  </div></ConsoleLayout>;
}

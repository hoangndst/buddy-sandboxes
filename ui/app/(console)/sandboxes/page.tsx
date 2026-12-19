import { sandboxDisplayStatus, sandboxIsSleeping } from "@/lib/sandbox-status";
import { WakeSandbox } from "@/components/wake-sandbox";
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
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

type Sandbox = {
  suspensionPhase?: string;
  name: string;
  phase?: string;
  image?: string;
  namespace?: string;
  createdAt?: string;
  credentialId?: string | null;
  credentialName?: string | null;
  credentialService?: string | null;
};

function formatSandboxCredential(sandbox: Sandbox) {
  if (sandbox.credentialName)
    return sandbox.credentialService
      ? `${sandbox.credentialName} (${sandbox.credentialService})`
      : sandbox.credentialName;
  if (sandbox.credentialId) return sandbox.credentialId;
  return "-";
}

export const metadata = { title: "Sandboxes" };

export default async function SandboxesPage() {
  await connection();
  const data = await gatewayGet<{ items?: Sandbox[]; total?: number }>(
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
        <header className="mb-8 flex flex-col justify-between gap-6 sm:flex-row sm:items-end">
          <div>
            <h1 className="text-3xl font-medium tracking-tight">Sandboxes</h1>
          </div>
          <Link className={buttonVariants()} href="/sandboxes/new">
            <Plus data-icon="inline-start" aria-hidden="true" />
            Create sandbox
          </Link>
        </header>
        <p className="mb-3 text-sm text-muted-foreground">
          {running} of {items.length} running
        </p>
        {items.length ? (
          <Card className="overflow-x-auto">
            <CardContent className="p-0">
              <Table className="min-w-[780px]">
                <TableHeader>
                  <TableRow>
                    <TableHead>Name</TableHead>
                    <TableHead>Container image</TableHead>
                    <TableHead>Credential</TableHead>
                    <TableHead>Phase</TableHead>
                    <TableHead>Namespace</TableHead>
                    <TableHead className="text-right">Created</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((item) => (
                    <TableRow key={item.name}>
                      <TableCell>
                        <Link
                          className="font-medium hover:text-primary hover:underline"
                          href={`/sandboxes/${encodeURIComponent(item.name)}`}
                        >
                          {item.name}
                        </Link>
                      </TableCell>
                      <TableCell className="max-w-80 truncate text-muted-foreground">
                        {item.image || "-"}
                      </TableCell>
                      <TableCell className="max-w-52 truncate text-muted-foreground">
                        {formatSandboxCredential(item)}
                      </TableCell>
                      <TableCell>
                        <StatusBadge status={sandboxDisplayStatus(item)} />
                        {sandboxIsSleeping(item) && (
                          <WakeSandbox name={item.name} />
                        )}
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        {item.namespace || "-"}
                      </TableCell>
                      <TableCell className="text-right text-muted-foreground">
                        {item.createdAt
                          ? new Date(item.createdAt).toLocaleDateString()
                          : "-"}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        ) : (
          <Card>
            <CardContent>
              <Empty>
                <EmptyHeader>
                  <EmptyTitle>Create your first sandbox</EmptyTitle>
                  <EmptyDescription>
                    Choose an image to get started.
                  </EmptyDescription>
                </EmptyHeader>
                <Link className={buttonVariants()} href="/sandboxes/new">
                  <Plus data-icon="inline-start" aria-hidden="true" />
                  Create sandbox
                </Link>
              </Empty>
            </CardContent>
          </Card>
        )}
      </div>
    </ConsoleLayout>
  );
}

import { sandboxDisplayStatus } from "@/lib/sandbox-status";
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
          <Card>
            <CardContent className="overflow-x-auto p-0">
              <Table className="w-full">
                <TableHeader>
                  <TableRow>
                    <TableHead>Name</TableHead>
                    <TableHead className="hidden md:table-cell">Container image</TableHead>
                    <TableHead className="hidden lg:table-cell">Credential</TableHead>
                    <TableHead className="whitespace-nowrap">Phase</TableHead>
                    <TableHead className="hidden whitespace-nowrap text-right sm:table-cell">Created</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((item) => (
                    <TableRow key={item.name}>
                      <TableCell className="min-w-0 max-w-56 sm:max-w-none">
                        <Link
                          className="block truncate font-medium hover:text-primary hover:underline"
                          href={`/sandboxes/${encodeURIComponent(item.name)}`}
                          title={item.name}
                        >
                          {item.name}
                        </Link>
                        {item.namespace && (
                          <span
                            className="block truncate text-xs text-muted-foreground"
                            title={item.namespace}
                          >
                            {item.namespace}
                          </span>
                        )}
                        {item.createdAt && (
                          <span className="block text-xs text-muted-foreground sm:hidden">
                            {new Date(item.createdAt).toLocaleDateString()}
                          </span>
                        )}
                      </TableCell>
                      <TableCell
                        className="hidden max-w-52 truncate text-muted-foreground md:table-cell"
                        title={item.image || undefined}
                      >
                        {item.image || "-"}
                      </TableCell>
                      <TableCell
                        className="hidden max-w-36 truncate text-muted-foreground lg:table-cell"
                        title={formatSandboxCredential(item)}
                      >
                        {formatSandboxCredential(item)}
                      </TableCell>
                      <TableCell className="whitespace-nowrap">
                        <StatusBadge status={sandboxDisplayStatus(item)} />
                      </TableCell>
                      <TableCell
                        className="hidden whitespace-nowrap text-right text-muted-foreground sm:table-cell"
                        title={item.createdAt ? new Date(item.createdAt).toISOString() : undefined}
                      >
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

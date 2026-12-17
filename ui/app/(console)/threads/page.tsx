import Link from "next/link";
import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { buttonVariants } from "@/components/ui/button";
import { Table, TableHead, TableBody, TableCell, TableHeader, TableRow } from "@/components/ui/table";
import { Empty, EmptyTitle, EmptyHeader } from "@/components/ui/empty";
import { NewThread, ThreadState, type Thread } from "./thread";
export const instant = false;
export const metadata = { title: "Threads" };
export default async function Threads({
  searchParams,
}: {
  searchParams: Promise<{ agent?: string; page?: string }>;
}) {
  await connection();
  const query = await searchParams;
  const agent = typeof query.agent === "string" ? query.agent : "";
  const page = Math.max(1, Number.parseInt(query.page ?? "", 10) || 1);
  const offset = (page - 1) * 20;
  const result = await gatewayGet<{ threads: Thread[]; total: number }>(
    "threads?" + new URLSearchParams({ agentId: agent, limit: "20", offset: String(offset) }),
  );
  if (!result) redirect("/login");
  const href = (p: number) => "/threads?" + new URLSearchParams({ agent, page: String(p) });
  return (
    <ConsoleLayout>
      <div className="mx-auto grid w-full max-w-7xl gap-6">
        <header className="flex flex-wrap items-center justify-between gap-3">
          <h1 className="text-3xl font-medium tracking-tight">Threads</h1>
          {agent ? (
            <NewThread agentId={agent} />
          ) : (
            <Link href="/agents" className={buttonVariants()}>
              Choose agent
            </Link>
          )}
        </header>
        {agent && (
          <Link href="/threads" className="w-fit text-sm hover:underline">
            All threads
          </Link>
        )}
        {result.threads.length ? (
          <div className="min-w-0 border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Thread</TableHead>
                  <TableHead>Agent</TableHead>
                  <TableHead>State</TableHead>
                  <TableHead>Updated</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {result.threads.map((t) => (
                  <TableRow key={t.id}>
                    <TableCell>
                      <Link
                        className="font-medium hover:underline"
                        href={"/threads/" + encodeURIComponent(t.id)}
                      >
                        {t.title || t.id}
                      </Link>
                    </TableCell>
                    <TableCell>{t.agentName || t.agentId}</TableCell>
                    <TableCell>
                      <ThreadState thread={t} />
                    </TableCell>
                    <TableCell>{new Date(t.updatedAt).toLocaleDateString()}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        ) : (
          <Empty>
            <EmptyHeader>
              <EmptyTitle>No threads</EmptyTitle>
            </EmptyHeader>
          </Empty>
        )}
        <div className="flex justify-end gap-2">
          {page > 1 && (
            <Link className={buttonVariants({ variant: "outline" })} href={href(page - 1)}>
              Previous
            </Link>
          )}
          {offset + 20 < result.total && (
            <Link className={buttonVariants({ variant: "outline" })} href={href(page + 1)}>
              Next
            </Link>
          )}
        </div>
      </div>
    </ConsoleLayout>
  );
}

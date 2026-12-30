import Link from "next/link";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { Transcript, type ThreadData } from "../thread";
export const instant = false;
export const metadata = { title: "Thread" };
export default async function ThreadPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  await connection();
  const { id } = await params;
  const data = await gatewayGet<ThreadData>(
    "threads/" + encodeURIComponent(id),
  );
  if (!data) redirect("/login");
  let agentHarnessId: string | undefined;
  if (data.thread.agentId) {
    try {
      const agent = await gatewayGet<{ harnessId?: string }>(
        "agents/" + encodeURIComponent(data.thread.agentId),
      );
      agentHarnessId = agent?.harnessId;
    } catch {
      agentHarnessId = undefined;
    }
  }
  return (
    <ConsoleLayout
      fullWidth
      breadcrumb={
        <Breadcrumb className="min-w-0">
          <BreadcrumbList className="flex-nowrap whitespace-nowrap">
            <BreadcrumbItem className="max-sm:hidden">
              <BreadcrumbLink render={<Link href="/threads" />}>
                Threads
              </BreadcrumbLink>
            </BreadcrumbItem>
            {data.thread.agentName && (
              <>
                <BreadcrumbSeparator className="max-sm:hidden" />
                <BreadcrumbItem className="min-w-0 max-sm:hidden">
                  <BreadcrumbLink
                    className="truncate"
                    render={
                      <Link
                        href={
                          data.thread.agentId
                            ? `/threads?agent=${encodeURIComponent(data.thread.agentId)}`
                            : "/threads"
                        }
                      />
                    }
                  >
                    {data.thread.agentName}
                  </BreadcrumbLink>
                </BreadcrumbItem>
              </>
            )}
            <BreadcrumbSeparator className="max-sm:hidden" />
            <BreadcrumbItem className="min-w-0">
              <BreadcrumbPage className="truncate">
                {data.thread.title?.trim() || "Untitled thread"}
              </BreadcrumbPage>
            </BreadcrumbItem>
          </BreadcrumbList>
        </Breadcrumb>
      }
    >
      <Transcript key={id} {...data} agentHarnessId={agentHarnessId} />
    </ConsoleLayout>
  );
}

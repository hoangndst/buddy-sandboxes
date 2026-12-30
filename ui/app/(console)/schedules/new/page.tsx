import Link from "next/link";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { ScheduleForm } from "../schedule-form";

export const instant = false;
export const metadata = { title: "Create schedule" };

export default async function NewSchedulePage({
  searchParams,
}: {
  searchParams: Promise<{ agent?: string }>;
}) {
  await connection();
  const [query, session, freshIdentity] = await Promise.all([searchParams, getSession(), getConsoleIdentity()]);
  const identity = freshIdentity ?? session.identity;
  const namespace = session.activeNamespace || identity?.activeNamespace || identity?.namespace || "";
  const agentId = typeof query.agent === "string" ? query.agent : "";
  const breadcrumb = (
    <Breadcrumb>
      <BreadcrumbList>
        <BreadcrumbItem>
          <BreadcrumbLink render={<Link href="/schedules" />}>Schedules</BreadcrumbLink>
        </BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem>
          <BreadcrumbPage>Create schedule</BreadcrumbPage>
        </BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-col gap-2">
          <h1 className="text-page-title">Create schedule</h1>
          <p className="text-sm text-muted-foreground">
            Run an agent on a cron schedule. A thread can be pre-woken before the next run.
          </p>
        </header>
        <ScheduleForm key={agentId} namespace={namespace} defaultAgentId={agentId} />
      </div>
    </ConsoleLayout>
  );
}

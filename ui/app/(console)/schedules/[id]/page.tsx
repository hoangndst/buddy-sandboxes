import Link from "next/link";
import { notFound, redirect } from "next/navigation";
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
import { FolderSimple, Hash } from "@phosphor-icons/react/dist/ssr";
import { DetailMeta } from "@/components/detail-meta";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { gatewayGet } from "@/lib/gateway";
import type { Schedule } from "@/lib/schedule";
import { ScheduleHistory } from "./schedule-history";

export const instant = false;

export async function generateMetadata({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  try {
    const schedule = await gatewayGet<Schedule>(`schedules/${encodeURIComponent(id)}`);
    if (schedule?.name) return { title: schedule.name };
  } catch {
    // Let the page handle auth and error redirects.
  }
  return { title: "Schedule" };
}

export default async function ScheduleHistoryPage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const schedule = await gatewayGet<Schedule>(`schedules/${encodeURIComponent(id)}`);
  if (!schedule) redirect("/login");
  if (!schedule.id) notFound();
  const editHref = `/schedules/${encodeURIComponent(schedule.id)}/edit`;
  const breadcrumb = (
    <Breadcrumb className="min-w-0">
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        <BreadcrumbItem>
          <BreadcrumbLink render={<Link href="/schedules" />}>Schedules</BreadcrumbLink>
        </BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem className="min-w-0">
          <BreadcrumbPage className="truncate">{schedule.name}</BreadcrumbPage>
        </BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6 pb-20 xl:pb-0">
        <header className="flex flex-wrap items-end justify-between gap-4">
          <div className="flex min-w-0 flex-col gap-2">
            <h1 className="wrap-anywhere text-3xl font-medium tracking-tight">{schedule.name}</h1>
            <DetailMeta
              items={[
                { icon: Hash, label: "Schedule", value: schedule.id, valueClassName: "wrap-anywhere" },
                ...(schedule.namespace ? [{ icon: FolderSimple, label: "Namespace", value: schedule.namespace }] : []),
              ]}
            />
          </div>
          <Button variant="outline" nativeButton={false} render={<Link href={editHref} />}>
            Edit schedule
          </Button>
        </header>
        <Separator />
        <ScheduleHistory schedule={schedule} />
      </div>
    </ConsoleLayout>
  );
}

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
import { gatewayGet } from "@/lib/gateway";
import { scheduleEditKey, type Schedule } from "@/lib/schedule";
import { ScheduleForm } from "../../schedule-form";

export const instant = false;

export async function generateMetadata({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  try {
    const schedule = await gatewayGet<Schedule>(`schedules/${encodeURIComponent(id)}`);
    if (schedule?.name) return { title: `Edit ${schedule.name}` };
  } catch {
    // Let the page handle auth and error redirects.
  }
  return { title: "Edit schedule" };
}

export default async function EditSchedulePage({ params }: { params: Promise<{ id: string }> }) {
  await connection();
  const { id } = await params;
  const schedule = await gatewayGet<Schedule>(`schedules/${encodeURIComponent(id)}`);
  if (!schedule) redirect("/login");
  if (!schedule.id) notFound();
  const breadcrumb = (
    <Breadcrumb className="min-w-0">
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        <BreadcrumbItem>
          <BreadcrumbLink render={<Link href="/schedules" />}>Schedules</BreadcrumbLink>
        </BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem className="min-w-0">
          <BreadcrumbLink className="truncate" render={<Link href={`/schedules/${encodeURIComponent(schedule.id)}`} />}>
            {schedule.name}
          </BreadcrumbLink>
        </BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem>
          <BreadcrumbPage>Edit</BreadcrumbPage>
        </BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-col gap-2">
          <h1 className="wrap-anywhere text-2xl font-medium tracking-tight">Edit schedule</h1>
          <DetailMeta
            items={[
              { icon: Hash, label: "Schedule", value: schedule.id, valueClassName: "wrap-anywhere" },
              ...(schedule.namespace ? [{ icon: FolderSimple, label: "Namespace", value: schedule.namespace }] : []),
            ]}
          />
        </header>
        <ScheduleForm key={scheduleEditKey(schedule)} schedule={schedule} namespace={schedule.namespace} />
      </div>
    </ConsoleLayout>
  );
}

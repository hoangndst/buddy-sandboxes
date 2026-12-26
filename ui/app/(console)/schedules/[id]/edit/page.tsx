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
import { Separator } from "@/components/ui/separator";
import { gatewayGet } from "@/lib/gateway";
import type { Schedule } from "@/lib/schedule";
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
          <BreadcrumbPage className="truncate">{schedule.name}</BreadcrumbPage>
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
          <h1 className="wrap-anywhere text-3xl font-medium tracking-tight">Edit schedule</h1>
          <p className="wrap-anywhere font-mono text-xs text-muted-foreground">{schedule.id}</p>
        </header>
        <Separator />
        <ScheduleForm schedule={schedule} />
      </div>
    </ConsoleLayout>
  );
}

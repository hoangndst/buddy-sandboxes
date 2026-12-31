import Link from "next/link";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { requireConsoleSession } from "@/lib/console-identity";
import { TaskForm } from "./task-form";

export const metadata = { title: "Submit task" };

export default async function NewTaskPage() {
  const session = await requireConsoleSession();
  const identity = session.identity;
  const namespace = identity?.activeNamespace || session.activeNamespace || identity?.namespace;
  if (!namespace) redirect("/");
  const role = identity?.activeNamespaceRole ?? "member";
  const canManageNamespace = role === "owner" || role === "admin" || identity?.role === "admin";
  const breadcrumb = (
    <Breadcrumb>
      <BreadcrumbList>
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/tasks" />}>Tasks</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem><BreadcrumbPage>Submit task</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-col gap-2">
          <h1 className="text-2xl font-medium tracking-tight">Submit task</h1>
        </header>
        <TaskForm namespace={namespace} canManageNamespace={canManageNamespace} />
      </div>
    </ConsoleLayout>
  );
}

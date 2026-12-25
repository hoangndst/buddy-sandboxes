import Link from "next/link";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Separator } from "@/components/ui/separator";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { TaskForm } from "./task-form";

export const instant = false;

export const metadata = { title: "Submit task" };

export default async function NewTaskPage() {
  await connection();
  const [session, freshIdentity] = await Promise.all([getSession(), getConsoleIdentity()]);
  const identity = freshIdentity ?? session.identity;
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
          <h1 className="text-3xl font-medium tracking-tight">Submit task</h1>
        </header>
        <Separator />
        <TaskForm namespace={namespace} canManageNamespace={canManageNamespace} />
      </div>
    </ConsoleLayout>
  );
}

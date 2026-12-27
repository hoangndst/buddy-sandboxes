import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Separator } from "@/components/ui/separator";
import { canManageNamespace } from "@/lib/console-access";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { gatewayGet } from "@/lib/gateway";
import { SkillForm } from "../../skill-form";
import type { Skill } from "../../skill-types";

export const instant = false;

export async function generateMetadata({ params }: { params: Promise<{ name: string }> }) {
  const { name } = await params;
  return { title: `Edit ${name}` };
}

export default async function EditSkillPage({ params }: { params: Promise<{ name: string }> }) {
  await connection();
  const { name } = await params;
  const [skill, session, identity] = await Promise.all([
    gatewayGet<Skill>(`skills/${encodeURIComponent(name)}`),
    getSession(),
    getConsoleIdentity(),
  ]);
  if (!skill) redirect("/login");
  if (!skill.id) notFound();
  if (!canManageNamespace(identity ?? session.identity)) redirect(`/skills/${encodeURIComponent(skill.name)}`);
  const href = `/skills/${encodeURIComponent(skill.name)}`;
  const breadcrumb = (
    <Breadcrumb className="min-w-0">
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/skills" />}>Skills</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem className="min-w-0"><BreadcrumbLink className="truncate" render={<Link href={href} />}>{skill.name}</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem><BreadcrumbPage>Edit</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-col gap-2">
          <h1 className="wrap-anywhere text-3xl font-medium tracking-tight">Edit {skill.name}</h1>
          <p className="text-sm text-muted-foreground">Changes apply to tasks started after you save.</p>
        </header>
        <Separator />
        <SkillForm skill={skill} />
      </div>
    </ConsoleLayout>
  );
}

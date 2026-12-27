import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { StatusBadge } from "@/components/status-badge";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Separator } from "@/components/ui/separator";
import { canManageNamespace } from "@/lib/console-access";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { gatewayGet } from "@/lib/gateway";
import type { Skill } from "../skill-types";
import { SkillContentView, SkillDetailsCard, SkillHeaderActions } from "./skill-detail";

export const instant = false;

export async function generateMetadata({ params }: { params: Promise<{ name: string }> }) {
  const { name } = await params;
  return { title: name };
}

export default async function SkillDetailPage({ params }: { params: Promise<{ name: string }> }) {
  await connection();
  const { name } = await params;
  const [skill, session, identity] = await Promise.all([
    gatewayGet<Skill>(`skills/${encodeURIComponent(name)}`),
    getSession(),
    getConsoleIdentity(),
  ]);
  if (!skill) redirect("/login");
  if (!skill.id) notFound();
  const canManage = canManageNamespace(identity ?? session.identity);
  const breadcrumb = (
    <Breadcrumb className="min-w-0">
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/skills" />}>Skills</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem className="min-w-0"><BreadcrumbPage className="truncate">{skill.name}</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <article className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-wrap items-end justify-between gap-4">
          <div className="flex min-w-0 flex-col gap-2">
            <div>
              <StatusBadge status={skill.enabled ? "enabled" : "disabled"} label={skill.enabled ? "Enabled" : "Disabled"} />
            </div>
            <h1 className="wrap-anywhere font-mono text-3xl font-medium tracking-tight">{skill.name}</h1>
            {skill.description && <p className="text-sm text-muted-foreground">{skill.description}</p>}
          </div>
          <SkillHeaderActions skill={skill} canManage={canManage} />
        </header>
        <Separator />
        <div className="grid min-w-0 gap-6 xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start">
          <SkillContentView skill={skill} />
          <aside className="min-w-0 xl:sticky xl:top-4" aria-label="Skill details">
            <SkillDetailsCard skill={skill} canManage={canManage} />
          </aside>
        </div>
      </article>
    </ConsoleLayout>
  );
}

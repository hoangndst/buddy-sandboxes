import Link from "next/link";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Separator } from "@/components/ui/separator";
import { canManageNamespace } from "@/lib/console-access";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { gatewayGet } from "@/lib/gateway";
import { SkillForm } from "../skill-form";
import { starterSkills, type Skill, type SkillDraft } from "../skill-types";

export const instant = false;

export const metadata = { title: "Create skill" };

function single(value: string | string[] | undefined) {
  return Array.isArray(value) ? value[0] : value;
}

export default async function NewSkillPage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  await connection();
  const [session, identity] = await Promise.all([getSession(), getConsoleIdentity()]);
  if (!canManageNamespace(identity ?? session.identity)) redirect("/skills");
  const params = await searchParams;
  const template = single(params.template);
  const from = single(params.from);
  let initial: SkillDraft | undefined = starterSkills.find((item) => item.name === template);
  if (from) {
    const source = await gatewayGet<Skill>(`skills/${encodeURIComponent(from)}`);
    if (!source) redirect("/login");
    initial = { name: `${source.name}-copy`, description: source.description ?? "", content: source.content ?? "", enabled: source.enabled, connectorSlug: source.connectorSlug ?? "", defaultForNamespace: Boolean(source.defaultForNamespace) };
  }
  const breadcrumb = (
    <Breadcrumb>
      <BreadcrumbList>
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/skills" />}>Skills</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem><BreadcrumbPage>Create skill</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-col gap-2">
          <h1 className="text-3xl font-medium tracking-tight">{from ? "Duplicate skill" : "Create skill"}</h1>
        </header>
        <Separator />
        <SkillForm initial={initial} fromImport={single(params.source) === "import"} />
      </div>
    </ConsoleLayout>
  );
}

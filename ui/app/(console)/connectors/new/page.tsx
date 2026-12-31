import Link from "next/link";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { canManageNamespace } from "@/lib/console-access";
import { requireConsoleSession } from "@/lib/console-identity";
import { ConnectForm } from "./connect-form";

export const metadata = { title: "Create connector" };

function single(value: string | string[] | undefined) {
  return Array.isArray(value) ? value[0] : value;
}

export default async function NewConnectorPage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const [session, params] = await Promise.all([requireConsoleSession(), searchParams]);
  const identity = session.identity;
  if (!canManageNamespace(identity)) redirect("/connectors");
  const catalog = single(params.catalog);
  const namespace = session.activeNamespace || identity?.activeNamespace || identity?.namespace || "";
  const breadcrumb = (
    <Breadcrumb>
      <BreadcrumbList>
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/connectors?tab=connected" />}>Connectors</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem><BreadcrumbPage>{catalog ? "Connect" : "Create connector"}</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-col gap-2">
          <h1 className="text-2xl font-medium tracking-tight">{catalog ? "Connect app" : "Create connector"}</h1>
        </header>
        <ConnectForm key={`${namespace}:${catalog ?? ""}`} catalogSlug={catalog} />
      </div>
    </ConsoleLayout>
  );
}

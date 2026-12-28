import Link from "next/link";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Separator } from "@/components/ui/separator";
import { canManageNamespace } from "@/lib/console-access";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { ConnectForm } from "./connect-form";

export const instant = false;
export const metadata = { title: "Connect app" };

function single(value: string | string[] | undefined) {
  return Array.isArray(value) ? value[0] : value;
}

export default async function NewConnectorPage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  await connection();
  const [session, identity, params] = await Promise.all([getSession(), getConsoleIdentity(), searchParams]);
  const currentIdentity = identity ?? session.identity;
  if (!canManageNamespace(currentIdentity)) redirect("/connectors");
  const catalog = single(params.catalog);
  const namespace = session.activeNamespace || currentIdentity?.activeNamespace || currentIdentity?.namespace || "";
  const breadcrumb = (
    <Breadcrumb>
      <BreadcrumbList>
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/connectors" />}>Connectors</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem><BreadcrumbPage>{catalog ? "Connect app" : "Custom connector"}</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
        <header className="flex flex-col gap-2">
          <h1 className="text-3xl font-medium tracking-tight">{catalog ? "Connect app" : "Custom connector"}</h1>
          <p className="text-sm text-muted-foreground">{catalog ? "Set up this catalog app for your namespace." : "Connect an MCP server, HTTP API, or Git host."}</p>
        </header>
        <Separator />
        <ConnectForm key={`${namespace}:${catalog ?? ""}`} catalogSlug={catalog} />
      </div>
    </ConsoleLayout>
  );
}

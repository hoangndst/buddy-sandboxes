import Link from "next/link";
import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { canManageNamespace } from "@/lib/console-access";
import { getConsoleIdentity } from "@/lib/console-identity";
import { getSession } from "@/lib/session";
import { ConnectorDetail } from "./connector-detail";

export const instant = false;

export async function generateMetadata({ params }: { params: Promise<{ slug: string }> }) {
  const { slug } = await params;
  return { title: slug };
}

export default async function ConnectorDetailPage({ params }: { params: Promise<{ slug: string }> }) {
  await connection();
  const [{ slug }, session, identity] = await Promise.all([params, getSession(), getConsoleIdentity()]);
  const currentIdentity = identity ?? session.identity;
  const namespace = session.activeNamespace || currentIdentity?.activeNamespace || currentIdentity?.namespace || "";
  const breadcrumb = (
    <Breadcrumb className="min-w-0">
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/connectors" />}>Connectors</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem className="min-w-0"><BreadcrumbPage className="truncate">{slug}</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <ConnectorDetail key={`${namespace}:${slug}`} slug={slug} namespace={namespace} canManageNamespace={canManageNamespace(currentIdentity)} />
    </ConsoleLayout>
  );
}

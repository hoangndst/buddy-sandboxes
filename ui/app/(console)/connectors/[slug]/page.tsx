import Link from "next/link";
import { ConsoleLayout } from "@/app/console-layout";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { canManageNamespace } from "@/lib/console-access";
import { requireConsoleSession } from "@/lib/console-identity";
import { ConnectorDetail } from "./connector-detail";

export async function generateMetadata({ params }: { params: Promise<{ slug: string }> }) {
  const { slug } = await params;
  return { title: slug };
}

export default async function ConnectorDetailPage({ params }: { params: Promise<{ slug: string }> }) {
  const [{ slug }, session] = await Promise.all([params, requireConsoleSession()]);
  const identity = session.identity;
  const namespace = session.activeNamespace || identity?.activeNamespace || identity?.namespace || "";
  const breadcrumb = (
    <Breadcrumb className="min-w-0">
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        <BreadcrumbItem><BreadcrumbLink render={<Link href="/connectors?tab=connected" />}>Connectors</BreadcrumbLink></BreadcrumbItem>
        <BreadcrumbSeparator />
        <BreadcrumbItem className="min-w-0"><BreadcrumbPage className="truncate">{slug}</BreadcrumbPage></BreadcrumbItem>
      </BreadcrumbList>
    </Breadcrumb>
  );
  return (
    <ConsoleLayout breadcrumb={breadcrumb}>
      <ConnectorDetail key={`${namespace}:${slug}`} slug={slug} namespace={namespace} canManageNamespace={canManageNamespace(identity)} />
    </ConsoleLayout>
  );
}

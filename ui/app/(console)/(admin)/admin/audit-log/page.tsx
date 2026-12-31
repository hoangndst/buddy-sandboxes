import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { AuditLog } from "@/app/(console)/namespace/audit-log/audit-log";
import { adminNamespaces } from "../namespace-options";
import { FolderSimpleIcon } from "@phosphor-icons/react/dist/ssr";
import { LoadError } from "@/components/load-error";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";

export const instant = false;

export const metadata = { title: "Administration audit log" };

export default async function AdminAuditPage({
  searchParams,
}: {
  searchParams: Promise<{ namespace?: string | string[] }>;
}) {
  await connection();
  const { active, options, unavailable } = await adminNamespaces();
  const { namespace: query } = await searchParams;
  const requested = typeof query === "string" ? query.trim() : "";
  if (requested && !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(requested)) redirect("/admin/audit-log");
  if (requested && !options.some((item) => item.value === requested))
    options.push({ value: requested, label: requested });
  const namespace = requested || active || options[0]?.value;

  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
        <h1 className="text-2xl font-medium tracking-tight">Administration audit log</h1>
        {unavailable && <LoadError title="Could not load namespaces" refreshOnRetry />}
        {namespace ? (
          <AuditLog key={namespace} namespace={namespace} namespaces={options} />
        ) : (
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon"><FolderSimpleIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>No namespaces available</EmptyTitle>
            </EmptyHeader>
          </Empty>
        )}
      </div>
    </ConsoleLayout>
  );
}

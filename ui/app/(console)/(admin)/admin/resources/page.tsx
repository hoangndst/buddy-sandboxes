import { LoadError } from "@/components/load-error";
import { connection } from "next/server";
import { adminResourceTabs, readQueryValue } from "@/lib/query-state";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { adminNamespaces } from "../namespace-options";
import { Resources, type Sandbox } from "./resources";

export const instant = false;
export const metadata = { title: "Platform resources" };

export default async function ResourcesPage({
  searchParams,
}: {
  searchParams: Promise<{
    tab?: string;
    namespace?: string;
    user?: string;
    limit?: string;
  }>;
}) {
  await connection();
  const { active, options, sandboxUsers, unavailable } =
    await adminNamespaces();
  const query = await searchParams;
  const tab =
    readQueryValue(typeof query.tab === "string" ? query.tab : null, adminResourceTabs, "sandboxes");
  const requested = query.namespace?.trim() ?? "";
  if (requested && !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(requested)) {
    const { redirect } = await import("next/navigation");
    redirect("/admin/resources");
  }
  if (requested && !options.some((item) => item.value === requested)) {
    options.push({ value: requested, label: requested });
  }
  const choices =
    tab === "sandboxes"
      ? options.filter(
          (item) => sandboxUsers.has(item.value) || item.value === active,
        )
      : options;
  const namespace =
    choices.find((item) => item.value === requested)?.value ||
    (tab === "sandboxes" ? active || choices[0]?.value : "") ||
    "";
  const user = sandboxUsers.get(namespace);
  const path =
    namespace === active
      ? "sandboxes"
      : user
        ? `admin/users/${encodeURIComponent(user)}/sandboxes`
        : null;
  const sandboxes =
    tab === "sandboxes" && path
      ? await gatewayGet<{ items?: Sandbox[] }>(path)
          .then((data) => (data ? (data.items ?? []) : null))
          .catch(() => null)
      : null;

  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
        <h1 className="text-2xl font-medium tracking-tight">
          Platform resources
        </h1>
        {unavailable && (
          <LoadError title="Could not load namespaces from user accounts" refreshOnRetry />
        )}
        <Resources
          tab={tab}
          namespace={namespace}
          choices={choices}
          sandboxes={sandboxes}
          userFilter={typeof query.user === "string" ? query.user : ""}
          limit={String(Math.min(99, Math.max(1, Number(query.limit) || 25)))}
        />
      </div>
    </ConsoleLayout>
  );
}

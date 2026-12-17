import { connection } from "next/server";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { adminNamespaces } from "../namespace-options";
import { Resources, type Sandbox } from "./resources";

export const instant = false;
export const metadata = { title: "Platform resources" };

export default async function ResourcesPage({
  searchParams,
}: {
  searchParams: Promise<{ tab?: string; namespace?: string | string[] }>;
}) {
  await connection();
  const { active, options, unavailable } = await adminNamespaces();
  const query = await searchParams;
  const tab = query.tab === "agents" || query.tab === "tasks" ? query.tab : "sandboxes";
  const requested = typeof query.namespace === "string" ? query.namespace.trim() : "";
  const namespace = requested || (tab === "sandboxes" ? active || options[0]?.value : "") || "";
  const path = namespace ? `admin/sandboxes?namespace=${encodeURIComponent(namespace)}` : null;
  const sandboxes =
    tab === "sandboxes" && path
      ? await gatewayGet<{ items?: Sandbox[] }>(path)
          .then((data) => (data ? (data.items ?? []) : null))
          .catch(() => null)
      : null;

  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
        <h1 className="text-3xl font-medium tracking-tight">Platform resources</h1>
        {unavailable ? <p role="status">Could not load namespaces.</p> :
          requested && !options.some(item => item.value === requested) ? <p role="status">Namespace unavailable.</p> :
        <Resources tab={tab} namespace={namespace} choices={options} sandboxes={sandboxes} />}
      </div>
    </ConsoleLayout>
  );
}

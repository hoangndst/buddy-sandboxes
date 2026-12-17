import { redirect } from "next/navigation";
import { getConsoleIdentity } from "@/lib/console-identity";
import { gatewayGet } from "@/lib/gateway";

export async function adminNamespaces() {
  const identity = await getConsoleIdentity();
  if (identity?.role !== "admin") redirect("/");

  const registry = await gatewayGet<{ items: string[] }>("admin/namespaces").catch(() => null);
  const labels = new Map(identity.namespaces?.map(item => [item.name, item.displayName]));
  const active = identity.activeNamespace || identity.namespace;
  const options = (registry?.items ?? []).map(value => ({ value, label: labels.get(value) || value }))
    .sort((a, b) => a.label.localeCompare(b.label));
  return { active: options.find(item => item.value === active)?.value, options, unavailable: !registry };
}

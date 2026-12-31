import { redirect } from "next/navigation";
import { getConsoleIdentity, requireConsoleSession } from "@/lib/console-identity";
import { gatewayGet } from "@/lib/gateway";

export async function adminNamespaces() {
  const session = await requireConsoleSession();
  if (session.identity?.role !== "admin") redirect("/");
  const identity = await getConsoleIdentity() ?? session.identity;
  if (identity?.role !== "admin") redirect("/");
  const users = await gatewayGet<{
    items?: { id: string; namespace?: string }[];
  }>("admin/users").catch(() => null);
  const names = new Map<string, string>();
  const sandboxUsers = new Map<string, string>();
  for (const user of users?.items ?? []) {
    if (!user.namespace) continue;
    names.set(user.namespace, user.namespace);
    if (user.id) sandboxUsers.set(user.namespace, user.id);
  }
  for (const item of identity.namespaces ?? [])
    names.set(item.name, item.displayName || item.name);
  const active = identity.activeNamespace || identity.namespace;
  if (active && !names.has(active)) names.set(active, active);
  const options = Array.from(names, ([value, label]) => ({
    value,
    label,
  })).sort((a, b) => a.label.localeCompare(b.label));
  return { active, options, sandboxUsers, unavailable: !users };
}

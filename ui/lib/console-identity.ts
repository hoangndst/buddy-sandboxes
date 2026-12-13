import { cache } from "react";
import { gatewayGet } from "@/lib/gateway";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { getSession, type UserIdentity } from "@/lib/session";

export const requireConsoleSession = cache(async () => {
  await connection();
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt || session.expiresAt <= Date.now()) redirect("/login");
  return session;
});

// Share one fresh identity per render. Membership lists can exceed the session cookie limit.
export const getConsoleIdentity = cache(async () => {
  try {
    const identity = await gatewayGet<UserIdentity>("auth/whoami");
    if (!identity) return null;
    const namespaces = await gatewayGet<{ items?: UserIdentity["namespaces"] }>("namespaces");
    return namespaces ? { ...identity, namespaces: namespaces.items ?? [] } : identity;
  } catch {
    // A temporarily unavailable identity endpoint should not block resource pages.
    return null;
  }
});

export function namespaceDisplayName(identity: UserIdentity | undefined, namespace: string) {
  return identity?.activeNamespaceDisplayName?.trim() ||
    identity?.namespaces?.find((item) => item.name === namespace)?.displayName?.trim() || "";
}

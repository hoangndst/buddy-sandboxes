import { cache } from "react";
import { GatewayError, gatewayGet } from "@/lib/gateway";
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
    let identity: UserIdentity | null;
    let fallbackNamespace = false;
    try {
      identity = await gatewayGet<UserIdentity>("auth/whoami");
    } catch (error) {
      if (!(error instanceof GatewayError && error.status === 403)) throw error;
      fallbackNamespace = true;
      identity = await gatewayGet<UserIdentity>("auth/whoami", { namespace: null });
    }
    if (!identity) return null;
    // whoami carries the same membership list as /namespaces. Ask only when it is absent.
    if (identity.namespaces?.length) return identity;
    const namespaces = await gatewayGet<{ items?: UserIdentity["namespaces"] }>(
      "namespaces",
      fallbackNamespace ? { namespace: null } : undefined,
    );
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

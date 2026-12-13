import { cache } from "react";
import { gatewayGet } from "@/lib/gateway";
import type { UserIdentity } from "@/lib/session";

// Share one fresh identity per render. Membership lists can exceed the session cookie limit.
export const getConsoleIdentity = cache(async () => {
  try {
    return await gatewayGet<UserIdentity>("auth/whoami");
  } catch {
    // A temporarily unavailable identity endpoint should not block resource pages.
    return null;
  }
});

export function namespaceDisplayName(identity: UserIdentity | undefined, namespace: string) {
  return identity?.activeNamespaceDisplayName?.trim() ||
    identity?.namespaces?.find((item) => item.name === namespace)?.displayName?.trim() || "";
}

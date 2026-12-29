import type { UserIdentity } from "@/lib/session";

export function canManageNamespace(identity: UserIdentity | null | undefined) {
  const role = identity?.activeNamespaceRole ?? "member";
  return identity?.role === "admin" || role === "owner" || role === "admin";
}

export function isPlatformAdmin(identity: UserIdentity | null | undefined) {
  return identity?.role === "admin";
}

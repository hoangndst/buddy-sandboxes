import "server-only";
import { notFound } from "next/navigation";
import { getSession, buddyApiUrl } from "@/lib/session";
import { gatewayFetch } from "@/lib/gateway-fetch";

export class GatewayError extends Error {
  readonly status: number;

  constructor(status: number) {
    super(`Buddy API returned ${status}`);
    this.status = status;
  }
}

export async function gatewayGet<T>(path: string, options?: { namespace?: string | null }): Promise<T | null> {
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt || session.expiresAt < Date.now()) return null;
  const activeNamespace = options?.namespace === undefined
    ? (session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace)
    : options.namespace;
  const response = await gatewayFetch(buddyApiUrl(`/api/v1/${path}`), { headers: { Authorization: `Bearer ${session.buddyToken}`, Accept: "application/json", ...(activeNamespace && !path.startsWith("admin/") ? { "X-Buddy-Namespace": activeNamespace } : {}) }, cache: "no-store" });
  if (response.status === 401) return null;
  if (response.status === 404) notFound();
  if (!response.ok) throw new GatewayError(response.status);
  return response.json();
}

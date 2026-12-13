import "server-only";
import { notFound } from "next/navigation";
import { getSession, buddyApiUrl } from "@/lib/session";
import { queuedGatewayRequest } from "@/lib/gateway-request-queue";

export async function gatewayGet<T>(path: string): Promise<T | null> {
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt || session.expiresAt < Date.now()) return null;
  const activeNamespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace;
  const response = await queuedGatewayRequest(session.identity?.id || session.buddyToken, () => fetch(buddyApiUrl(`/api/v1/${path}`), { headers: { Authorization: `Bearer ${session.buddyToken}`, Accept: "application/json", ...(activeNamespace ? { "X-Buddy-Namespace": activeNamespace } : {}) }, cache: "no-store" }));
  if (response.status === 401) return null;
  if (response.status === 404) notFound();
  if (!response.ok) throw new Error(`Buddy API returned ${response.status}`);
  return response.json();
}

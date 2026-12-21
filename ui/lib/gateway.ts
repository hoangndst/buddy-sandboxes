import "server-only";
import { cache } from "react";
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

const cachedGatewayGet = cache(async (path: string, namespaceKey: string) => {
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt || session.expiresAt < Date.now()) return null;
  const activeNamespace = namespaceKey === "__default__"
    ? (session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace)
    : namespaceKey === "__none__"
      ? null
      : namespaceKey;
  const response = await gatewayFetch(buddyApiUrl(`/api/v1/${path}`), {
    headers: {
      Authorization: `Bearer ${session.buddyToken}`,
      Accept: "application/json",
      ...(activeNamespace && !path.startsWith("admin/") ? { "X-Buddy-Namespace": activeNamespace } : {}),
    },
    cache: "no-store",
  });
  if (response.status === 401) return null;
  if (response.status === 404) notFound();
  if (!response.ok) throw new GatewayError(response.status);
  return response.json() as Promise<unknown>;
});

export async function gatewayGet<T>(path: string, options?: { namespace?: string | null }): Promise<T | null> {
  const namespaceKey = options?.namespace === undefined
    ? "__default__"
    : options.namespace === null
      ? "__none__"
      : options.namespace;
  return cachedGatewayGet(path, namespaceKey) as Promise<T | null>;
}

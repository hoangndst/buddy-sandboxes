import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";

export async function connectorGet<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await gatewayClientFetch(`/api/gateway/${path}`, { cache: "no-store", signal });
  if (!response.ok) throw new Error(await readGatewayError(response));
  return (await response.json()) as T;
}

export async function connectorSend<T>(path: string, method: string, body?: object): Promise<T | undefined> {
  const response = await fetch(`/api/gateway/${path}`, {
    method,
    headers: body ? { "content-type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  if (response.status === 204) return undefined;
  if (!response.ok) {
    const message = await readGatewayError(response);
    const error = new Error(message) as Error & { status?: number };
    error.status = response.status;
    throw error;
  }
  if (response.status === 201 || response.headers.get("content-type")?.includes("application/json")) {
    return (await response.json()) as T;
  }
  return undefined;
}

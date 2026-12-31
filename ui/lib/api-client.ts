import { forgetPendingGets, gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";

export type ApiRequestError = Error & { status?: number };

function requestError(message: string, status: number): ApiRequestError {
  const error = new Error(message) as ApiRequestError;
  error.status = status;
  return error;
}

export function errorMessage(cause: unknown) {
  return cause instanceof Error ? cause.message : String(cause);
}

export function errorStatus(cause: unknown) {
  return cause && typeof cause === "object" && "status" in cause ? Number((cause as ApiRequestError).status) : 0;
}

export async function apiGet<T>(path: string, signal?: AbortSignal): Promise<T> {
  // Share one request between callers. A caller that aborts stops waiting without cancelling the others.
  signal?.throwIfAborted();
  const request = gatewayClientFetch(`/api/gateway/${path}`, { cache: "no-store" });
  const response = signal
    ? await new Promise<Response>((resolve, reject) => {
        const abort = () => reject(signal.reason);
        signal.addEventListener("abort", abort, { once: true });
        request.then(resolve, reject).finally(() => signal.removeEventListener("abort", abort));
      })
    : await request;
  if (!response.ok) throw requestError(await readGatewayError(response), response.status);
  return (await response.json()) as T;
}

export async function apiSend<T>(path: string, method: string, body?: object): Promise<T | undefined> {
  const response = await fetch(`/api/gateway/${path}`, {
    method,
    headers: body ? { "content-type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  forgetPendingGets();
  if (response.status === 204) return undefined;
  if (!response.ok) throw requestError(await readGatewayError(response), response.status);
  if (response.status === 201 || response.headers.get("content-type")?.includes("application/json")) {
    return (await response.json()) as T;
  }
  return undefined;
}

import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { connectorHref, type StartOAuthRequest, type StartOAuthResponse } from "@/lib/connector-types";

export type ConnectorRequestError = Error & { status?: number };

function requestError(message: string, status: number): ConnectorRequestError {
  const error = new Error(message) as ConnectorRequestError;
  error.status = status;
  return error;
}

export function errorMessage(cause: unknown) {
  return cause instanceof Error ? cause.message : String(cause);
}

export function errorStatus(cause: unknown) {
  return cause && typeof cause === "object" && "status" in cause ? Number((cause as ConnectorRequestError).status) : 0;
}

export async function connectorGet<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await gatewayClientFetch(`/api/gateway/${path}`, { cache: "no-store", signal });
  if (!response.ok) throw requestError(await readGatewayError(response), response.status);
  return (await response.json()) as T;
}

export async function connectorSend<T>(path: string, method: string, body?: object): Promise<T | undefined> {
  const response = await fetch(`/api/gateway/${path}`, {
    method,
    headers: body ? { "content-type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  if (response.status === 204) return undefined;
  if (!response.ok) throw requestError(await readGatewayError(response), response.status);
  if (response.status === 201 || response.headers.get("content-type")?.includes("application/json")) {
    return (await response.json()) as T;
  }
  return undefined;
}

export function oauthUnavailable(cause: unknown) {
  const status = errorStatus(cause);
  const message = errorMessage(cause);
  return status === 405 || (status === 404 && /route not found|^404 page not found/i.test(message)) || (status === 503 && /OAuth (callback URL is not configured|store unavailable)/.test(message)) || /invalid authType "oauth2"/.test(message);
}

export function oauthErrorMessage(cause: unknown) {
  if (oauthUnavailable(cause)) return "OAuth 2.1 is not available on this gateway.";
  return errorMessage(cause);
}

export function needsOAuthClient(cause: unknown) {
  return errorStatus(cause) === 400 && errorMessage(cause).includes("clientId is required");
}

export async function startOAuth(slug: string, options: Omit<StartOAuthRequest, "returnTo"> = {}) {
  const body: StartOAuthRequest = { returnTo: connectorHref(slug) };
  if (options.clientId?.trim()) body.clientId = options.clientId.trim();
  if (options.clientSecret) body.clientSecret = options.clientSecret;
  if (options.scope?.trim()) body.scope = options.scope.trim();
  const result = await connectorSend<StartOAuthResponse>(`connectors/${encodeURIComponent(slug)}/oauth/start`, "POST", body);
  const target = result?.authorizationUrl ? new URL(result.authorizationUrl) : undefined;
  if (!target || target.protocol !== "https:") throw new Error("The gateway returned an invalid authorization URL.");
  window.location.assign(target.toString());
}

export async function disconnectOAuth(credentialId: string) {
  await connectorSend<{ status: string }>(`connector-credentials/${encodeURIComponent(credentialId)}/oauth/disconnect`, "POST");
}

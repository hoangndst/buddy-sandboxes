import { apiSend, errorMessage, errorStatus } from "@/lib/api-client";
import { oauthStartBody, type StartOAuthRequest, type StartOAuthResponse } from "@/lib/connector-types";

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
  const body = oauthStartBody(slug, options);
  const result = await apiSend<StartOAuthResponse>(`connectors/${encodeURIComponent(slug)}/oauth/start`, "POST", body);
  let target: URL | undefined;
  try {
    target = result?.authorizationUrl ? new URL(result.authorizationUrl) : undefined;
  } catch {
    target = undefined;
  }
  const localHttp = target?.protocol === "http:" && (target.hostname === "localhost" || target.hostname === "127.0.0.1");
  if (!target || (target.protocol !== "https:" && !localHttp)) throw new Error("The gateway returned an invalid authorization URL.");
  window.location.assign(target.toString());
}

export async function disconnectOAuth(credentialId: string) {
  await apiSend<{ status: string }>(`connector-credentials/${encodeURIComponent(credentialId)}/oauth/disconnect`, "POST");
}

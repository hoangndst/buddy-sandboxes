import { getSession } from "@/lib/session";
import { hasSameOrigin } from "@/lib/request-origin";

export async function POST(request: Request) {
  if (!hasSameOrigin(request)) return Response.json({ error: "Invalid request origin" }, { status: 403 });
  if (Number(request.headers.get("content-length") || 0) > 8192) return Response.json({ error: "Request is too large" }, { status: 413 });
  if (!request.body) return Response.json({ error: "Enter a valid Buddy token" }, { status: 400 });
  const reader = request.body.getReader();
  const chunks: Uint8Array[] = [];
  let bodyLength = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    bodyLength += value.byteLength;
    if (bodyLength > 8192) {
      await reader.cancel();
      return Response.json({ error: "Request is too large" }, { status: 413 });
    }
    chunks.push(value);
  }
  const bytes = new Uint8Array(bodyLength);
  let offset = 0;
  for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.byteLength; }
  let body: { token?: unknown } | null;
  try { body = JSON.parse(new TextDecoder().decode(bytes)); } catch { body = null; }
  const token = typeof body?.token === "string" ? body.token.trim() : "";
  if (!token || token.length > 8192) return Response.json({ error: "Enter a valid Buddy token" }, { status: 400 });

  const api = process.env.BUDDY_API_URL;
  if (!api) return Response.json({ error: "BUDDY_API_URL is not configured" }, { status: 503 });
  let response: Response;
  try {
    response = await fetch(new URL("/api/v1/auth/sessions", api), { method: "POST", headers: { Authorization: `Bearer ${token}`, Accept: "application/json" }, cache: "no-store", signal: AbortSignal.timeout(10000) });
  } catch {
    return Response.json({ error: "Buddy API is unavailable" }, { status: 502 });
  }
  if (!response.ok) return Response.json({ error: response.status === 401 ? "Token was rejected" : response.status === 403 ? "Use an API token to sign in" : "Could not create a browser session" }, { status: response.status === 401 || response.status === 403 ? response.status : 502 });

  const issued = await response.json();
  const buddyToken = typeof issued.token === "string" ? issued.token : "";
  const expiresAt = Date.parse(issued.absoluteExpiresAt);
  if (!buddyToken || !Number.isFinite(expiresAt)) return Response.json({ error: "Buddy API returned an invalid session" }, { status: 502 });
  const revokeIssuedSession = () => fetch(new URL("/api/v1/auth/sessions/current", api), { method: "DELETE", headers: { Authorization: `Bearer ${buddyToken}` }, cache: "no-store", signal: AbortSignal.timeout(3000) }).catch(() => undefined);
  let identityResponse: Response;
  try {
    identityResponse = await fetch(new URL("/api/v1/auth/whoami", api), { headers: { Authorization: `Bearer ${buddyToken}`, Accept: "application/json" }, cache: "no-store", signal: AbortSignal.timeout(10000) });
  } catch {
    await revokeIssuedSession();
    return Response.json({ error: "Buddy API is unavailable" }, { status: 502 });
  }
  if (!identityResponse.ok) {
    await revokeIssuedSession();
    return Response.json({ error: "Could not verify the new session" }, { status: 502 });
  }
  const identity = await identityResponse.json().catch(() => null) as { id?: string; user?: string; email?: string; namespace?: string; activeNamespace?: string; activeNamespaceRole?: string; role?: string; roles?: string[]; authMode?: string; externalIdentities?: Array<{ provider: string; login?: string }> } | null;
  if (!identity || typeof identity.user !== "string" || typeof identity.email !== "string") {
    await revokeIssuedSession();
    return Response.json({ error: "Buddy API returned an invalid identity" }, { status: 502 });
  }
  try {
    const session = await getSession();
    session.buddyToken = buddyToken;
    session.identity = {
      id: identity.id,
      user: identity.user || identity.email,
      username: identity.user || identity.email,
      email: identity.email,
      namespace: identity.namespace,
      activeNamespace: identity.activeNamespace || identity.namespace,
      activeNamespaceRole: identity.activeNamespaceRole,
      role: identity.role,
      roles: identity.roles,
      authMode: identity.authMode,
      externalIdentities: identity.externalIdentities,
    };
    session.activeNamespace = identity.activeNamespace || identity.namespace;
    session.expiresAt = expiresAt;
    await session.save();
    return Response.json({ identity: session.identity });
  } catch {
    await revokeIssuedSession();
    return Response.json({ error: "Could not save the browser session" }, { status: 500 });
  }
}

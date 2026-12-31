import { parseGatewayErrorText } from "@/lib/gateway-error";
import { buddyApiUrl, getSession, type UserIdentity } from "@/lib/session";
import { hasSameOrigin } from "@/lib/request-origin";

export async function POST(request: Request) {
  if (!hasSameOrigin(request)) return Response.json({ error: "Invalid request origin" }, { status: 403 });
  const body = await request.json().catch(() => null) as { namespace?: unknown } | null;
  const namespace = typeof body?.namespace === "string" ? body.namespace.trim() : "";
  if (!namespace || namespace.length > 253 || /[\u0000-\u001f\u007f]/.test(namespace)) {
    return Response.json({ error: "Choose a valid namespace" }, { status: 400 });
  }

  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt || session.expiresAt < Date.now()) {
    session.destroy();
    return Response.json({ error: "Sign in again" }, { status: 401 });
  }

  let response: Response;
  try {
    response = await fetch(buddyApiUrl("/api/v1/auth/whoami"), {
      headers: { authorization: `Bearer ${session.buddyToken}`, accept: "application/json", "X-Buddy-Namespace": namespace },
      cache: "no-store",
      signal: AbortSignal.timeout(10000),
    });
  } catch {
    return Response.json({ error: "Buddy API is unavailable" }, { status: 502 });
  }
  const payload = await response.text();
  if (!response.ok) return Response.json({ error: parseGatewayErrorText(payload, response.status, response.headers.get("content-type")) || "Could not switch namespace" }, { status: response.status, headers: { "cache-control": "no-store" } });

  let identity: UserIdentity;
  try { identity = JSON.parse(payload) as UserIdentity; }
  catch { return Response.json({ error: "Buddy API returned an invalid identity" }, { status: 502 }); }
  if (typeof identity.user !== "string" || typeof identity.email !== "string" || identity.activeNamespace !== namespace || !identity.activeNamespaceRole) {
    return Response.json({ error: "Buddy API did not confirm namespace access" }, { status: 502 });
  }
  session.activeNamespace = identity.activeNamespace;
  session.identity = {
    ...session.identity,
    id: identity.id,
    user: identity.user || identity.email,
    username: identity.user || identity.email,
    email: identity.email,
    namespace: identity.namespace,
    activeNamespace: identity.activeNamespace,
    activeNamespaceDisplayName: identity.activeNamespaceDisplayName,
    activeNamespaceRole: identity.activeNamespaceRole,
    role: identity.role,
    roles: identity.roles,
    authMode: identity.authMode,
    externalIdentities: identity.externalIdentities,
  };
  await session.save();
  return Response.json({ activeNamespace: identity.activeNamespace, activeNamespaceRole: identity.activeNamespaceRole }, { headers: { "cache-control": "no-store" } });
}

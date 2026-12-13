import { buddyApiUrl, getSession } from "@/lib/session";
import { hasSameOrigin } from "@/lib/request-origin";

export async function POST(request: Request) {
  if (!hasSameOrigin(request)) return Response.json({ error: "Invalid request origin" }, { status: 403 });
  const body = await request.json().catch(() => null) as { token?: unknown } | null;
  const token = typeof body?.token === "string" ? body.token : "";
  if (!token || token.length > 512) return Response.json({ error: "Invitation token is required" }, { status: 400 });

  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt || session.expiresAt < Date.now()) {
    session.destroy();
    return Response.json({ error: "Sign in again" }, { status: 401 });
  }
  let accepted: Response;
  try {
    accepted = await fetch(buddyApiUrl("/api/v1/invitations/accept"), {
      method: "POST",
      headers: { authorization: `Bearer ${session.buddyToken}`, accept: "application/json", "content-type": "application/json", ...(session.activeNamespace ? { "X-Buddy-Namespace": session.activeNamespace } : {}) },
      body: JSON.stringify({ token }), cache: "no-store", signal: AbortSignal.timeout(10000),
    });
  } catch {
    return Response.json({ error: "Buddy API is unavailable" }, { status: 502 });
  }
  if (!accepted.ok) {
    const message = await accepted.text();
    return new Response(message || "Could not accept invitation", { status: accepted.status, headers: { "content-type": accepted.headers.get("content-type") ?? "text/plain", "cache-control": "no-store" } });
  }
  const membership = await accepted.json().catch(() => null) as { namespace?: string } | null;
  if (!membership?.namespace) return Response.json({ error: "Buddy API returned an invalid membership" }, { status: 502 });

  let identityResponse: Response;
  try {
    identityResponse = await fetch(buddyApiUrl("/api/v1/auth/whoami"), {
      headers: { authorization: `Bearer ${session.buddyToken}`, accept: "application/json", "X-Buddy-Namespace": membership.namespace },
      cache: "no-store", signal: AbortSignal.timeout(10000),
    });
  } catch {
    return Response.json({ namespace: membership.namespace, switched: false }, { headers: { "cache-control": "no-store" } });
  }
  const identity = await identityResponse.json().catch(() => null) as { activeNamespace?: string; activeNamespaceRole?: string; id?: string; user?: string; email?: string; namespace?: string; role?: string; roles?: string[]; authMode?: string; externalIdentities?: Array<{ provider: string; login?: string }> } | null;
  if (!identityResponse.ok || typeof identity?.user !== "string" || typeof identity.email !== "string" || identity.activeNamespace !== membership.namespace || !identity.activeNamespaceRole) {
    return Response.json({ namespace: membership.namespace, switched: false }, { headers: { "cache-control": "no-store" } });
  }
  session.activeNamespace = identity.activeNamespace;
  session.identity = { ...session.identity, ...identity, user: identity.user, email: identity.email, username: identity.user || identity.email };
  await session.save();
  return Response.json({ namespace: membership.namespace, switched: true }, { headers: { "cache-control": "no-store" } });
}

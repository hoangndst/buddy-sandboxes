import { randomBytes, createHash } from "node:crypto";
import { getSession, buddyApiUrl } from "@/lib/session";
import { getOAuthFlow, safeReturnTo } from "@/lib/auth-flow";
import { hasSameOrigin, requestOrigin } from "@/lib/request-origin";

export async function POST(request: Request) {
  if (!hasSameOrigin(request)) return Response.json({ error: "Invalid request origin" }, { status: 403 });
  if (Number(request.headers.get("content-length") || 0) > 2048) return Response.json({ error: "Request is too large" }, { status: 413 });
  const body = await request.json().catch(() => null) as { intent?: unknown; returnTo?: unknown } | null;
  const intent = body?.intent === "link" ? "link" : body?.intent === "login" ? "login" : null;
  if (!intent) return Response.json({ error: "Invalid GitHub sign-in request" }, { status: 400 });

  const flow = await getOAuthFlow();
  const returnTo = safeReturnTo(body?.returnTo);
  if (intent === "link") {
    const session = await getSession();
    if (!session.buddyToken || !session.expiresAt || session.expiresAt < Date.now()) return Response.json({ error: "Sign in to link GitHub" }, { status: 401 });
  }
  const state = randomBytes(32).toString("base64url");
  const verifier = randomBytes(32).toString("base64url");
  const handoffChallenge = createHash("sha256").update(verifier).digest("base64url");
  flow.state = state;
  flow.verifier = verifier;
  flow.intent = intent;
  flow.returnTo = returnTo;
  await flow.save();

  const session = intent === "link" ? await getSession() : null;
  let response: Response;
  try {
    response = await fetch(buddyApiUrl("/api/v1/auth/github/transactions"), {
      method: "POST",
      headers: { "content-type": "application/json", accept: "application/json", ...(session?.buddyToken ? { authorization: `Bearer ${session.buddyToken}` } : {}) },
      body: JSON.stringify({ intent, state, handoffChallenge, uiCallback: `${requestOrigin(request)}/auth/github/callback` }),
      cache: "no-store", signal: AbortSignal.timeout(10000),
    });
  } catch {
    flow.destroy(); await flow.save();
    return Response.json({ error: "Buddy API is unavailable" }, { status: 502 });
  }
  const result = await response.json().catch(() => null) as { authorizationUrl?: unknown } | null;
  if (!response.ok || typeof result?.authorizationUrl !== "string") {
    flow.destroy(); await flow.save();
    return Response.json({ error: response.status === 429 ? "Too many GitHub sign-in attempts. Try again shortly." : "Could not start GitHub sign-in" }, { status: response.status >= 400 && response.status < 500 ? response.status : 502 });
  }
  let authorizationUrl: URL;
  try { authorizationUrl = new URL(result.authorizationUrl); }
  catch { flow.destroy(); await flow.save(); return Response.json({ error: "Buddy API returned an invalid authorization URL" }, { status: 502 }); }
  if (authorizationUrl.origin !== "https://github.com" || authorizationUrl.pathname !== "/login/oauth/authorize") {
    flow.destroy(); await flow.save();
    return Response.json({ error: "Buddy API returned an invalid authorization URL" }, { status: 502 });
  }
  return Response.json({ authorizationUrl: authorizationUrl.toString() }, { headers: { "cache-control": "no-store" } });
}

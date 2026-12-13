import "server-only";
import { timingSafeEqual } from "node:crypto";
import { cookies } from "next/headers";
import { getIronSession, type IronSession, type SessionOptions } from "iron-session";
import { buddyApiUrl, getSession, type UserIdentity } from "@/lib/session";

type OAuthFlow = { state?: string; verifier?: string; intent?: "login" | "link"; returnTo?: string };
type LoginAttempt = { attemptId?: string; attemptToken?: string; returnTo?: string };

function logSessionDiagnostic(stage: string, details: Record<string, unknown>) {
  if (process.env.NODE_ENV !== "production") console.warn(`[auth] session setup failed at ${stage}`, details);
}

function options(cookieName: string): SessionOptions {
  const password = process.env.SESSION_PASSWORD;
  if (!password || password.length < 32) throw new Error("SESSION_PASSWORD must be at least 32 characters");
  return {
    password,
    cookieName: process.env.NODE_ENV === "production" ? `__Host-${cookieName}` : cookieName,
    ttl: 10 * 60,
    cookieOptions: { httpOnly: true, secure: process.env.NODE_ENV === "production", sameSite: "lax", path: "/", maxAge: 10 * 60 },
  };
}

export async function getOAuthFlow(): Promise<IronSession<OAuthFlow>> {
  return getIronSession<OAuthFlow>(await cookies(), options("buddy_oauth_flow"));
}

export async function getLoginAttempt(): Promise<IronSession<LoginAttempt>> {
  return getIronSession<LoginAttempt>(await cookies(), options("buddy_login_attempt"));
}

export function safeReturnTo(value: unknown, fallback = "/"): string {
  if (typeof value !== "string" || !value.startsWith("/") || value.startsWith("//") || value.includes("\\") || /[\u0000-\u001f\u007f]/.test(value)) return fallback;
  try {
    const parsed = new URL(value, "https://buddy.invalid");
    return parsed.origin === "https://buddy.invalid" ? `${parsed.pathname}${parsed.search}${parsed.hash}` : fallback;
  } catch { return fallback; }
}

export function sameSecret(left: string, right: string): boolean {
  const a = Buffer.from(left);
  const b = Buffer.from(right);
  return a.length === b.length && a.length > 0 && timingSafeEqual(a, b);
}

export async function saveBuddySession(token: string, absoluteExpiresAt: unknown, expiresAt: unknown): Promise<boolean> {
  const expiry = Date.parse(typeof absoluteExpiresAt === "string" ? absoluteExpiresAt : typeof expiresAt === "string" ? expiresAt : "");
  if (!token || token.length > 8192 || !Number.isFinite(expiry)) {
    logSessionDiagnostic("session response validation", { hasToken: Boolean(token), expiryValid: Number.isFinite(expiry) });
    return false;
  }
  let identityResponse: Response;
  try {
    identityResponse = await fetch(buddyApiUrl("/api/v1/auth/whoami"), {
      headers: { authorization: `Bearer ${token}`, accept: "application/json" }, cache: "no-store", signal: AbortSignal.timeout(10000),
    });
  } catch (cause) {
    logSessionDiagnostic("whoami request", { error: cause instanceof Error ? cause.message : "Request failed" });
    return false;
  }
  const responseBody = await identityResponse.text().catch(() => "<could not read response body>");
  if (!identityResponse.ok) {
    logSessionDiagnostic("whoami response", { status: identityResponse.status, body: responseBody.slice(0, 1000) });
    return false;
  }
  let identity: (UserIdentity & { user?: string }) | null;
  try { identity = JSON.parse(responseBody) as UserIdentity & { user?: string }; }
  catch {
    logSessionDiagnostic("whoami response parsing", { status: identityResponse.status, body: responseBody.slice(0, 1000) });
    return false;
  }
  if (!identity || typeof identity.user !== "string" || typeof identity.email !== "string") {
    logSessionDiagnostic("whoami response validation", { status: identityResponse.status, body: responseBody.slice(0, 1000) });
    return false;
  }
  try {
    const session = await getSession();
    session.buddyToken = token;
    session.identity = {
      id: identity.id,
      user: identity.user || identity.email,
      username: identity.user || identity.email,
      email: identity.email,
      namespace: identity.namespace,
      activeNamespace: identity.activeNamespace || identity.namespace,
      activeNamespaceDisplayName: identity.activeNamespaceDisplayName,
      activeNamespaceRole: identity.activeNamespaceRole,
      role: identity.role,
      roles: identity.roles,
      authMode: identity.authMode,
      externalIdentities: identity.externalIdentities,
    };
    session.activeNamespace = identity.activeNamespace || identity.namespace;
    session.expiresAt = expiry;
    await session.save();
  } catch (cause) {
    logSessionDiagnostic("session cookie write", {
      nodeEnv: process.env.NODE_ENV,
      secureCookie: process.env.NODE_ENV === "production",
      error: cause instanceof Error ? cause.message : "Session write failed",
    });
    return false;
  }
  return true;
}

export async function apiFetch(path: string, init: RequestInit = {}): Promise<Response> {
  return fetch(buddyApiUrl(path), { ...init, cache: "no-store", signal: init.signal ?? AbortSignal.timeout(10000) });
}

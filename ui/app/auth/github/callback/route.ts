import { NextResponse } from "next/server";
import { apiFetch, getLoginAttempt, getOAuthFlow, safeReturnTo, sameSecret, saveBuddySession } from "@/lib/auth-flow";
import { requestOrigin } from "@/lib/request-origin";

export async function GET(request: Request) {
  const url = new URL(request.url);
  const state = url.searchParams.get("state") ?? "";
  const code = url.searchParams.get("handoff_code") ?? "";
  const error = url.searchParams.get("error") ?? "";
  const flow = await getOAuthFlow();
  const expectedState = flow.state ?? "";
  const verifier = flow.verifier ?? "";
  const intent = flow.intent ?? "login";
  const returnTo = safeReturnTo(flow.returnTo, "/");
  flow.destroy();
  await flow.save();
  const redirect = (path: string) => NextResponse.redirect(new URL(path, requestOrigin(request)), { headers: { "cache-control": "no-store", "referrer-policy": "no-referrer" } });

  if (!sameSecret(state, expectedState) || !verifier) return redirect("/login?githubError=authorization_failed");
  if (error || !code || code.length > 4096) {
    const key = error === "capacity_exhausted" ? "capacity_exhausted" : "authorization_failed";
    return redirect(intent === "link" ? `/tokens?githubError=${key}` : `/login?githubError=${key}`);
  }
  let response: Response;
  try {
    response = await apiFetch("/api/v1/auth/handoffs/exchange", {
      method: "POST", headers: { "content-type": "application/json", accept: "application/json" }, body: JSON.stringify({ code, verifier }),
    });
  } catch { return redirect(intent === "link" ? "/tokens?githubError=exchange_failed" : "/login?githubError=exchange_failed"); }
  const result = await response.json().catch(() => null) as Record<string, unknown> | null;
  if (!response.ok || !result || typeof result.status !== "string") return redirect(intent === "link" ? "/tokens?githubError=exchange_failed" : "/login?githubError=exchange_failed");
  if (result.status === "linked" && intent === "link") return redirect("/tokens?githubLinked=1");
  if (result.status === "authenticated" && typeof result.token === "string") {
    const saved = await saveBuddySession(result.token, result.absoluteExpiresAt, result.expiresAt);
    if (saved) return redirect(returnTo);
    return redirect("/login?githubError=session_failed");
  }
  if (result.status === "provisioning" && typeof result.attemptId === "string" && typeof result.attemptToken === "string") {
    const attempt = await getLoginAttempt();
    attempt.attemptId = result.attemptId;
    attempt.attemptToken = result.attemptToken;
    attempt.returnTo = returnTo;
    await attempt.save();
    return redirect("/auth/provisioning");
  }
  return redirect(intent === "link" ? "/tokens?githubError=exchange_failed" : "/login?githubError=exchange_failed");
}

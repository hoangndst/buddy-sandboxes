import { apiFetch, getLoginAttempt, safeReturnTo, saveBuddySession } from "@/lib/auth-flow";

export async function GET() {
  const attempt = await getLoginAttempt();
  const attemptId = attempt.attemptId;
  const attemptToken = attempt.attemptToken;
  if (!attemptId || !attemptToken || !/^attempt_[A-Za-z0-9_-]{16,80}$/.test(attemptId)) return Response.json({ status: "expired" }, { status: 401, headers: { "cache-control": "no-store" } });
  const headers = { authorization: `Bearer ${attemptToken}`, accept: "application/json" };
  let response: Response;
  try { response = await apiFetch(`/api/v1/auth/login-attempts/${encodeURIComponent(attemptId)}`, { headers }); }
  catch { return Response.json({ status: "unavailable" }, { status: 503, headers: { "cache-control": "no-store" } }); }
  if (!response.ok) {
    if (response.status === 401) {
      attempt.destroy(); await attempt.save();
      return Response.json({ status: "expired" }, { status: 401, headers: { "cache-control": "no-store" } });
    }
    return Response.json({ status: "unavailable" }, { status: 503, headers: { "cache-control": "no-store" } });
  }
  const result = await response.json().catch(() => null) as Record<string, unknown> | null;
  if (!result || typeof result.status !== "string") return Response.json({ status: "unavailable" }, { status: 502, headers: { "cache-control": "no-store" } });
  if (result.status === "conflict" || result.status === "repair_required") {
    attempt.destroy(); await attempt.save();
    return Response.json({ status: result.status }, { headers: { "cache-control": "no-store" } });
  }
  if (result.status !== "ready") return Response.json({ status: result.status }, { headers: { "cache-control": "no-store" } });
  let complete: Response;
  try { complete = await apiFetch(`/api/v1/auth/login-attempts/${encodeURIComponent(attemptId)}/complete`, { method: "POST", headers }); }
  catch { return Response.json({ status: "unavailable" }, { status: 503, headers: { "cache-control": "no-store" } }); }
  const issued = await complete.json().catch(() => null) as Record<string, unknown> | null;
  if (!complete.ok || issued?.status !== "authenticated" || typeof issued.token !== "string") {
    if (complete.status !== 401 && complete.status !== 409 && complete.ok) {
      attempt.destroy(); await attempt.save();
      return Response.json({ status: "failed" }, { status: 502, headers: { "cache-control": "no-store" } });
    }
    if (complete.status !== 401 && complete.status !== 409) {
      return Response.json({ status: "unavailable" }, { status: 503, headers: { "cache-control": "no-store" } });
    }
    attempt.destroy(); await attempt.save();
    return Response.json({ status: "failed" }, { status: 409, headers: { "cache-control": "no-store" } });
  }
  const saved = await saveBuddySession(issued.token, issued.absoluteExpiresAt, issued.expiresAt);
  const returnTo = safeReturnTo(attempt.returnTo);
  attempt.destroy(); await attempt.save();
  return saved
    ? Response.json({ status: "authenticated", returnTo }, { headers: { "cache-control": "no-store" } })
    : Response.json({ status: "failed" }, { status: 502, headers: { "cache-control": "no-store" } });
}

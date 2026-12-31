import { parseGatewayErrorText } from "@/lib/gateway-error";
import { buddyApiUrl, getSession } from "@/lib/session";
import { hasSameOrigin } from "@/lib/request-origin";

export async function DELETE(request: Request) {
  if (!hasSameOrigin(request)) return Response.json({ error: "Invalid request origin" }, { status: 403 });
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt || session.expiresAt < Date.now()) {
    session.destroy();
    return Response.json({ error: "Sign in again" }, { status: 401 });
  }
  let response: Response;
  try {
    response = await fetch(buddyApiUrl("/api/v1/auth/me"), {
      method: "DELETE",
      headers: { authorization: `Bearer ${session.buddyToken}`, accept: "application/json" },
      cache: "no-store",
      signal: AbortSignal.timeout(10000),
    });
  } catch {
    return Response.json({ error: "Buddy API is unavailable" }, { status: 502 });
  }
  if (!response.ok) {
    const message = parseGatewayErrorText(await response.text(), response.status, response.headers.get("content-type"));
    return Response.json({ error: message || "Could not delete account" }, { status: response.status, headers: { "cache-control": "no-store" } });
  }
  session.destroy();
  return new Response(null, { status: 204, headers: { "cache-control": "no-store" } });
}

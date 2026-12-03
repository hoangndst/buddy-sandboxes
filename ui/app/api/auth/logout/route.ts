import { getSession } from "@/lib/session";
import { hasSameOrigin } from "@/lib/request-origin";

export async function POST(request: Request) {
  if (!hasSameOrigin(request)) return Response.json({ error: "Invalid request origin" }, { status: 403 });
  const session = await getSession();
  if (session.buddyToken) {
    const api = process.env.BUDDY_API_URL;
    if (api) await fetch(new URL("/api/v1/auth/sessions/current", api), { method: "DELETE", headers: { Authorization: `Bearer ${session.buddyToken}` }, cache: "no-store", signal: AbortSignal.timeout(3000) }).catch(() => undefined);
  }
  session.destroy();
  return new Response(null, { status: 204 });
}

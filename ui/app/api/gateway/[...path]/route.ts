import { getSession, buddyApiUrl } from "@/lib/session";
import { hasSameOrigin, isOAuthStart, requestOrigin } from "@/lib/request-origin";
import { gatewayFetch } from "@/lib/gateway-fetch";

async function proxy(request: Request, context: RouteContext<"/api/gateway/[...path]">) {
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt || session.expiresAt < Date.now()) {
    session.destroy();
    return Response.json({ error: "Sign in again" }, { status: 401 });
  }
  if (request.method !== "GET" && request.method !== "HEAD" && !hasSameOrigin(request)) {
    return Response.json({ error: "Invalid request origin" }, { status: 403 });
  }

  const { path = [] } = await context.params;
  if (!path.length || path.some((part) => !part || part === "." || part === ".." || part.includes("/") || part.includes("\\"))) {
    return Response.json({ error: "Invalid API path" }, { status: 400 });
  }
  const target = buddyApiUrl(`/api/v1/${path.map(encodeURIComponent).join("/")}${new URL(request.url).search}`);
  const headers = new Headers();
  for (const name of ["accept", "content-type", "content-disposition", "range", "idempotency-key", "last-event-id"]) {
    const value = request.headers.get(name);
    if (value) headers.set(name, value);
  }
  if (isOAuthStart(request.method, path)) headers.set("origin", requestOrigin(request));
  headers.set("authorization", `Bearer ${session.buddyToken}`);
  const activeNamespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace;
  if (activeNamespace && path[0] !== "admin") headers.set("X-Buddy-Namespace", activeNamespace);
  try {
    const response = await gatewayFetch(target, {
      method: request.method,
      headers,
      body: request.method === "GET" || request.method === "HEAD" ? undefined : request.body,
      // Stream archive transfers through the BFF without buffering them in memory.
      // @ts-expect-error Node fetch requires duplex for streaming request bodies.
      duplex: "half",
      cache: "no-store",
      redirect: "manual",
      signal: request.signal,
    });
    const outgoing = new Headers();
    for (const name of ["content-type", "content-disposition", "content-length", "cache-control", "accept-ranges", "retry-after", "x-accel-buffering", "ratelimit-limit", "ratelimit-remaining", "ratelimit-reset"]) {
      const value = response.headers.get(name);
      if (value) outgoing.set(name, value);
    }
    outgoing.set("cache-control", "no-store");
    if (response.status === 401) {
      session.destroy();
      await session.save();
    }
    const contentType = response.headers.get("content-type")?.toLowerCase() ?? "";
    if (!response.ok && contentType.includes("text/html")) {
      return Response.json(
        { error: `Upstream gateway error (HTTP ${response.status})` },
        { status: response.status, headers: { "cache-control": "no-store" } },
      );
    }
    return new Response(response.body, { status: response.status, headers: outgoing });
  } catch {
    return Response.json({ error: "Buddy API is unavailable" }, { status: 502 });
  }
}

export const GET = proxy;
export const POST = proxy;
export const PUT = proxy;
export const PATCH = proxy;
export const DELETE = proxy;

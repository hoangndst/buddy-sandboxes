export function hasSameOrigin(request: Request) {
  const origin = request.headers.get("origin");
  const host = request.headers.get("host");
  if (!origin || !host) return false;
  const protocol = request.headers.get("x-forwarded-proto")?.split(",", 1)[0]?.trim() || new URL(request.url).protocol.slice(0, -1);
  try { return new URL(origin).origin === `${protocol}://${host}`; }
  catch { return false; }
}

export function requestOrigin(request: Request) {
  const origin = request.headers.get("origin")?.trim();
  if (origin) {
    try {
      const parsed = new URL(origin);
      if (parsed.protocol === "http:" || parsed.protocol === "https:") return parsed.origin;
    } catch {}
  }
  const url = new URL(request.url);
  const protocol = request.headers.get("x-forwarded-proto")?.split(",", 1)[0]?.trim() || url.protocol.slice(0, -1);
  const host = request.headers.get("host") || url.host;
  return `${protocol}://${host}`;
}

export function isOAuthStart(method: string, path: string[]) {
  return method === "POST" && path.length === 4 && path[0] === "connectors" && path[2] === "oauth" && path[3] === "start";
}

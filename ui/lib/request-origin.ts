export function hasSameOrigin(request: Request) {
  const origin = request.headers.get("origin");
  const host = request.headers.get("host");
  if (!origin || !host) return false;
  const protocol = request.headers.get("x-forwarded-proto")?.split(",", 1)[0]?.trim() || new URL(request.url).protocol.slice(0, -1);
  try { return new URL(origin).origin === `${protocol}://${host}`; }
  catch { return false; }
}

import "server-only";

const requestTails = new Map<string, Promise<void>>();
const nextAllowedAt = new Map<string, number>();
const requestIntervalMs = 1_050;

function retryAfterMilliseconds(response: Response) {
  const value = response.headers.get("retry-after");
  if (!value) return 5_000;
  const seconds = Number(value);
  if (Number.isFinite(seconds)) return Math.max(0, seconds * 1_000);
  const date = Date.parse(value);
  return Number.isFinite(date) ? Math.max(0, date - Date.now()) : 5_000;
}

/** Pace all Buddy API requests for a user across UI route handlers and SSR. */
export async function queuedGatewayRequest(principalId: string | undefined, request: () => Promise<Response>) {
  const key = principalId || "anonymous";
  const previous = requestTails.get(key) ?? Promise.resolve();
  const current = previous.then(async () => {
    const wait = Math.max(0, (nextAllowedAt.get(key) ?? 0) - Date.now());
    if (wait) await new Promise<void>((resolve) => setTimeout(resolve, wait));
    nextAllowedAt.set(key, Date.now() + requestIntervalMs);

    const response = await request();
    if (response.status === 429) {
      nextAllowedAt.set(key, Math.max(nextAllowedAt.get(key) ?? 0, Date.now() + retryAfterMilliseconds(response)));
    }
    return response;
  });
  const tail = current.then(() => undefined, () => undefined);
  requestTails.set(key, tail);
  void tail.finally(() => {
    if (requestTails.get(key) === tail) requestTails.delete(key);
  });
  return current;
}

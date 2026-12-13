import "server-only";
import { setTimeout as delay } from "node:timers/promises";

// Retry a throttled read once, without delaying unrelated requests or replaying writes.
export async function gatewayFetch(url: URL, init: RequestInit) {
  const response = await fetch(url, init);
  if (response.status !== 429 || !["GET", "HEAD", "OPTIONS"].includes(init.method ?? "GET")) {
    return response;
  }
  const after = response.headers.get("retry-after")?.trim();
  if (!after) return response;
  const wait = /^\d+$/.test(after) ? Number(after) * 1000 : Date.parse(after) - Date.now();
  if (!Number.isFinite(wait) || wait > 2_147_483_647) return response;

  await response.body?.cancel();
  await delay(Math.max(0, wait), undefined, { signal: init.signal ?? undefined });
  return fetch(url, init);
}

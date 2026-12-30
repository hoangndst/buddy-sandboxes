export type PageRetry = { count: number; at: number };

// Waits longer after each failure in a row, up to 30 seconds. A quiet minute starts the count again.
export function nextPageRetry(previous: PageRetry, now: number) {
  const count = now - previous.at > 60_000 ? 1 : previous.count + 1;
  return { count, at: now, delay: Math.min(3000 * 2 ** (count - 1), 30_000) };
}

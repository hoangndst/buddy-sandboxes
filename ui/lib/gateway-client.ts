const pendingGets = new Map<string, Promise<Response>>();
const queuedGets: Array<{
  url: string;
  init: RequestInit;
  resolve: (response: Response) => void;
  reject: (cause: unknown) => void;
  attempts: number;
}> = [];

// Buddy's API allows 60 requests per minute per principal. Keep browser reads
// below that sustained rate so route changes and mounted panels do not race it.
const maxConcurrentGets = 1;
const getStartIntervalMs = 1_050;
let activeGets = 0;
let nextGetAt = 0;
let retryAfterAt = 0;
let pumpTimer: ReturnType<typeof setTimeout> | undefined;

function retryAfterMilliseconds(response: Response) {
  const value = response.headers.get("retry-after");
  if (!value) return 5_000;
  const seconds = Number(value);
  if (Number.isFinite(seconds)) return Math.max(0, seconds * 1_000);
  const date = Date.parse(value);
  return Number.isFinite(date) ? Math.max(0, date - Date.now()) : 5_000;
}

function pumpGets() {
  if (pumpTimer) {
    clearTimeout(pumpTimer);
    pumpTimer = undefined;
  }
  if (activeGets >= maxConcurrentGets || queuedGets.length === 0) return;

  const now = Date.now();
  const wait = Math.max(retryAfterAt - now, nextGetAt - now);
  if (wait > 0) {
    pumpTimer = setTimeout(pumpGets, wait);
    return;
  }

  const queued = queuedGets.shift();
  if (!queued) return;
  activeGets += 1;
  nextGetAt = now + getStartIntervalMs;

  fetch(queued.url, queued.init).then((response) => {
    if (response.status === 429) {
      retryAfterAt = Math.max(retryAfterAt, Date.now() + retryAfterMilliseconds(response));
      if (queued.attempts < 2) {
        queued.attempts += 1;
        queuedGets.unshift(queued);
        return;
      }
    }
    queued.resolve(response);
  }, queued.reject).finally(() => {
    activeGets -= 1;
    pumpGets();
  });
  pumpGets();
}

export function gatewayClientFetch(url: string, init: RequestInit = {}) {
  if ((init.method ?? "GET").toUpperCase() !== "GET") return fetch(url, init);

  const headers = new Headers(init.headers);
  const headerKey = Array.from(headers.entries())
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, value]) => `${name}:${value}`)
    .join("\n");
  const key = `${url}\n${headerKey}`;
  const current = pendingGets.get(key);
  if (current) return current.then((response) => response.clone());

  const request = new Promise<Response>((resolve, reject) => {
    queuedGets.push({ url, init, resolve, reject, attempts: 0 });
    pumpGets();
  });
  pendingGets.set(key, request);
  void request.then(
    () => { if (pendingGets.get(key) === request) pendingGets.delete(key); },
    () => { if (pendingGets.get(key) === request) pendingGets.delete(key); },
  );
  return request.then((response) => response.clone());
}

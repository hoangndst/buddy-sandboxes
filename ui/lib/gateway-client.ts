const pendingGets = new Map<string, Promise<Response>>();
let namespaceGeneration = 0;

const resets = new Set<() => void>();

// Registers a client cache that must not outlive the current namespace or session.
export function onClientCacheReset(reset: () => void) {
  resets.add(reset);
}

export function invalidatePendingGetsForNamespaceChange() {
  namespaceGeneration += 1;
  resets.forEach((reset) => reset());
}

// Makes every later read start fresh, for use right after a write.
export function forgetPendingGets() {
  pendingGets.clear();
}

export function gatewayClientFetch(url: string, init: RequestInit = {}) {
  if ((init.method ?? "GET").toUpperCase() !== "GET" || init.signal) return fetch(url, init);

  const headers = new Headers(init.headers);
  const headerKey = Array.from(headers.entries())
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, value]) => `${name}:${value}`)
    .join("\n");
  const key = `${namespaceGeneration}\n${url}\n${headerKey}`;
  const current = pendingGets.get(key);
  if (current) return current.then((response) => response.clone());

  const request: Promise<Response> = fetch(url, init).finally(() => {
    if (pendingGets.get(key) === request) pendingGets.delete(key);
  });
  pendingGets.set(key, request);
  return request.then((response) => response.clone());
}

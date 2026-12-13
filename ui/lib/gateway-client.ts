const pendingGets = new Map<string, Promise<Response>>();
let namespaceGeneration = 0;

export function invalidatePendingGetsForNamespaceChange() {
  namespaceGeneration += 1;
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

  const request = fetch(url, init).finally(() => pendingGets.delete(key));
  pendingGets.set(key, request);
  return request.then((response) => response.clone());
}

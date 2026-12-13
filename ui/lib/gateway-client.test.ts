import assert from "node:assert/strict";
import test from "node:test";
import {
  gatewayClientFetch,
  invalidatePendingGetsForNamespaceChange,
} from "./gateway-client.ts";

test("invalidates pending GET deduplication across namespace changes", async () => {
  const originalFetch = globalThis.fetch;
  let resolveFirst!: (response: Response) => void;
  let callCount = 0;

  globalThis.fetch = (() => {
    callCount += 1;
    if (callCount === 1) {
      return new Promise<Response>((resolve) => {
        resolveFirst = resolve;
      });
    }
    return Promise.resolve(new Response(JSON.stringify({ ns: "second" }), { status: 200 }));
  }) as typeof fetch;

  try {
    const first = gatewayClientFetch("/api/gateway/tasks");
    const deduped = gatewayClientFetch("/api/gateway/tasks");
    assert.equal(callCount, 1);

    invalidatePendingGetsForNamespaceChange();

    const second = gatewayClientFetch("/api/gateway/tasks");
    assert.equal(callCount, 2);

    resolveFirst(new Response(JSON.stringify({ ns: "first" }), { status: 200 }));

    assert.deepEqual(await (await first).json(), { ns: "first" });
    assert.deepEqual(await (await deduped).json(), { ns: "first" });
    assert.deepEqual(await (await second).json(), { ns: "second" });
  } finally {
    globalThis.fetch = originalFetch;
  }
});

import assert from "node:assert/strict";
import test from "node:test";
import { isOAuthStart, requestOrigin } from "./request-origin.ts";

const request = (headers: Record<string, string>) => new Request("http://internal:3000/api/gateway", { method: "POST", headers });

test("prefers the request Origin and falls back to the UI origin", () => {
  assert.equal(requestOrigin(request({ origin: "https://preview.example.com", host: "preview.example.com" })), "https://preview.example.com");
  assert.equal(requestOrigin(request({ host: "ui.example.com", "x-forwarded-proto": "https" })), "https://ui.example.com");
  assert.equal(requestOrigin(request({ origin: "null", host: "localhost:3000" })), "http://localhost:3000");
  assert.equal(requestOrigin(request({})), "http://internal:3000");
});

test("matches only connector OAuth start", () => {
  assert.equal(isOAuthStart("POST", ["connectors", "linear", "oauth", "start"]), true);
  assert.equal(isOAuthStart("GET", ["connectors", "linear", "oauth", "start"]), false);
  assert.equal(isOAuthStart("POST", ["connectors", "linear", "discover-tools"]), false);
});

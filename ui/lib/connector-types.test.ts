import assert from "node:assert/strict";
import test from "node:test";
import { iconError, oauthReasonMessage, defaultCredentialName, uniqueName, bindingPolicyBody, denyAllRules, denyAllTools, gitReadOnlyRules, policySummary, setToolAllowed, toolAllowed, toolNameError, upstreamError } from "./connector-types.ts";

test("tool policy is default deny and deny wins", () => {
  assert.equal(toolAllowed([], "list"), false);
  assert.equal(toolAllowed(denyAllTools, "list"), false);
  assert.equal(toolAllowed([{ name: "list_*", effect: "allow" }, { name: "list_users", effect: "deny" }], "list_users"), false);
});

test("toggling a tool keeps wildcard rules intact", () => {
  const rules = [{ name: "list_*", effect: "allow" }];
  const off = setToolAllowed(rules, "list_users", false);
  assert.deepEqual(off, [...rules, { name: "list_users", effect: "deny" }]);
  assert.deepEqual(setToolAllowed(off, "list_users", true), rules);
  assert.deepEqual(setToolAllowed([], "get", true), [{ name: "get", effect: "allow" }]);
});

test("validation matches gateway rules", () => {
  assert.equal(toolNameError("list_*"), "");
  assert.notEqual(toolNameError("*list"), "");
  assert.equal(upstreamError("https://mcp.example.com/mcp", "bearer"), "");
  assert.notEqual(upstreamError("http://mcp.example.com", "bearer"), "");
  assert.notEqual(upstreamError("https://example.com/bot", "path_token"), "");
  assert.equal(upstreamError("https://example.com/bot{token}", "path_token"), "");
});

test("binding policy only carries the connector kind's rules", () => {
  const policy = { rules: denyAllRules, allowedTools: [{ name: "get", effect: "allow" }] };
  assert.deepEqual(bindingPolicyBody("mcp", policy), { rules: [], allowedTools: policy.allowedTools });
  assert.equal(policySummary("http", policy), "Deny all");
  assert.equal(policySummary("mcp", policy), "1 allow rule");
  assert.deepEqual(gitReadOnlyRules("/acme/app.git/").map((rule) => rule.pathPattern), ["/acme/app.git/info/refs", "/acme/app.git/git-upload-pack"]);
});

test("suggests unused connector slugs and credential names", () => {
  assert.equal(uniqueName("cloudflare", []), "cloudflare");
  assert.equal(uniqueName("cloudflare", ["cloudflare", "cloudflare-2"]), "cloudflare-3");
  const long = "a".repeat(63);
  assert.equal(uniqueName(long, [long], 63).length, 63);
  assert.equal(defaultCredentialName("cloudflare", false, [], "cloudflare"), "cloudflare-key");
  assert.equal(defaultCredentialName("cloudflare-2", false, ["cloudflare-key"], "cloudflare"), "cloudflare-key-2");
  assert.equal(defaultCredentialName("cloudflare-2", true, ["cloudflare-oauth"], "cloudflare"), "cloudflare-oauth-2");
  assert.equal(defaultCredentialName("staging", false, ["staging-key"], "cloudflare"), "staging-key-2");
});

test("validates optional icons and maps OAuth callback reasons", () => {
  assert.equal(iconError("", ""), "");
  assert.equal(iconError("github", "https://example.com/icon.png"), "");
  assert.notEqual(iconError("Git Hub", ""), "");
  assert.notEqual(iconError("", "http://example.com/icon.png"), "");
  const reasons = ["access_denied", "missing_code", "token_exchange_failed", "token_save_failed"].map(oauthReasonMessage);
  assert.equal(new Set(reasons).size, 4);
  assert.ok(!reasons.includes(oauthReasonMessage(null)));
});

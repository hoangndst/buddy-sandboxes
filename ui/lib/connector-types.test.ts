import assert from "node:assert/strict";
import test from "node:test";
import { applyDiscoverDefaults, bulkImportPin, catalogOAuthDefaultsPatch, followToolSuggestions, oauthStartBody, oauthScopes, policyTooLarge, setToolsAllowed, iconError, oauthReasonMessage, defaultCredentialName, uniqueName, bindingPolicyBody, denyAllRules, denyAllTools, gitReadOnlyRules, policySummary, setToolAllowed, toolAllowed, toolEffect, toolIncluded, toolNameError, upstreamError } from "./connector-types.ts";

test("tool policy is default deny and deny wins", () => {
  assert.equal(toolAllowed([], "list"), false);
  assert.equal(toolAllowed(denyAllTools, "list"), false);
  assert.equal(toolAllowed([{ name: "list_*", effect: "allow" }, { name: "list_users", effect: "deny" }], "list_users"), false);
  assert.equal(toolEffect([{ name: "list_*", effect: "allow" }, { name: "list_users", effect: "ask" }], "list_users"), "ask");
  assert.equal(toolAllowed([{ name: "write", effect: "ask" }], "write"), false);
  assert.equal(policySummary("mcp", { allowedTools: [{ name: "write", effect: "ask" }] }), "1 ask rule");
});

test("discover defaults use a suggestion only when the tool has no saved rule", () => {
  const saved = [{ name: "notion-search", effect: "allow" }];
  const discovered = [
    { name: "notion-search", suggestedEffect: "ask" },
    { name: "notion-create-pages", suggestedEffect: "ask" },
    { name: "notion-fetch", suggestedEffect: "allow" },
    { name: "notion-unknown" },
  ];
  const next = applyDiscoverDefaults(saved, discovered);
  assert.equal(toolEffect(next, "notion-search"), "allow");
  assert.equal(toolEffect(next, "notion-create-pages"), "ask");
  assert.equal(toolEffect(next, "notion-fetch"), "allow");
  assert.equal(toolEffect(next, "notion-unknown"), "deny");
  assert.equal(toolIncluded(next, "notion-create-pages"), true);
  assert.equal(toolEffect(applyDiscoverDefaults([{ name: "*", effect: "deny" }], discovered), "notion-create-pages"), "deny");
  assert.deepEqual(followToolSuggestions(next, ["notion-search", "notion-unknown"], discovered).find((rule) => rule.name === "notion-search"), { name: "notion-search", effect: "ask" });
  assert.equal(toolEffect(followToolSuggestions(next, ["notion-unknown"], discovered), "notion-unknown"), "deny");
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

test("bulk tool selection only changes the given tools", () => {
  const rules = [{ name: "keep", effect: "allow" }, { name: "get_*", effect: "allow" }];
  const on = setToolsAllowed(rules, ["get_user", "list"], true);
  assert.deepEqual(on, [...rules, { name: "list", effect: "allow" }]);
  const off = setToolsAllowed(on, ["get_user", "list"], false);
  assert.deepEqual(off, [...rules, { name: "get_user", effect: "deny" }]);
  assert.deepEqual(setToolsAllowed(off, ["get_user"], true), rules);
  const many = Array.from({ length: 331 }, (_, i) => ({ name: `vercel_tool_${i}`, effect: "allow" }));
  assert.equal(policyTooLarge({ allowedTools: many }), false);
  assert.equal(policyTooLarge({ allowedTools: Array(10000).fill(many[0]) }), true);
});

test("splits OAuth scopes", () => {
  assert.deepEqual(oauthScopes(" read  write\nread "), ["read", "write"]);
  assert.deepEqual(oauthScopes("channels:read, chat:write, channels:read"), ["channels:read", "chat:write"]);
  assert.deepEqual(oauthScopes(undefined), []);
});

test("catalog OAuth defaults only send a secret when it changes", () => {
  const draft = { clientId: " linear-app ", clientSecret: "", scope: "read   write", clearSecret: false };
  assert.deepEqual(catalogOAuthDefaultsPatch(draft), { defaultOAuthClientId: "linear-app", defaultOAuthScope: "read write" });
  assert.equal(catalogOAuthDefaultsPatch({ ...draft, clientSecret: "next" }).defaultOAuthClientSecret, "next");
  assert.equal(catalogOAuthDefaultsPatch({ ...draft, clearSecret: true }).defaultOAuthClientSecret, "");
  assert.deepEqual(catalogOAuthDefaultsPatch({ clientId: "", clientSecret: "", scope: " ", clearSecret: false }), { defaultOAuthClientId: "", defaultOAuthScope: "" });
  assert.deepEqual(catalogOAuthDefaultsPatch({ clientId: "", clientSecret: "", scope: "openid  offline_access", clearSecret: false }), { defaultOAuthClientId: "", defaultOAuthScope: "openid offline_access" });
});

test("OAuth start omits blank client credentials", () => {
  assert.deepEqual(oauthStartBody("notion", { clientId: " ", clientSecret: "", scope: "" }), { returnTo: "/connectors/notion" });
  assert.deepEqual(oauthStartBody("notion", { clientId: "app", clientSecret: "s", scope: "read" }), { returnTo: "/connectors/notion", clientId: "app", clientSecret: "s", scope: "read" });
});

test("bulk import pin follows the discovered repo and foreign refs", () => {
  const discovered = { repoUrl: "https://github.com/acme/plugins", commitSha: "a".repeat(40) };
  assert.deepEqual(bulkImportPin({ sourceRepo: "https://github.com/acme/plugins", ref: "main" }, discovered), { commitSha: discovered.commitSha });
  assert.deepEqual(bulkImportPin({ sourceRepo: "https://github.com/other/plugin", ref: "v1.2.3" }, discovered), { ref: "v1.2.3" });
  assert.deepEqual(bulkImportPin({ sourceRepo: "https://github.com/other/plugin", ref: "B".repeat(40) }, discovered), { commitSha: "b".repeat(40) });
  assert.deepEqual(bulkImportPin({ sourceRepo: "https://github.com/other/plugin" }, discovered), {});
});

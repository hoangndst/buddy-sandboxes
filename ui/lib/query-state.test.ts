import assert from "node:assert/strict";
import test from "node:test";
import { connectorTabs, queryHref, readQueryValue } from "./query-state.ts";

test("unknown or missing URL values read as the fallback", () => {
  assert.equal(readQueryValue("connected", connectorTabs, "catalog"), "connected");
  assert.equal(readQueryValue("activity", connectorTabs, "catalog"), "catalog");
  assert.equal(readQueryValue(null, connectorTabs, "catalog"), "catalog");
});

test("query updates keep other params and the hash", () => {
  assert.equal(queryHref("/admin/resources", "?tab=agents&namespace=team&limit=25", "", { tab: "tasks" }), "/admin/resources?tab=tasks&namespace=team&limit=25");
  assert.equal(queryHref("/connectors", "?setup=1", "#top", { tab: "audit" }), "/connectors?setup=1&tab=audit#top");
  assert.equal(queryHref("/skills", "?status=enabled&q=a", "", { status: null }), "/skills?q=a");
  assert.equal(queryHref("/skills", "?status=enabled", "", { status: null }), "/skills");
});

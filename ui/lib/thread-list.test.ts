import assert from "node:assert/strict";
import test from "node:test";
import { threadsApiPath, threadsHref, threadStatusFilter } from "./thread-list.ts";

test("asks the API for one status, and for no status when all are shown", () => {
  assert.equal(threadsApiPath({ agentId: "a1", status: "active" }), "threads?agentId=a1&status=active&limit=20&offset=0");
  assert.equal(threadsApiPath({ agentId: "a1", status: "archived", page: 3 }), "threads?agentId=a1&status=archived&limit=20&offset=40");
  assert.equal(threadsApiPath({ agentId: "a1", status: "all" }), "threads?agentId=a1&limit=20&offset=0");
});

test("keeps the status in page links and starts a new status on page 1", () => {
  assert.equal(threadsHref({ agentId: "a1", status: "archived", page: 2 }), "/threads?agent=a1&status=archived&page=2");
  assert.equal(threadsHref({ agentId: "a1", status: "archived" }), "/threads?agent=a1&status=archived");
  assert.equal(threadsHref({ agentId: "a1", status: "active", page: 1 }), "/threads?agent=a1");
  assert.equal(threadsHref({ status: "active" }), "/threads");
});

test("reads an unknown status as active", () => {
  assert.equal(threadStatusFilter("archived"), "archived");
  assert.equal(threadStatusFilter(undefined), "active");
  assert.equal(threadStatusFilter(["all"]), "active");
  assert.equal(threadStatusFilter("deleted"), "active");
});

import assert from "node:assert/strict";
import test from "node:test";
import { approvalList, connectorRequestId, matchApproval, truncatedArguments } from "./connector-approvals.ts";

test("matches a pending approval by execution or capr request id", () => {
  const approvals = approvalList({
    approvals: [
      { id: "apr_1", requestId: "capr_abc", executionId: "exe_1", toolName: "write", status: "pending" },
    ],
  });
  assert.equal(matchApproval(approvals, "exe_1", [])?.id, "apr_1");
  assert.equal(matchApproval(approvals, "exe_other", ["capr_abc"])?.toolName, "write");
  assert.equal(matchApproval(approvals, "exe_other", ["req_1"]), undefined);
  assert.equal(connectorRequestId("capr_abc"), "capr_abc");
  assert.equal(connectorRequestId("req_1"), "");
});

test("reads a truncated argument preview", () => {
  assert.equal(truncatedArguments({ _truncated: true, bytes: 9000 }), 9000);
  assert.equal(truncatedArguments({ query: "select" }), undefined);
});

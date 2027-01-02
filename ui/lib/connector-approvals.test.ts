import assert from "node:assert/strict";
import test from "node:test";
import {
  alwaysAllowScope,
  approvalArgumentRows,
  approvalExpiryLabel,
  approvalList,
  approvalNextCursor,
  approvalTitle,
  approvalsForExecution,
  approvalsForThread,
  approvalClockExpired,
  approvalNeedsFreshRequest,
  approvalHistoryStatus,
  approvalPreviewEmpty,
  canReissueApproval,
  connectorRequestId,
  expiredApprovalsForThread,
  grantList,
  grantScopeLabel,
  grantScopeLine,
  grantTitle,
  matchApproval,
  readApproval,
  resolvedApprovals,
  truncatedArguments,
} from "./connector-approvals.ts";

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

test("keeps pending approvals for the current thread after the turn ends", () => {
  const approvals = approvalList({
    approvals: [
      { id: "appr_b", threadId: "thr_1", executionId: "exe_2", status: "pending", createdAt: "2027-01-02T17:00:00Z", toolName: "whoami", agentName: "Buddy Hermes", connectorDisplayName: "Cloudflare" },
      { id: "appr_a", threadId: "thr_1", executionId: "exe_1", status: "pending", createdAt: "2027-01-02T16:00:00Z" },
      { id: "appr_c", threadId: "thr_2", executionId: "exe_3", status: "pending", createdAt: "2027-01-02T16:30:00Z" },
      { id: "appr_d", threadId: "thr_1", executionId: "exe_4", status: "approved", createdAt: "2027-01-02T15:00:00Z" },
      { id: "appr_e", executionId: "exe_5", status: "pending", createdAt: "2027-01-02T16:45:00Z" },
    ],
  });
  assert.deepEqual(approvalsForThread(approvals, "thr_1").map((row) => row.id), ["appr_a", "appr_b"]);
  assert.deepEqual(approvalsForExecution(approvals, "exe_2").map((row) => row.id), ["appr_b"]);
  assert.equal(approvalTitle(approvals[0]!), "Allow Buddy Hermes to run whoami in Cloudflare?");
});

test("reads snake case approval fields and always-allow scope", () => {
  const approval = readApproval({
    id: "appr_1",
    thread_id: "thr_1",
    thread_title: "Muse",
    agent_name: "Buddy",
    connector_display_name: "Gmail",
    schedule_id: "sch_1",
    arguments_preview: { to: "a@example.com" },
    expires_at: "2027-01-02T17:27:00Z",
  });
  assert.equal(approval?.threadId, "thr_1");
  assert.equal(approval?.threadTitle, "Muse");
  assert.equal(alwaysAllowScope(approval!), "schedule");
  assert.equal(alwaysAllowScope({ id: "appr_2" }), "agent_tool");
  assert.equal(readApproval({ id: "appr_3", agent_id: "agent_1" })?.agentId, "agent_1");
  assert.deepEqual(approvalArgumentRows(approval?.argumentsPreview), [{ label: "to", value: "a@example.com" }]);
  assert.deepEqual(approvalArgumentRows({}), []);
  assert.equal(approvalArgumentRows({ _truncated: true, bytes: 9000 }), undefined);
});

test("offers reissue only for expired approvals", () => {
  const approvals = approvalList({
    approvals: [
      { id: "appr_pending", status: "pending" },
      { id: "appr_denied", status: "denied" },
      { id: "appr_expired", status: "expired" },
      { id: "appr_approved", status: "approved" },
    ],
    nextCursor: "cursor_2",
  });
  assert.deepEqual(resolvedApprovals(approvals).map((row) => row.id), ["appr_expired", "appr_denied", "appr_approved"]);
  assert.equal(canReissueApproval(approvals[1]!), false);
  assert.equal(canReissueApproval(approvals[2]!), true);
  assert.equal(approvalNextCursor({ approvals, nextCursor: "cursor_2" }), "cursor_2");
});

test("keeps chat and review lists on pending cards and reissues only expired history", () => {
  const now = Date.parse("2027-01-02T17:28:00Z");
  const pending = readApproval({ id: "appr_live", status: "pending", expiresAt: "2027-01-02T17:27:27Z", threadId: "thr_1" });
  const waiting = readApproval({ id: "appr_wait", status: "pending", expiresAt: "2027-01-02T17:29:00Z", threadId: "thr_1" });
  const expired = readApproval({ id: "appr_expired", status: "expired", threadId: "thr_1", createdAt: "2027-01-02T17:00:00Z" });
  const denied = readApproval({ id: "appr_denied", status: "denied", threadId: "thr_1" });
  assert.equal(approvalClockExpired(pending!, now), true);
  assert.equal(approvalNeedsFreshRequest(pending!, now), true);
  assert.equal(approvalNeedsFreshRequest(waiting!, now), false);
  assert.equal(approvalNeedsFreshRequest(expired!, now), true);
  assert.equal(canReissueApproval(pending!), false);
  assert.equal(canReissueApproval(expired!), true);
  assert.equal(canReissueApproval(denied!), false);
  assert.equal(approvalHistoryStatus(expired!), "Expired");
  assert.equal(approvalHistoryStatus(denied!), "Denied");
  assert.equal(approvalHistoryStatus({ id: "appr_once", status: "approved", decision: "allow_once" }), "Allow once");
  assert.equal(approvalHistoryStatus({ id: "appr_always", status: "approved", decision: "always_allow" }), "Always allow");
  assert.equal(approvalHistoryStatus({ id: "appr_approved", status: "approved" }), "Allow once");
  assert.equal(approvalHistoryStatus({ id: "appr_cancelled", status: "cancelled" }), "Canceled");
  assert.equal(approvalHistoryStatus({ id: "appr_superseded", status: "superseded" }), "Superseded");
  assert.equal(canReissueApproval({ id: "appr_cancelled", status: "cancelled" }), false);
  assert.equal(canReissueApproval({ id: "appr_superseded", status: "superseded" }), false);
  assert.deepEqual(resolvedApprovals([
    { id: "appr_pending", status: "pending", createdAt: "2027-01-02T18:00:00Z" },
    { id: "appr_old", status: "approved", decision: "allow_once", createdAt: "2027-01-02T16:00:00Z", resolvedAt: "2027-01-02T16:01:00Z" },
    { id: "appr_new", status: "denied", createdAt: "2027-01-02T17:00:00Z", resolvedAt: "2027-01-02T17:02:00Z" },
    { id: "appr_super", status: "superseded", createdAt: "2027-01-02T17:30:00Z", resolvedAt: "2027-01-02T17:31:00Z" },
  ]).map((row) => row.id), ["appr_super", "appr_new", "appr_old"]);
  assert.deepEqual(approvalsForThread([pending!, waiting!, expired!], "thr_1").map((row) => row.id), ["appr_live", "appr_wait"]);
  assert.deepEqual(expiredApprovalsForThread([pending!, expired!], "thr_1").map((row) => row.id), ["appr_expired"]);
  assert.equal(approvalPreviewEmpty(undefined), true);
  assert.equal(approvalPreviewEmpty({}), true);
  assert.equal(approvalPreviewEmpty({ to: "a@example.com" }), false);
});

test("reads standing grants and drops revoked rows", () => {
  const grants = grantList({
    grants: [
      {
        id: "grant_1",
        connector_slug: "gmail",
        connector_display_name: "Gmail",
        connector_icon_key: "google",
        connector_icon_url: "https://example.com/gmail.svg",
        tool_name: "send",
        agent_name: "Buddy Hermes",
        scope_type: "connector_tool",
      },
      { id: "grant_2", connectorSlug: "gmail", toolName: "send", scopeType: "schedule", revokedAt: "2027-01-02T17:00:00Z" },
    ],
  });
  assert.deepEqual(grants.map((row) => row.id), ["grant_1"]);
  assert.equal(grants[0]?.connectorDisplayName, "Gmail");
  assert.equal(grants[0]?.connectorIconKey, "google");
  assert.equal(grants[0]?.connectorIconUrl, "https://example.com/gmail.svg");
  assert.equal(grants[0]?.agentName, "Buddy Hermes");
  assert.equal(grantTitle(grants[0]!), "send on Gmail");
  assert.equal(grantTitle({ id: "grant_5", toolName: "whoami", connectorSlug: "cloudflare" }), "whoami on cloudflare");
  assert.equal(grantScopeLine(grants[0]!), "All agents");
  assert.equal(grantScopeLine({ id: "grant_3", scopeType: "schedule", agentName: "Buddy Hermes" }), "Schedule");
  assert.equal(grantScopeLine({ id: "grant_4", scopeType: "agent_tool", agentName: "Buddy Hermes" }), "Buddy Hermes");
  assert.equal(grantScopeLine({ id: "grant_6", scopeType: "agent_tool" }), "This agent");
  assert.equal(grantScopeLabel(grants[0]!), "Connector tool");
  assert.equal(grantScopeLabel({ id: "grant_3", scopeType: "schedule" }), "Schedule");
  assert.equal(grantScopeLabel({ id: "grant_4", scopeType: "agent_tool" }), "Agent tool");
});

test("formats expiry without hiding the card early", () => {
  const now = Date.parse("2027-01-02T17:20:00Z");
  assert.equal(approvalExpiryLabel("2027-01-02T17:27:27Z", now), "Expires in 8 min");
  assert.equal(approvalExpiryLabel("2027-01-02T17:20:20Z", now), "Expires in 20s");
  assert.equal(approvalExpiryLabel("2027-01-02T19:20:00Z", now), "Expires in 2 hr");
  assert.equal(approvalExpiryLabel("2027-01-02T17:19:00Z", now), "Approval expired");
});

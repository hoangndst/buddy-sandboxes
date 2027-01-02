export type ConnectorApproval = {
  id: string;
  requestId?: string;
  namespace?: string;
  executionId?: string;
  taskId?: string;
  connectorId?: string;
  connectorSlug?: string;
  connectorDisplayName?: string;
  connectorIconKey?: string;
  connectorIconUrl?: string;
  toolName?: string;
  threadId?: string;
  threadTitle?: string;
  agentId?: string;
  agentName?: string;
  argumentsDigest?: string;
  argumentsPreview?: unknown;
  status?: string;
  decision?: string;
  decisionBy?: string;
  decisionReason?: string;
  attentionMode?: string;
  scheduleId?: string;
  reissuedFromId?: string;
  executionState?: string;
  waitActive?: boolean;
  expiresAt?: string;
  createdAt?: string;
  resolvedAt?: string;
};

export type ApprovalDecision = "allow_once" | "always_allow" | "deny";
export type GrantScope = "agent_tool" | "connector_tool" | "schedule";

function text(value: unknown) {
  return typeof value === "string" && value.trim() ? value : undefined;
}

function flag(value: unknown) {
  return typeof value === "boolean" ? value : undefined;
}

export function readApproval(value: unknown): ConnectorApproval | undefined {
  if (!value || typeof value !== "object") return;
  const row = value as Record<string, unknown>;
  const id = text(row.id);
  if (!id) return;
  return {
    id,
    requestId: text(row.requestId) ?? text(row.request_id),
    namespace: text(row.namespace),
    executionId: text(row.executionId) ?? text(row.execution_id),
    taskId: text(row.taskId) ?? text(row.task_id),
    connectorId: text(row.connectorId) ?? text(row.connector_id),
    connectorSlug: text(row.connectorSlug) ?? text(row.connector_slug),
    connectorDisplayName: text(row.connectorDisplayName) ?? text(row.connector_display_name),
    connectorIconKey: text(row.connectorIconKey) ?? text(row.connector_icon_key),
    connectorIconUrl: text(row.connectorIconUrl) ?? text(row.connector_icon_url),
    toolName: text(row.toolName) ?? text(row.tool_name),
    threadId: text(row.threadId) ?? text(row.thread_id),
    threadTitle: text(row.threadTitle) ?? text(row.thread_title),
    agentId: text(row.agentId) ?? text(row.agent_id),
    agentName: text(row.agentName) ?? text(row.agent_name),
    argumentsDigest: text(row.argumentsDigest) ?? text(row.arguments_digest),
    argumentsPreview: row.argumentsPreview ?? row.arguments_preview,
    status: text(row.status),
    decision: text(row.decision),
    decisionBy: text(row.decisionBy) ?? text(row.decision_by),
    decisionReason: text(row.decisionReason) ?? text(row.decision_reason),
    attentionMode: text(row.attentionMode) ?? text(row.attention_mode),
    scheduleId: text(row.scheduleId) ?? text(row.schedule_id),
    reissuedFromId: text(row.reissuedFromId) ?? text(row.reissued_from_id),
    executionState: text(row.executionState) ?? text(row.execution_state),
    waitActive: flag(row.waitActive) ?? flag(row.wait_active),
    expiresAt: text(row.expiresAt) ?? text(row.expires_at),
    createdAt: text(row.createdAt) ?? text(row.created_at),
    resolvedAt: text(row.resolvedAt) ?? text(row.resolved_at),
  };
}

export function approvalList(value: unknown): ConnectorApproval[] {
  const rows = value && typeof value === "object" && "approvals" in value ? (value as { approvals?: unknown }).approvals : value;
  return (Array.isArray(rows) ? rows : []).flatMap((row) => {
    const approval = readApproval(row);
    return approval ? [approval] : [];
  });
}

export function approvalNextCursor(value: unknown) {
  if (!value || typeof value !== "object") return "";
  const row = value as { nextCursor?: unknown; next_cursor?: unknown };
  return text(row.nextCursor) ?? text(row.next_cursor) ?? "";
}

export type ConnectorGrant = {
  id: string;
  namespace?: string;
  connectorId?: string;
  connectorSlug?: string;
  connectorDisplayName?: string;
  connectorIconKey?: string;
  connectorIconUrl?: string;
  toolName?: string;
  agentName?: string;
  scopeType?: string;
  scopeId?: string;
  grantedBy?: string;
  sourceApprovalId?: string;
  createdAt?: string;
  expiresAt?: string;
  revokedAt?: string;
  revokedBy?: string;
};

export function readGrant(value: unknown): ConnectorGrant | undefined {
  if (!value || typeof value !== "object") return;
  const row = value as Record<string, unknown>;
  const id = text(row.id);
  if (!id) return;
  return {
    id,
    namespace: text(row.namespace),
    connectorId: text(row.connectorId) ?? text(row.connector_id),
    connectorSlug: text(row.connectorSlug) ?? text(row.connector_slug),
    connectorDisplayName: text(row.connectorDisplayName) ?? text(row.connector_display_name),
    connectorIconKey: text(row.connectorIconKey) ?? text(row.connector_icon_key),
    connectorIconUrl: text(row.connectorIconUrl) ?? text(row.connector_icon_url),
    toolName: text(row.toolName) ?? text(row.tool_name),
    agentName: text(row.agentName) ?? text(row.agent_name),
    scopeType: text(row.scopeType) ?? text(row.scope_type),
    scopeId: text(row.scopeId) ?? text(row.scope_id),
    grantedBy: text(row.grantedBy) ?? text(row.granted_by),
    sourceApprovalId: text(row.sourceApprovalId) ?? text(row.source_approval_id),
    createdAt: text(row.createdAt) ?? text(row.created_at),
    expiresAt: text(row.expiresAt) ?? text(row.expires_at),
    revokedAt: text(row.revokedAt) ?? text(row.revoked_at),
    revokedBy: text(row.revokedBy) ?? text(row.revoked_by),
  };
}

export function grantList(value: unknown): ConnectorGrant[] {
  const rows = value && typeof value === "object" && "grants" in value ? (value as { grants?: unknown }).grants : value;
  return (Array.isArray(rows) ? rows : []).flatMap((row) => {
    const grant = readGrant(row);
    return grant && !grant.revokedAt ? [grant] : [];
  });
}

export function connectorRequestId(value?: string | null) {
  const id = value?.trim() ?? "";
  return id.startsWith("capr_") ? id : "";
}

export function isPendingApproval(approval: ConnectorApproval) {
  const status = approval.status?.trim().toLowerCase() ?? "pending";
  return status === "pending";
}

const historyStatuses = new Set(["approved", "denied", "expired", "cancelled", "canceled", "superseded"]);

export function isHistoryApproval(approval: ConnectorApproval) {
  return historyStatuses.has((approval.status ?? "").trim().toLowerCase());
}

export function resolvedApprovals(approvals: ConnectorApproval[]) {
  return approvals.filter(isHistoryApproval).sort(byNewest);
}

export function isExpiredApproval(approval: ConnectorApproval) {
  return (approval.status ?? "").trim().toLowerCase() === "expired";
}

export function approvalClockExpired(approval: ConnectorApproval, now: number) {
  if (!approval.expiresAt) return false;
  const expires = Date.parse(approval.expiresAt);
  return Number.isFinite(expires) && expires <= now;
}

export function approvalNeedsFreshRequest(approval: ConnectorApproval, now: number) {
  return isExpiredApproval(approval) || (isPendingApproval(approval) && approvalClockExpired(approval, now));
}

export function canReissueApproval(approval: ConnectorApproval) {
  return isExpiredApproval(approval);
}

export function approvalHistoryStatus(approval: ConnectorApproval) {
  const status = (approval.status ?? "").trim().toLowerCase();
  const decision = (approval.decision ?? "").trim().toLowerCase();
  if (status === "expired") return "Expired";
  if (status === "denied" || status === "deny" || decision === "deny" || decision === "denied") return "Denied";
  if (status === "cancelled" || status === "canceled") return "Canceled";
  if (status === "superseded") return "Superseded";
  if (decision === "always_allow") return "Always allow";
  if (status === "approved" || decision === "allow_once" || decision === "approve") return "Allow once";
  return statusPresentationLabel(status);
}

function statusPresentationLabel(status: string) {
  if (!status) return "Resolved";
  return status.replace(/[_-]+/g, " ").replace(/^\w/, (letter) => letter.toUpperCase());
}

export function approvalPreviewEmpty(preview: unknown) {
  if (truncatedArguments(preview) !== undefined) return false;
  const rows = approvalArgumentRows(preview);
  return !rows || rows.length === 0;
}

export function expiredApprovalsForThread(approvals: ConnectorApproval[], threadId: string) {
  const id = threadId.trim();
  if (!id) return [];
  return approvals
    .filter((approval) => isExpiredApproval(approval) && approval.threadId === id)
    .sort(byCreatedAt);
}

export function expiredApprovalsForExecution(approvals: ConnectorApproval[], executionId: string) {
  const id = executionId.trim();
  if (!id) return [];
  return approvals
    .filter((approval) => isExpiredApproval(approval) && approval.executionId === id)
    .sort(byCreatedAt);
}

export function grantScopeLabel(grant: ConnectorGrant) {
  const scope = grant.scopeType?.trim().toLowerCase() ?? "";
  if (scope === "schedule") return "Schedule";
  if (scope === "agent_tool") return "Agent tool";
  if (scope === "connector_tool") return "Connector tool";
  return grant.scopeType?.trim() || "Agent tool";
}

export function grantTitle(grant: ConnectorGrant) {
  const tool = grant.toolName?.trim() || "Tool";
  const connector = grant.connectorDisplayName?.trim() || grant.connectorSlug?.trim() || "connector";
  return `${tool} on ${connector}`;
}

export function grantScopeLine(grant: ConnectorGrant) {
  const scope = grant.scopeType?.trim().toLowerCase() ?? "";
  if (scope === "connector_tool") return "All agents";
  if (scope === "schedule") return "Schedule";
  return grant.agentName?.trim() || "This agent";
}

export function approvalsForThread(approvals: ConnectorApproval[], threadId: string) {
  const id = threadId.trim();
  if (!id) return [];
  return approvals
    .filter((approval) => isPendingApproval(approval) && approval.threadId === id)
    .sort(byCreatedAt);
}

export function approvalsForExecution(approvals: ConnectorApproval[], executionId: string) {
  const id = executionId.trim();
  if (!id) return [];
  return approvals
    .filter((approval) => isPendingApproval(approval) && approval.executionId === id)
    .sort(byCreatedAt);
}

function byCreatedAt(left: ConnectorApproval, right: ConnectorApproval) {
  return (left.createdAt ?? "").localeCompare(right.createdAt ?? "") || left.id.localeCompare(right.id);
}

function byNewest(left: ConnectorApproval, right: ConnectorApproval) {
  const leftTime = left.resolvedAt || left.createdAt || "";
  const rightTime = right.resolvedAt || right.createdAt || "";
  return rightTime.localeCompare(leftTime) || right.id.localeCompare(left.id);
}

export function matchApproval(approvals: ConnectorApproval[], executionId: string, requestIds: string[]) {
  const ids = new Set(requestIds.map(connectorRequestId).filter(Boolean));
  return approvals.find((approval) => approval.executionId === executionId || (approval.requestId && ids.has(approval.requestId)) || ids.has(approval.id));
}

export function alwaysAllowScope(approval: ConnectorApproval): GrantScope {
  return approval.scheduleId ? "schedule" : "agent_tool";
}

export function truncatedArguments(preview: unknown) {
  if (!preview || typeof preview !== "object" || Array.isArray(preview)) return;
  const row = preview as { _truncated?: unknown; bytes?: unknown };
  if (row._truncated !== true) return;
  return typeof row.bytes === "number" ? row.bytes : undefined;
}

export function approvalPreviewText(preview: unknown) {
  if (preview == null) return "";
  if (typeof preview === "string") return preview;
  try {
    return JSON.stringify(preview, null, 2);
  } catch {
    return "";
  }
}

export function approvalArgumentRows(preview: unknown): { label: string; value: string }[] | undefined {
  if (truncatedArguments(preview) !== undefined) return;
  if (preview == null) return [];
  if (typeof preview === "string") return preview.trim() ? [{ label: "Arguments", value: preview }] : [];
  if (typeof preview !== "object" || Array.isArray(preview)) {
    return [{ label: "Arguments", value: approvalPreviewText(preview) }];
  }
  return Object.entries(preview as Record<string, unknown>).map(([label, value]) => ({
    label,
    value: typeof value === "string" ? value : approvalPreviewText(value),
  }));
}

export function approvalTitle(approval: ConnectorApproval) {
  const agent = approval.agentName?.trim() || "Buddy";
  const tool = approval.toolName?.trim() || "this tool";
  const connector = approval.connectorDisplayName?.trim() || approval.connectorSlug?.trim() || "this connector";
  return `Allow ${agent} to run ${tool} in ${connector}?`;
}

export function approvalExpiryLabel(expiresAt: string | undefined, now: number) {
  if (!expiresAt) return "";
  const expires = Date.parse(expiresAt);
  if (!Number.isFinite(expires)) return "";
  const remaining = Math.max(0, expires - now);
  if (remaining <= 0) return "Approval expired";
  const seconds = Math.ceil(remaining / 1000);
  if (seconds < 60) return `Expires in ${seconds}s`;
  const minutes = Math.ceil(seconds / 60);
  if (minutes < 60) return `Expires in ${minutes} min`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest ? `Expires in ${hours} hr ${rest} min` : `Expires in ${hours} hr`;
}

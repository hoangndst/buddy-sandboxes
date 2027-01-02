export type ConnectorApproval = {
  id: string;
  requestId?: string;
  executionId?: string;
  connectorSlug?: string;
  toolName?: string;
  argumentsDigest?: string;
  argumentsPreview?: unknown;
  status?: string;
  decisionBy?: string;
  decisionReason?: string;
  expiresAt?: string;
};

function text(value: unknown) {
  return typeof value === "string" && value.trim() ? value : undefined;
}

export function readApproval(value: unknown): ConnectorApproval | undefined {
  if (!value || typeof value !== "object") return;
  const row = value as Record<string, unknown>;
  const id = text(row.id);
  if (!id) return;
  return {
    id,
    requestId: text(row.requestId) ?? text(row.request_id),
    executionId: text(row.executionId) ?? text(row.execution_id),
    connectorSlug: text(row.connectorSlug) ?? text(row.connector_slug),
    toolName: text(row.toolName) ?? text(row.tool_name),
    argumentsDigest: text(row.argumentsDigest) ?? text(row.arguments_digest),
    argumentsPreview: row.argumentsPreview ?? row.arguments_preview,
    status: text(row.status),
    decisionBy: text(row.decisionBy) ?? text(row.decision_by),
    decisionReason: text(row.decisionReason) ?? text(row.decision_reason),
    expiresAt: text(row.expiresAt) ?? text(row.expires_at),
  };
}

export function approvalList(value: unknown): ConnectorApproval[] {
  const rows = value && typeof value === "object" && "approvals" in value ? (value as { approvals?: unknown }).approvals : value;
  return (Array.isArray(rows) ? rows : []).flatMap((row) => {
    const approval = readApproval(row);
    return approval ? [approval] : [];
  });
}

export function connectorRequestId(value?: string | null) {
  const id = value?.trim() ?? "";
  return id.startsWith("capr_") ? id : "";
}

export function matchApproval(approvals: ConnectorApproval[], executionId: string, requestIds: string[]) {
  const ids = new Set(requestIds.map(connectorRequestId).filter(Boolean));
  return approvals.find((approval) => approval.executionId === executionId || (approval.requestId && ids.has(approval.requestId)) || ids.has(approval.id));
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

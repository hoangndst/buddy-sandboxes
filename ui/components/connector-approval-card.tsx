"use client";

import { useEffect, useState } from "react";
import { Confirmation } from "@/components/ai-elements/confirmation";
import { StatusBadge } from "@/components/status-badge";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { apiGet, apiSend, errorMessage, errorStatus } from "@/lib/api-client";
import {
  approvalList,
  approvalPreviewText,
  connectorRequestId,
  matchApproval,
  readApproval,
  truncatedArguments,
  type ConnectorApproval,
} from "@/lib/connector-approvals";
import { useVisiblePoll } from "@/hooks/use-visible-poll";

const resolved = new Set(["approved", "denied", "expired", "cancelled"]);

export function ConnectorApprovalCard({
  executionId,
  requestIds,
  waiting,
  onResolved,
}: {
  executionId: string;
  requestIds: string[];
  waiting: boolean;
  onResolved: () => void;
}) {
  const [namespace, setNamespace] = useState("");
  const [extraIds, setExtraIds] = useState<string[]>([]);
  const [approval, setApproval] = useState<ConnectorApproval>();
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [now, setNow] = useState(() => Date.now());
  const ids = [...requestIds, ...extraIds];
  const requestKey = ids.join("\n");
  const expectsApproval = ids.some((id) => Boolean(connectorRequestId(id)));

  async function load(signal?: AbortSignal) {
    let space = namespace;
    let pendingIds = ids;
    if (!space) {
      const execution = await apiGet<{ namespace?: string; pendingInputRequestId?: string }>(`executions/${encodeURIComponent(executionId)}`, signal);
      space = execution.namespace?.trim() ?? "";
      if (space) setNamespace(space);
      const pendingId = connectorRequestId(execution.pendingInputRequestId);
      if (pendingId && !pendingIds.includes(pendingId)) {
        pendingIds = [...pendingIds, pendingId];
        setExtraIds((current) => current.includes(pendingId) ? current : [...current, pendingId]);
      }
    }
    if (!space) return;
    const body = await apiGet<unknown>(`namespaces/${encodeURIComponent(space)}/connector-approvals?status=pending&limit=50`, signal);
    const next = matchApproval(approvalList(body), executionId, pendingIds);
    setApproval((current) => next ?? (current && resolved.has(current.status ?? "") ? current : undefined));
    setError("");
  }

  useEffect(() => {
    if (!waiting && !approval) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void load(controller.signal).catch((cause) => {
        if (!controller.signal.aborted && (expectsApproval || approval)) setError(errorMessage(cause));
      });
    }, 0);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
    // ids are represented by requestKey.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [executionId, waiting, requestKey, namespace]);

  const pending = Boolean(approval) && !resolved.has(approval?.status ?? "pending");
  useVisiblePoll(() => load().catch((cause) => {
    if (expectsApproval || approval) setError(errorMessage(cause));
  }), pending || waiting ? 2000 : null);

  useEffect(() => {
    if (!pending || !approval?.expiresAt) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [pending, approval?.expiresAt]);

  const expires = approval?.expiresAt ? Date.parse(approval.expiresAt) : Number.NaN;
  const seconds = Number.isFinite(expires) ? Math.max(0, Math.ceil((expires - now) / 1000)) : undefined;
  const expired = seconds === 0;
  useEffect(() => {
    if (!expired || !pending) return;
    const timer = window.setTimeout(() => {
      void load().catch((cause) => setError(errorMessage(cause)));
    }, 0);
    return () => window.clearTimeout(timer);
    // Refresh once when the wait window ends.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [expired, pending]);

  async function decide(decision: "approve" | "deny") {
    if (!approval || !namespace || busy || expired) return;
    setBusy(decision);
    setError("");
    try {
      const body = await apiSend<unknown>(`namespaces/${encodeURIComponent(namespace)}/connector-approvals/${encodeURIComponent(approval.id)}/decision`, "POST", {
        decision,
        ...(reason.trim() ? { reason: reason.trim() } : {}),
      });
      const updated = readApproval(body) ?? readApproval(body && typeof body === "object" ? (body as { approval?: unknown }).approval : undefined);
      setApproval(updated ?? { ...approval, status: decision === "approve" ? "approved" : "denied", decisionReason: reason.trim() || undefined });
      onResolved();
    } catch (cause) {
      if (errorStatus(cause) === 409) {
        await load().catch(() => undefined);
        setError("This approval is no longer pending.");
      } else {
        setError(errorMessage(cause));
      }
    } finally {
      setBusy("");
    }
  }

  if (!approval) return error && expectsApproval ? <Alert variant="destructive"><AlertTitle>{error}</AlertTitle></Alert> : null;

  const preview = approvalPreviewText(approval.argumentsPreview);
  const truncated = truncatedArguments(approval.argumentsPreview);
  const done = resolved.has(approval.status ?? "");

  return (
    <Confirmation
      title={<span className="min-w-0 wrap-anywhere">{approval.connectorSlug || "Connector"} · {approval.toolName || "tool"}</span>}
      description={done ? undefined : seconds === undefined ? "Approve this tool call to continue." : seconds > 0 ? `${seconds}s left to approve` : "Approval window ended"}
      actions={done ? <StatusBadge status={approval.status} /> : (
        <>
          <Button type="button" size="sm" variant="outline" disabled={Boolean(busy) || expired} onClick={() => void decide("deny")}>{busy === "deny" ? "Denying…" : "Deny"}</Button>
          <Button type="button" size="sm" disabled={Boolean(busy) || expired} onClick={() => void decide("approve")}>{busy === "approve" ? "Approving…" : "Approve"}</Button>
        </>
      )}
    >
      <div className="flex min-w-0 flex-col gap-2">
        {truncated !== undefined ? (
          <p className="text-xs text-muted-foreground">Arguments truncated ({truncated} bytes).</p>
        ) : preview ? (
          <CodeBlock size="sm"><CodeBlockContent wrap className="max-h-64">{preview}</CodeBlockContent></CodeBlock>
        ) : null}
        {approval.argumentsDigest && (
          <Collapsible>
            <CollapsibleTrigger render={<Button type="button" variant="ghost" size="sm" className="h-auto px-0" />}>Argument digest</CollapsibleTrigger>
            <CollapsibleContent className="pt-1 font-mono text-xs wrap-anywhere">{approval.argumentsDigest}</CollapsibleContent>
          </Collapsible>
        )}
        {!done && (
          <Field>
            <FieldLabel htmlFor={`approval-reason-${approval.id}`}>Reason (optional)</FieldLabel>
            <Input id={`approval-reason-${approval.id}`} value={reason} maxLength={512} disabled={Boolean(busy) || expired} onChange={(event) => setReason(event.target.value)} />
          </Field>
        )}
        {done && (approval.decisionBy || approval.decisionReason) && (
          <p className="text-xs text-muted-foreground wrap-anywhere">{[approval.decisionBy, approval.decisionReason].filter(Boolean).join(" · ")}</p>
        )}
        {error && <Alert variant="destructive"><AlertTitle>{error}</AlertTitle></Alert>}
      </div>
    </Confirmation>
  );
}

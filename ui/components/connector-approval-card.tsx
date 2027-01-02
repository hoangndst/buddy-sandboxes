"use client";

import { useEffect, useState } from "react";
import { CaretLeftIcon, CaretRightIcon } from "@phosphor-icons/react";
import { ConnectorIcon } from "@/components/connector-icon";
import { StatusBadge } from "@/components/status-badge";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { apiGet, apiSend, errorMessage, errorStatus } from "@/lib/api-client";
import {
  alwaysAllowScope,
  approvalArgumentRows,
  approvalExpiryLabel,
  approvalList,
  approvalClockExpired,
  approvalPreviewEmpty,
  approvalTitle,
  approvalsForExecution,
  approvalsForThread,
  canReissueApproval,
  isExpiredApproval,
  isPendingApproval,
  readApproval,
  truncatedArguments,
  type ApprovalDecision,
  type ConnectorApproval,
} from "@/lib/connector-approvals";
import { useVisiblePoll } from "@/hooks/use-visible-poll";

const pollMs = 45_000;

export function ApprovalCardView({
  approval,
  now,
  busy = "",
  error = "",
  index = 0,
  count = 1,
  onPrevious,
  onNext,
  onDecide,
  onReissue,
}: {
  approval: ConnectorApproval;
  now: number;
  busy?: string;
  error?: string;
  index?: number;
  count?: number;
  onPrevious?: () => void;
  onNext?: () => void;
  onDecide?: (decision: ApprovalDecision) => void;
  onReissue?: () => void;
}) {
  const pending = isPendingApproval(approval);
  const rows = approvalArgumentRows(approval.argumentsPreview);
  const truncated = truncatedArguments(approval.argumentsPreview);
  const previewEmpty = approvalPreviewEmpty(approval.argumentsPreview);
  const clockExpired = pending && approvalClockExpired(approval, now);
  const canDecide = pending && !clockExpired && onDecide;
  const showReissue = canReissueApproval(approval) && Boolean(onReissue);
  const expiry = pending ? approvalExpiryLabel(approval.expiresAt, now) : "";
  const origin = approval.threadTitle?.trim() ? `From thread "${approval.threadTitle.trim()}"` : "";
  const showStepper = (pending || isExpiredApproval(approval)) && count > 1;

  return (
    <Card size="sm" className="min-w-0 max-w-full gap-3" data-approval-card={approval.id} data-approval-status={approval.status ?? "pending"}>
      <CardHeader className="gap-2">
        <div className="flex min-w-0 items-start gap-2.5">
          <ConnectorIcon iconKey={approval.connectorIconKey} iconUrl={approval.connectorIconUrl} className="mt-0.5" />
          <div className="min-w-0 flex-1">
            <CardTitle className="text-sm leading-snug wrap-anywhere">{approvalTitle(approval)}</CardTitle>
            {origin ? <p className="mt-1 text-xs text-muted-foreground wrap-anywhere">{origin}</p> : null}
            {expiry ? <p className="mt-1 text-xs text-muted-foreground">{expiry}</p> : null}
            {!pending ? (
              <div className="mt-1">
                <StatusBadge status={approval.status} />
              </div>
            ) : null}
          </div>
          {showStepper ? (
            <div className="flex shrink-0 items-center gap-1">
              <Button type="button" variant="ghost" size="icon-xs" aria-label="Previous approval" disabled={index === 0 || Boolean(busy)} onClick={onPrevious}>
                <CaretLeftIcon aria-hidden="true" />
              </Button>
              <span className="text-xs text-muted-foreground tabular-nums">{index + 1} of {count}</span>
              <Button type="button" variant="ghost" size="icon-xs" aria-label="Next approval" disabled={index >= count - 1 || Boolean(busy)} onClick={onNext}>
                <CaretRightIcon aria-hidden="true" />
              </Button>
            </div>
          ) : null}
        </div>
      </CardHeader>
      <CardContent className="flex min-w-0 flex-col gap-2">
        {truncated !== undefined ? (
          <Alert>
            <AlertTitle>Arguments truncated ({truncated} bytes).</AlertTitle>
          </Alert>
        ) : rows && rows.length > 0 ? (
          <dl className="flex min-w-0 flex-col gap-2 rounded-md bg-muted/50 px-3 py-2">
            {rows.map((row) => (
              <div key={row.label} className="min-w-0">
                <dt className="text-xs text-muted-foreground wrap-anywhere">{row.label}</dt>
                <dd className="text-sm wrap-anywhere whitespace-pre-wrap">{row.value}</dd>
              </div>
            ))}
          </dl>
        ) : previewEmpty ? null : (
          <p className="rounded-md bg-muted/50 px-3 py-2 text-xs text-muted-foreground">No arguments</p>
        )}
        {approval.argumentsDigest && !previewEmpty ? (
          <Collapsible>
            <CollapsibleTrigger render={<Button type="button" variant="ghost" size="sm" className="h-auto px-0" />}>Argument digest</CollapsibleTrigger>
            <CollapsibleContent className="pt-1 font-mono text-xs wrap-anywhere">{approval.argumentsDigest}</CollapsibleContent>
          </Collapsible>
        ) : null}
        {!pending && (approval.decisionBy || approval.decisionReason) ? (
          <p className="text-xs text-muted-foreground wrap-anywhere">
            {[approval.decisionBy, approval.decisionReason].filter(Boolean).join(", ")}
          </p>
        ) : null}
        {error ? <Alert variant="destructive"><AlertTitle>{error}</AlertTitle></Alert> : null}
      </CardContent>
      {canDecide ? (
        <CardFooter className="flex flex-wrap items-center gap-2">
          <Button type="button" size="sm" disabled={Boolean(busy)} onClick={() => canDecide("allow_once")}>
            {busy === "allow_once" ? "Allowing…" : "Allow once"}
          </Button>
          <Button type="button" size="sm" variant="secondary" disabled={Boolean(busy)} onClick={() => canDecide("always_allow")}>
            {busy === "always_allow" ? "Saving…" : "Always allow"}
          </Button>
          <Button type="button" size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => canDecide("deny")}>
            {busy === "deny" ? "Denying…" : "Deny"}
          </Button>
        </CardFooter>
      ) : null}
      {showReissue ? (
        <CardFooter>
          <Button type="button" size="sm" variant="outline" disabled={Boolean(busy)} data-reissue={approval.id} onClick={onReissue}>
            {busy === "reissue" ? "Requesting…" : "Request fresh approval"}
          </Button>
        </CardFooter>
      ) : null}
    </Card>
  );
}

export function ConnectorApprovalCard({
  namespace,
  threadId,
  executionId,
  onResolved,
}: {
  namespace?: string;
  threadId?: string;
  executionId?: string;
  onResolved?: () => void;
}) {
  const [space, setSpace] = useState(namespace?.trim() ?? "");
  const [approvals, setApprovals] = useState<ConnectorApproval[]>([]);
  const [index, setIndex] = useState(0);
  const [busy, setBusy] = useState<ApprovalDecision | "">("");
  const [error, setError] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const scopeKey = `${space}\n${threadId ?? ""}\n${executionId ?? ""}`;

  async function load(signal?: AbortSignal) {
    let nextSpace = space || namespace?.trim() || "";
    if (!nextSpace && executionId) {
      const execution = await apiGet<{ namespace?: string }>(`executions/${encodeURIComponent(executionId)}`, signal);
      nextSpace = execution.namespace?.trim() ?? "";
    }
    if (!nextSpace) return;
    if (nextSpace !== space) setSpace(nextSpace);
    const pendingBody = await apiGet<unknown>(`namespaces/${encodeURIComponent(nextSpace)}/connector-approvals?status=pending&limit=50`, signal);
    const pendingRows = approvalList(pendingBody);
    const next = threadId ? approvalsForThread(pendingRows, threadId) : executionId ? approvalsForExecution(pendingRows, executionId) : [];
    setApprovals(next);
    setIndex((current) => (next.length ? Math.min(current, next.length - 1) : 0));
    setLoaded(true);
    setError("");
  }

  useEffect(() => {
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void load(controller.signal).catch((cause) => {
        if (!controller.signal.aborted) {
          setLoaded(true);
          setError(errorMessage(cause));
        }
      });
    }, 0);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
    // Scope is represented by scopeKey.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [scopeKey]);

  useVisiblePoll(() => load().catch((cause) => setError(errorMessage(cause))), space ? pollMs : null);

  useEffect(() => {
    if (!space) return;
    const refresh = () => {
      void load().catch((cause) => setError(errorMessage(cause)));
    };
    const source = new EventSource(`/api/gateway/namespaces/${encodeURIComponent(space)}/connector-approvals/stream`);
    source.addEventListener("approval", refresh);
    source.addEventListener("expired", refresh);
    window.addEventListener("focus", refresh);
    return () => {
      source.removeEventListener("approval", refresh);
      source.removeEventListener("expired", refresh);
      source.close();
      window.removeEventListener("focus", refresh);
    };
    // load closes over the current scope.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [space, threadId, executionId]);

  const approval = approvals[index];
  const clockExpired = approval ? isPendingApproval(approval) && approvalClockExpired(approval, now) : false;

  useEffect(() => {
    if (!approvals.length) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [approvals.length]);

  useEffect(() => {
    if (!clockExpired) return;
    const timer = window.setTimeout(() => {
      void load().catch((cause) => setError(errorMessage(cause)));
    }, 0);
    return () => window.clearTimeout(timer);
    // Refresh once the countdown hits 0 so an expired status can leave the chat.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [clockExpired, approval?.id]);

  async function decide(decision: ApprovalDecision) {
    if (!approval || !space || busy || clockExpired) return;
    setBusy(decision);
    setError("");
    try {
      const body = await apiSend<unknown>(`namespaces/${encodeURIComponent(space)}/connector-approvals/${encodeURIComponent(approval.id)}/decision`, "POST", {
        decision,
        ...(decision === "always_allow" ? { grantScope: alwaysAllowScope(approval) } : {}),
      });
      readApproval(body);
      await load();
      onResolved?.();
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

  if (!approval) {
    return error && loaded ? <Alert variant="destructive"><AlertTitle>{error}</AlertTitle></Alert> : null;
  }

  return (
    <ApprovalCardView
      approval={approval}
      now={now}
      busy={busy}
      error={error}
      index={index}
      count={approvals.length}
      onPrevious={() => setIndex((current) => Math.max(0, current - 1))}
      onNext={() => setIndex((current) => Math.min(approvals.length - 1, current + 1))}
      onDecide={(decision) => void decide(decision)}
    />
  );
}

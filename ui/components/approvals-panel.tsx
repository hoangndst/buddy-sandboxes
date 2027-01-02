"use client";

import { useEffect, useState, type ReactNode } from "react";
import { CaretDownIcon, XIcon } from "@phosphor-icons/react";
import { ConnectorIcon } from "@/components/connector-icon";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Item, ItemActions, ItemContent, ItemDescription, ItemFooter, ItemGroup, ItemMedia, ItemSeparator, ItemTitle } from "@/components/ui/item";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { apiGet, apiSend, errorMessage, errorStatus } from "@/lib/api-client";
import {
  alwaysAllowScope,
  approvalArgumentRows,
  approvalClockExpired,
  approvalExpiryLabel,
  approvalHistoryStatus,
  approvalList,
  approvalNextCursor,
  approvalPreviewEmpty,
  approvalTitle,
  canReissueApproval,
  grantList,
  grantScopeLine,
  grantTitle,
  isExpiredApproval,
  isPendingApproval,
  readApproval,
  resolvedApprovals,
  truncatedArguments,
  type ApprovalDecision,
  type ConnectorApproval,
  type ConnectorGrant,
} from "@/lib/connector-approvals";
import { useVisiblePoll } from "@/hooks/use-visible-poll";
import { formatRelativeTime } from "@/lib/relative-time";
import { cn } from "@/lib/utils";

const pollMs = 45_000;
const pageSize = 20;

function approvalPath(namespace: string, query: string) {
  return `namespaces/${encodeURIComponent(namespace)}/connector-approvals?${query}`;
}

function withAgent(query: URLSearchParams, agentId?: string) {
  const id = agentId?.trim() ?? "";
  if (id) query.set("agentId", id);
  return query;
}

export function usePendingApprovalCount(namespace?: string, agentId?: string) {
  const space = namespace?.trim() ?? "";
  const agent = agentId?.trim() ?? "";
  const [count, setCount] = useState(0);

  async function load(signal?: AbortSignal) {
    if (!space) return;
    const query = withAgent(new URLSearchParams({ status: "pending", limit: String(pageSize) }), agent);
    const body = await apiGet<unknown>(approvalPath(space, query.toString()), signal);
    setCount(approvalList(body).filter((approval) => isPendingApproval(approval) && !isExpiredApproval(approval)).length);
  }

  useEffect(() => {
    if (!space) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void load(controller.signal).catch(() => undefined);
    }, 0);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
    // load closes over space.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [space, agent]);

  useVisiblePoll(() => load().catch(() => undefined), space ? pollMs : null);

  useEffect(() => {
    if (!space) return;
    const refresh = () => {
      void load().catch(() => undefined);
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
    // load closes over space.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [space, agent]);

  return count;
}

export function ApprovalsBadge({ count }: { count: number }) {
  if (count <= 0) return null;
  return (
    <Badge
      variant="default"
      data-approvals-badge={count}
      className="ml-0.5 h-3.5 min-w-3.5 px-1 py-0 text-[0.5625rem] leading-none"
    >
      {count > 99 ? "99+" : count}
    </Badge>
  );
}

export function ApprovalsPanel({
  namespace,
  agentId,
  canRevoke,
  onClose,
  onChanged,
  embedded = false,
  stacked = false,
}: {
  namespace?: string;
  agentId?: string;
  canRevoke: boolean;
  onClose?: () => void;
  onChanged?: () => void;
  embedded?: boolean;
  stacked?: boolean;
}) {
  const space = namespace?.trim() ?? "";
  const agent = agentId?.trim() ?? "";
  const [tab, setTab] = useState("needs");
  const [pending, setPending] = useState<ConnectorApproval[]>([]);
  const [pendingCursor, setPendingCursor] = useState("");
  const [history, setHistory] = useState<ConnectorApproval[]>([]);
  const [historyCursor, setHistoryCursor] = useState("");
  const [historyOpen, setHistoryOpen] = useState(false);
  const [grants, setGrants] = useState<ConnectorGrant[]>([]);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [now, setNow] = useState(() => Date.now());
  const [loadingMore, setLoadingMore] = useState("");

  async function loadPending(signal?: AbortSignal, cursor = "") {
    if (!space) return;
    const query = withAgent(new URLSearchParams({ status: "pending", limit: String(pageSize) }), agent);
    if (cursor) query.set("cursor", cursor);
    const body = await apiGet<unknown>(approvalPath(space, query.toString()), signal);
    const listed = approvalList(body);
    const rows = listed.filter((approval) => isPendingApproval(approval) && !isExpiredApproval(approval));
    setPending((current) => (cursor ? [...current, ...rows.filter((row) => !current.some((item) => item.id === row.id))] : rows));
    if (!cursor && listed.some(isExpiredApproval)) {
      setHistoryOpen(true);
    }
    setPendingCursor(approvalNextCursor(body));
  }

  async function loadHistory(signal?: AbortSignal, cursor = "") {
    if (!space) return;
    const query = withAgent(new URLSearchParams({ limit: String(pageSize) }), agent);
    if (cursor) query.set("cursor", cursor);
    const body = await apiGet<unknown>(approvalPath(space, query.toString()), signal);
    const rows = resolvedApprovals(approvalList(body));
    setHistory((current) => (cursor ? [...current, ...rows.filter((row) => !current.some((item) => item.id === row.id))] : rows));
    setHistoryCursor(approvalNextCursor(body));
    setHistoryOpen(true);
  }

  async function loadGrants(signal?: AbortSignal) {
    if (!space) return;
    const query = withAgent(new URLSearchParams({ includeRevoked: "false", limit: "50" }), agent);
    const body = await apiGet<unknown>(`namespaces/${encodeURIComponent(space)}/connector-grants?${query}`, signal);
    setGrants(grantList(body));
  }

  async function refresh(signal?: AbortSignal) {
    await loadPending(signal);
    if (stacked || historyOpen || tab === "history") await loadHistory(signal);
    if (stacked || tab === "grants") await loadGrants(signal);
    setError("");
  }

  useEffect(() => {
    if (!space) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void refresh(controller.signal).catch((cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause));
      });
    }, 0);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
    // refresh closes over space and the open tab.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [space, agent, tab, stacked]);

  useVisiblePoll(() => refresh().catch((cause) => setError(errorMessage(cause))), space ? pollMs : null);

  useEffect(() => {
    if (!space) return;
    const reload = () => {
      void refresh().catch((cause) => setError(errorMessage(cause)));
    };
    const source = new EventSource(`/api/gateway/namespaces/${encodeURIComponent(space)}/connector-approvals/stream`);
    source.addEventListener("approval", reload);
    source.addEventListener("expired", reload);
    window.addEventListener("focus", reload);
    return () => {
      source.removeEventListener("approval", reload);
      source.removeEventListener("expired", reload);
      source.close();
      window.removeEventListener("focus", reload);
    };
    // refresh closes over space and the open tab.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [space, agent, tab, historyOpen, stacked]);

  useEffect(() => {
    if (!pending.length) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [pending.length]);

  const countdownExpired = pending.some((approval) => isPendingApproval(approval) && approvalClockExpired(approval, now));

  useEffect(() => {
    if (!countdownExpired) return;
    const timer = window.setTimeout(() => {
      void refresh().catch((cause) => setError(errorMessage(cause)));
    }, 0);
    return () => window.clearTimeout(timer);
    // Refresh when a waiting card's countdown hits 0 so an expired status can move to history.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [countdownExpired]);

  async function decide(approval: ConnectorApproval, decision: ApprovalDecision) {
    if (!space || busy) return;
    setBusy(`${approval.id}:${decision}`);
    setError("");
    try {
      const body = await apiSend<unknown>(`namespaces/${encodeURIComponent(space)}/connector-approvals/${encodeURIComponent(approval.id)}/decision`, "POST", {
        decision,
        ...(decision === "always_allow" ? { grantScope: alwaysAllowScope(approval) } : {}),
      });
      readApproval(body);
      await refresh();
      onChanged?.();
    } catch (cause) {
      if (errorStatus(cause) === 409) {
        await refresh().catch(() => undefined);
        setError("This approval is no longer pending.");
      } else {
        setError(errorMessage(cause));
      }
    } finally {
      setBusy("");
    }
  }

  async function reissue(approval: ConnectorApproval) {
    const approvalId = approval.id.trim();
    if (!space || busy || !approvalId || approvalId.startsWith("capr_")) return;
    if (!canReissueApproval(approval)) return;
    setBusy(`${approvalId}:reissue`);
    setError("");
    try {
      const body = await apiSend<unknown>(`namespaces/${encodeURIComponent(space)}/connector-approvals/${encodeURIComponent(approvalId)}/reissue`, "POST");
      readApproval(body);
      await refresh();
      setTab("needs");
      onChanged?.();
    } catch (cause) {
      if (errorStatus(cause) === 409) {
        await refresh().catch(() => undefined);
        setError("This approval cannot be requested again.");
      } else {
        setError(errorMessage(cause));
      }
    } finally {
      setBusy("");
    }
  }

  async function revoke(grant: ConnectorGrant) {
    if (!space || !canRevoke || busy) return;
    setBusy(`${grant.id}:revoke`);
    setError("");
    try {
      await apiSend(`namespaces/${encodeURIComponent(space)}/connector-grants/${encodeURIComponent(grant.id)}`, "DELETE");
      await loadGrants();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy("");
    }
  }

  const pendingRows = pending.length ? (
    <ItemGroup className="gap-0" data-approval-needs="">
      {pending.map((approval) => {
        const when = formatRelativeTime(approval.createdAt);
        const expiry = approvalExpiryLabel(approval.expiresAt, now);
        const statusLine = expiry || (when ? `Waiting, ${when}` : "Waiting");
        const rowBusy = busy.startsWith(`${approval.id}:`) ? busy.slice(approval.id.length + 1) : "";
        const clockExpired = approvalClockExpired(approval, now);
        return (
          <ApprovalListRow
            key={approval.id}
            iconKey={approval.connectorIconKey}
            iconUrl={approval.connectorIconUrl}
            title={approvalTitle(approval)}
            statusLine={statusLine}
            defaultOpen
            details={<ApprovalArguments approval={approval} />}
          >
            {!clockExpired ? (
              <ItemActions className="flex-wrap pt-2">
                <Button type="button" size="sm" disabled={Boolean(busy)} onClick={() => void decide(approval, "allow_once")}>
                  {rowBusy === "allow_once" ? "Allowing…" : "Allow once"}
                </Button>
                <Button type="button" size="sm" variant="secondary" disabled={Boolean(busy)} onClick={() => void decide(approval, "always_allow")}>
                  {rowBusy === "always_allow" ? "Saving…" : "Always allow"}
                </Button>
                <Button type="button" size="sm" variant="outline" disabled={Boolean(busy)} onClick={() => void decide(approval, "deny")}>
                  {rowBusy === "deny" ? "Denying…" : "Deny"}
                </Button>
              </ItemActions>
            ) : null}
          </ApprovalListRow>
        );
      })}
    </ItemGroup>
  ) : null;

  const historyRows = (
    history.length ? (
      <ItemGroup className="gap-0" data-approval-history="">
        {history.map((approval) => {
          const when = formatRelativeTime(approval.resolvedAt || approval.createdAt);
          const label = approvalHistoryStatus(approval);
          const details = historyDetails(approval);
          return (
            <ApprovalListRow
              key={approval.id}
              iconKey={approval.connectorIconKey}
              iconUrl={approval.connectorIconUrl}
              title={approvalTitle(approval)}
              statusLine={when ? `${label}, ${when}` : label}
              details={details}
              action={canReissueApproval(approval) ? (
                <Button type="button" size="sm" variant="outline" className="mt-2" disabled={Boolean(busy)} data-reissue={approval.id} onClick={() => void reissue(approval)}>
                  {busy === `${approval.id}:reissue` ? "Requesting…" : "Request fresh approval"}
                </Button>
              ) : null}
            />
          );
        })}
        {historyCursor ? (
          <Button type="button" variant="outline" size="sm" className="mt-2" disabled={loadingMore === "history"} onClick={() => {
            setLoadingMore("history");
            void loadHistory(undefined, historyCursor).catch((cause) => setError(errorMessage(cause))).finally(() => setLoadingMore(""));
          }}>
            {loadingMore === "history" ? "Loading…" : "Load more"}
          </Button>
        ) : null}
      </ItemGroup>
    ) : (
      <Empty className="border-0 py-6">
        <EmptyHeader>
          <EmptyTitle>No approval history</EmptyTitle>
          <EmptyDescription>Resolved approvals show up here.</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  );

  const grantRows = grants.length ? (
    <ItemGroup className="gap-0" data-standing-grants="">
      {grants.map((grant, index) => {
        const when = formatRelativeTime(grant.createdAt);
        const scope = grantScopeLine(grant);
        return (
          <div key={grant.id} data-grant-row={grant.id}>
            {index > 0 ? <ItemSeparator className="my-0" /> : null}
            <Item size="sm" className="items-start rounded-none px-0">
              <ItemMedia>
                <ConnectorIcon iconKey={grant.connectorIconKey} iconUrl={grant.connectorIconUrl} size="sm" />
              </ItemMedia>
              <ItemContent className="min-w-0 gap-0.5">
                <ItemTitle className="line-clamp-none w-full text-sm wrap-anywhere">{grantTitle(grant)}</ItemTitle>
                <ItemDescription>{when ? `${scope}, ${when}` : scope}</ItemDescription>
              </ItemContent>
              {canRevoke ? (
                <ItemActions>
                  <Button type="button" variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => void revoke(grant)}>
                    {busy === `${grant.id}:revoke` ? "Revoking…" : "Revoke"}
                  </Button>
                </ItemActions>
              ) : null}
            </Item>
          </div>
        );
      })}
    </ItemGroup>
  ) : null;

  if (stacked) {
    return (
      <section data-approvals-panel="" data-approvals-stacked="" className="flex min-h-0 min-w-0 flex-col gap-4 p-3">
        {error ? <Alert variant="destructive"><AlertTitle>{error}</AlertTitle></Alert> : null}
        <div className="flex flex-col gap-1">
          <h3 className="text-sm font-medium">Needs review</h3>
          {pendingRows ?? <p className="text-xs text-muted-foreground">No approvals waiting</p>}
          {pendingCursor ? (
            <Button type="button" variant="outline" size="sm" disabled={loadingMore === "pending"} onClick={() => {
              setLoadingMore("pending");
              void loadPending(undefined, pendingCursor).catch((cause) => setError(errorMessage(cause))).finally(() => setLoadingMore(""));
            }}>
              {loadingMore === "pending" ? "Loading…" : "Load more"}
            </Button>
          ) : null}
        </div>
        <div className="flex flex-col gap-1">
          <h3 className="text-sm font-medium">Approvals history</h3>
          {historyRows}
        </div>
        <div className="flex flex-col gap-1">
          <h3 className="text-sm font-medium">Standing grants</h3>
          {grantRows ?? <p className="text-xs text-muted-foreground">No standing grants</p>}
        </div>
      </section>
    );
  }

  return (
    <section data-approvals-panel="" className={embedded ? "flex min-h-0 min-w-0 flex-col overflow-hidden bg-background" : "flex h-full min-h-0 min-w-0 flex-col overflow-hidden rounded-lg border bg-background"}>
      {embedded ? (
        <h2 className="px-3 pt-3 text-sm font-medium">Approvals</h2>
      ) : (
        <header className="flex shrink-0 items-center justify-between gap-2 border-b px-3 py-2">
          <h2 className="text-sm font-medium">Approvals</h2>
          {onClose ? (
            <Button type="button" variant="ghost" size="icon-sm" aria-label="Close approvals" onClick={onClose}>
              <XIcon aria-hidden="true" />
            </Button>
          ) : null}
        </header>
      )}
      <Tabs value={tab} onValueChange={setTab} className="flex min-h-0 flex-1 flex-col gap-0">
        <div className="shrink-0 overflow-x-auto border-b px-3 py-2">
          <TabsList className="w-full min-w-max sm:min-w-0">
            <TabsTrigger value="needs">Needs review</TabsTrigger>
            <TabsTrigger value="history">History</TabsTrigger>
            <TabsTrigger value="grants">Grants</TabsTrigger>
          </TabsList>
        </div>
        {error ? (
          <div className="px-3 pt-3">
            <Alert variant="destructive"><AlertTitle>{error}</AlertTitle></Alert>
          </div>
        ) : null}
        <TabsContent value="needs" className="min-h-0 overflow-auto p-3">
          {pending.length ? (
            <div className="flex flex-col">
              {pendingRows}
              {pendingCursor ? (
                <Button type="button" variant="outline" size="sm" disabled={loadingMore === "pending"} onClick={() => {
                  setLoadingMore("pending");
                  void loadPending(undefined, pendingCursor).catch((cause) => setError(errorMessage(cause))).finally(() => setLoadingMore(""));
                }}>
                  {loadingMore === "pending" ? "Loading…" : "Load more"}
                </Button>
              ) : null}
            </div>
          ) : (
            <Empty className="border-0 py-8">
              <EmptyHeader>
                <EmptyTitle>No approvals waiting</EmptyTitle>
                <EmptyDescription>Pending tool approvals for this namespace show up here.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}
        </TabsContent>
        <TabsContent value="history" className="min-h-0 overflow-auto p-3">
          {history.length ? (
            historyRows
          ) : (
            <Empty className="border-0 py-8">
              <EmptyHeader>
                <EmptyTitle>No approval history</EmptyTitle>
                <EmptyDescription>Resolved approvals show up here.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}
        </TabsContent>
        <TabsContent value="grants" className="min-h-0 overflow-auto p-3">
          {grants.length ? (
            grantRows
          ) : (
            <Empty className="border-0 py-8" data-standing-grants="">
              <EmptyHeader>
                <EmptyTitle>No standing grants</EmptyTitle>
                <EmptyDescription>Always allow creates a grant for a connector tool.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          )}
        </TabsContent>
      </Tabs>
    </section>
  );
}

function historyDetails(approval: ConnectorApproval) {
  const origin = approval.threadTitle?.trim();
  const reason = approval.decisionReason?.trim();
  const humanReason = reason && !/^[a-z0-9_]+$/.test(reason) ? reason : "";
  return (
    <ItemContent className="gap-1">
      {origin ? <ItemDescription>From thread {origin}</ItemDescription> : null}
      <ApprovalArguments approval={approval} />
      {humanReason ? <ItemDescription>{humanReason}</ItemDescription> : null}
      {!origin && !humanReason && approvalPreviewEmpty(approval.argumentsPreview) ? (
        <ItemDescription>{approval.connectorDisplayName || approval.connectorSlug || "Connector"}</ItemDescription>
      ) : null}
    </ItemContent>
  );
}

function ApprovalArguments({ approval }: { approval: ConnectorApproval }) {
  const previewEmpty = approvalPreviewEmpty(approval.argumentsPreview);
  const rows = approvalArgumentRows(approval.argumentsPreview);
  const truncated = truncatedArguments(approval.argumentsPreview);
  if (truncated !== undefined) {
    return <ItemDescription>Arguments truncated ({truncated} bytes).</ItemDescription>;
  }
  if (previewEmpty || !rows?.length) return null;
  return (
    <ItemGroup className="gap-1">
      {rows.map((row) => (
        <Item key={row.label} size="xs" className="items-start rounded-md bg-muted/50 px-2 py-1.5">
          <ItemContent className="gap-0.5">
            <ItemDescription>{row.label}</ItemDescription>
            <ItemTitle className="line-clamp-none w-full text-sm font-normal wrap-anywhere whitespace-pre-wrap">{row.value}</ItemTitle>
          </ItemContent>
        </Item>
      ))}
    </ItemGroup>
  );
}

function ApprovalListRow({
  iconKey,
  iconUrl,
  title,
  statusLine,
  details,
  action,
  defaultOpen = false,
  children,
}: {
  iconKey?: string;
  iconUrl?: string;
  title: string;
  statusLine: string;
  details?: ReactNode;
  action?: ReactNode;
  defaultOpen?: boolean;
  children?: ReactNode;
}) {
  const [open, setOpen] = useState(defaultOpen);
  const expandable = Boolean(details || children);
  const summary = (
    <ItemContent className="min-w-0 gap-0.5">
      <ItemTitle className="line-clamp-none w-full text-sm wrap-anywhere">{title}</ItemTitle>
      <ItemDescription>{statusLine}</ItemDescription>
    </ItemContent>
  );

  return (
    <Collapsible open={open} onOpenChange={setOpen} data-approval-row="">
      <Item size="sm" className="items-start rounded-none px-0">
        <ItemMedia>
          <ConnectorIcon iconKey={iconKey} iconUrl={iconUrl} size="sm" />
        </ItemMedia>
        {expandable ? (
          <CollapsibleTrigger className="min-w-0 flex-1 text-left">
            {summary}
          </CollapsibleTrigger>
        ) : summary}
        {expandable ? (
          <ItemActions>
            <CollapsibleTrigger render={<Button type="button" variant="ghost" size="icon-sm" aria-label={open ? "Hide approval details" : "Show approval details"} />}>
              <CaretDownIcon aria-hidden="true" className={cn("transition-transform", open && "rotate-180")} />
            </CollapsibleTrigger>
          </ItemActions>
        ) : null}
        {action ? <ItemFooter>{action}</ItemFooter> : null}
      </Item>
      {expandable ? (
        <CollapsibleContent>
          <ItemFooter className="items-start pb-2 pl-8">
            {details}
            {children}
          </ItemFooter>
        </CollapsibleContent>
      ) : null}
      <ItemSeparator className="my-0" />
    </Collapsible>
  );
}

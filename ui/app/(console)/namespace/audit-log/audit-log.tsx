"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { TableSkeleton } from "@/components/loading-content";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { toast } from "@/components/ui/toast";

type NamespaceAuditEvent = {
  eventId: string;
  occurredAt: string;
  actorUserId?: string;
  actorDisplayName?: string;
  actorEmail?: string;
  actorType: string;
  action: string;
  outcome: "succeeded" | "denied" | "failed" | string;
  statusCode: number;
  resourceType: string;
  resourceId?: string;
  resourceName?: string;
};

type AuditPage = {
  items?: NamespaceAuditEvent[];
  nextCursor?: string;
  hasMore?: boolean;
};

const ALL_VALUE = "__all__";

export function AuditLog({ namespace }: { namespace: string }) {
  const [items, setItems] = useState<NamespaceAuditEvent[] | null>();
  const [nextCursor, setNextCursor] = useState("");
  const [hasMore, setHasMore] = useState(false);
  const [resourceType, setResourceType] = useState("");
  const [outcome, setOutcome] = useState("");
  const [loadingMore, setLoadingMore] = useState(false);
  const filterGenRef = useRef(0);

  const loadPage = useCallback(
    async (cursor: string) => {
      const gen = filterGenRef.current;
      const query = new URLSearchParams({ limit: "25" });
      if (resourceType) query.set("resourceType", resourceType);
      if (outcome) query.set("outcome", outcome);
      if (cursor) query.set("cursor", cursor);
      const response = await gatewayClientFetch(
        `/api/gateway/namespaces/${encodeURIComponent(namespace)}/audit?${query}`,
        { cache: "no-store" },
      );
      if (!response.ok) throw new Error(await readGatewayError(response));
      const page = (await response.json()) as AuditPage;
      if (gen !== filterGenRef.current) return;
      setItems((current) =>
        current ? [...current, ...(page.items ?? [])] : (page.items ?? []),
      );
      setNextCursor(page.nextCursor ?? "");
      setHasMore(Boolean(page.hasMore));
    },
    [namespace, outcome, resourceType],
  );

  useEffect(() => {
    const gen = ++filterGenRef.current;
    let active = true;
    const query = new URLSearchParams({ limit: "25" });
    if (resourceType) query.set("resourceType", resourceType);
    if (outcome) query.set("outcome", outcome);
    gatewayClientFetch(
      `/api/gateway/namespaces/${encodeURIComponent(namespace)}/audit?${query}`,
      { cache: "no-store" },
    )
      .then(async (response) => {
        if (!response.ok) throw new Error(await readGatewayError(response));
        return (await response.json()) as AuditPage;
      })
      .then((page) => {
        if (!active || gen !== filterGenRef.current) return;
        setItems(page.items ?? []);
        setNextCursor(page.nextCursor ?? "");
        setHasMore(Boolean(page.hasMore));
      })
      .catch((cause: unknown) => {
        if (!active || gen !== filterGenRef.current) return;
        setItems(null);
        toast.add({
          title: "Could not load audit log",
          description: cause instanceof Error ? cause.message : undefined,
          type: "error",
        });
      });
    return () => {
      active = false;
    };
  }, [namespace, outcome, resourceType]);

  async function handleLoadMore() {
    if (!nextCursor) return;
    setLoadingMore(true);
    try {
      await loadPage(nextCursor);
    } catch (cause) {
      toast.add({
        title: "Could not load more audit events",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setLoadingMore(false);
    }
  }

  const [search, setSearch] = useState("");
  const term = search.trim().toLowerCase();
  const matches =
    items?.filter((event) =>
      [
        event.actorDisplayName,
        event.actorEmail,
        event.actorUserId,
        event.actorType,
        event.action,
        event.resourceType,
        event.resourceName,
        event.resourceId,
        event.outcome,
      ]
        .join(" ")
        .toLowerCase()
        .includes(term),
    ) ?? [];

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex flex-wrap gap-2">
        <Input
          type="search"
          aria-label="Search loaded audit events"
          placeholder="Search loaded events by actor, action, or resource"
          className="w-full sm:max-w-sm"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
        <Select
          value={resourceType || ALL_VALUE}
          onValueChange={(next) => {
            setItems(undefined);
            setNextCursor("");
            setHasMore(false);
            setResourceType(next === ALL_VALUE ? "" : (next ?? ""));
          }}
        >
          <SelectTrigger className="w-36" aria-label="Filter by resource type">
            <SelectValue>{resourceType || "All resources"}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value={ALL_VALUE}>All resources</SelectItem>
              <SelectItem value="sandbox">Sandbox</SelectItem>
              <SelectItem value="session">Session</SelectItem>
              <SelectItem value="task">Task</SelectItem>
              <SelectItem value="agent">Agent</SelectItem>
              <SelectItem value="credential">Credential</SelectItem>
              <SelectItem value="git_credential">Git credential</SelectItem>
              <SelectItem value="member">Member</SelectItem>
              <SelectItem value="invitation">Invitation</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>
        <Select
          value={outcome || ALL_VALUE}
          onValueChange={(next) => {
            setItems(undefined);
            setNextCursor("");
            setHasMore(false);
            setOutcome(next === ALL_VALUE ? "" : (next ?? ""));
          }}
        >
          <SelectTrigger className="w-32" aria-label="Filter by outcome">
            <SelectValue>{outcome || "All outcomes"}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value={ALL_VALUE}>All outcomes</SelectItem>
              <SelectItem value="succeeded">Succeeded</SelectItem>
              <SelectItem value="denied">Denied</SelectItem>
              <SelectItem value="failed">Failed</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>

      {items === undefined ? (
        <TableSkeleton label="Loading audit log" />
      ) : items === null ? (
        <Button variant="outline" onClick={() => window.location.reload()}>
          Retry loading audit log
        </Button>
      ) : matches.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyTitle>
              {term || resourceType || outcome
                ? "No matching events"
                : "No audit events"}
            </EmptyTitle>
            <EmptyDescription>
              {term || resourceType || outcome
                ? "Try another search or change the filters."
                : "New namespace activity will appear here."}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="min-w-0 border">
          <Table className="min-w-[680px]">
            <TableHeader>
              <TableRow>
                <TableHead>Time</TableHead>
                <TableHead>Actor</TableHead>
                <TableHead>Action</TableHead>
                <TableHead>Resource</TableHead>
                <TableHead>Outcome</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {matches.map((item) => (
                <TableRow key={item.eventId}>
                  <TableCell className="whitespace-nowrap text-xs text-muted-foreground">
                    {new Date(item.occurredAt).toLocaleString()}
                  </TableCell>
                  <TableCell>
                    <span className="text-sm">
                      {item.actorDisplayName ||
                        item.actorEmail ||
                        item.actorUserId ||
                        "System"}
                    </span>
                    <span className="block font-mono text-xs text-muted-foreground">
                      {item.actorType}
                    </span>
                  </TableCell>
                  <TableCell className="font-mono text-xs">
                    {item.action}
                  </TableCell>
                  <TableCell className="max-w-xs font-mono text-xs wrap-anywhere whitespace-normal text-muted-foreground">
                    {item.resourceType}
                    {item.resourceId ? `/${item.resourceId}` : ""}
                  </TableCell>
                  <TableCell>
                    <Badge
                      variant={
                        item.outcome === "succeeded"
                          ? "secondary"
                          : "destructive"
                      }
                    >
                      {item.outcome}
                    </Badge>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      {hasMore && (
        <div className="flex justify-center">
          <Button
            variant="outline"
            size="sm"
            disabled={loadingMore}
            onClick={() => void handleLoadMore()}
          >
            {loadingMore ? "Loading…" : "Load more"}
          </Button>
        </div>
      )}
    </div>
  );
}

"use client";

import { useVisiblePoll } from "@/hooks/use-visible-poll";
import { useRouter } from "next/navigation";
import { Fragment, useEffect, useState } from "react";
import { flexRender, getCoreRowModel, useReactTable, type ColumnDef } from "@tanstack/react-table";
import { TableSkeleton } from "@/components/loading-content";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { LoadError } from "@/components/load-error";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { toast } from "@/components/ui/toast";
import { Switch } from "@/components/ui/switch";
import { Field, FieldLabel } from "@/components/ui/field";
import { ListMagnifyingGlassIcon, CaretDown, MagnifyingGlassIcon } from "@phosphor-icons/react";
import { CodeBlock, CodeBlockContent, CodeBlockCopyButton, CodeBlockHeader, CodeBlockTitle, CodeBlockActions } from "@/components/ui/code-block";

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
  total?: number;
};

const ALL_VALUE = "__all__";

const resourceLabels: Record<string, string> = {
  [ALL_VALUE]: "All resources",
  sandbox: "Sandbox",
  session: "Session",
  task: "Task",
  agent: "Agent",
  credential: "Credential",
  git_credential: "Git credential",
  member: "Member",
  invitation: "Invitation",
};

const outcomeLabels: Record<string, string> = {
  [ALL_VALUE]: "All outcomes",
  succeeded: "Succeeded",
  denied: "Denied",
  failed: "Failed",
};

const auditColumnVisibility: Record<string, string> = {
  occurredAt: "w-24 whitespace-nowrap sm:w-36 lg:w-44",
  actor: "hidden w-40 lg:table-cell",
  action: "w-full min-w-0 whitespace-normal",
  resource: "hidden min-w-0 whitespace-normal xl:table-cell xl:w-56",
  outcome: "w-24 whitespace-nowrap sm:w-28",
};

function auditColumnClass(id: string) {
  return auditColumnVisibility[id];
}

const columns: ColumnDef<NamespaceAuditEvent>[] = [
  {
    accessorKey: "occurredAt",
    header: "Time",
    cell: ({ row }) => {
      const occurredAt = new Date(row.original.occurredAt);
      return (
        <span className="block min-w-0" title={occurredAt.toLocaleString()}>
          <span className="hidden whitespace-nowrap lg:inline">{occurredAt.toLocaleString()}</span>
          <span className="flex flex-col lg:hidden">
            <span>{occurredAt.toLocaleDateString()}</span>
            <span className="text-muted-foreground">{occurredAt.toLocaleTimeString()}</span>
          </span>
        </span>
      );
    },
  },
  {
    id: "actor",
    header: "Actor",
    cell: ({ row: { original: item } }) => (
      <div className="min-w-0 max-w-52">
        <span className="block truncate" title={item.actorDisplayName || item.actorEmail || item.actorUserId || "System"}>
          {item.actorDisplayName || item.actorEmail || item.actorUserId || "System"}
        </span>
        <span className="block truncate text-muted-foreground">{item.actorType}</span>
      </div>
    ),
  },
  { accessorKey: "action", header: "Action", cell: ({ row }) => {
    const action = row.original.action;
    const parts = action.split(".");
    const resource = [row.original.resourceType, row.original.resourceId].filter(Boolean).join("/");
    return (
      <div className="min-w-0">
        <code className="block whitespace-normal" title={action}>
          {parts.map((part, index) => (
            <Fragment key={`${part}-${index}`}>
              {index > 0 ? "." : null}
              {part}
              {index < parts.length - 1 ? <wbr /> : null}
            </Fragment>
          ))}
        </code>
        {resource ? <code className="mt-0.5 block break-all text-muted-foreground xl:hidden" title={resource}>{resource}</code> : null}
      </div>
    );
  } },
  {
    id: "resource",
    header: "Resource",
    cell: ({ row: { original: item } }) => {
      const resource = [item.resourceType, item.resourceId].filter(Boolean).join("/");
      const parts = resource.split("/");
      return (
        <code className="block whitespace-normal break-all" title={resource}>
          {parts.map((part, index) => (
            <Fragment key={`${part}-${index}`}>
              {index > 0 ? "/" : null}
              {part}
              {index < parts.length - 1 ? <wbr /> : null}
            </Fragment>
          ))}
        </code>
      );
    },
  },
  {
    accessorKey: "outcome",
    header: "Outcome",
    cell: ({ row }) => (
      <Badge variant={row.original.outcome === "succeeded" ? "secondary" : "destructive"}>
        {outcomeLabels[row.original.outcome] ?? row.original.outcome}
      </Badge>
    ),
  },
];

// eventDetails returns the fields the API provides for one event, for the expandable detail view.
function eventDetails(item: NamespaceAuditEvent) {
  return {
    eventId: item.eventId,
    occurredAt: item.occurredAt,
    actor: {
      type: item.actorType,
      name: item.actorDisplayName || item.actorEmail || item.actorUserId || "System",
      userId: item.actorUserId || undefined,
    },
    action: item.action,
    resource: { type: item.resourceType, id: item.resourceId || undefined, name: item.resourceName || undefined },
    outcome: item.outcome,
    statusCode: item.statusCode,
  };
}

export function AuditLog({ namespace, namespaces }: {
  namespace: string;
  namespaces?: {value: string; label: string}[];
}) {
  "use no memo"; // TanStack Table v8 reads mutable table state during render.
  const router = useRouter();
  const [page, setPage] = useState<AuditPage | null>();
  const [cursors, setCursors] = useState([""]);
  const [pageSize, setPageSize] = useState(25);
  const [resourceType, setResourceType] = useState("");
  const [outcome, setOutcome] = useState("");
  const [search, setSearch] = useState("");
  const [appliedSearch, setAppliedSearch] = useState("");
  const [total, setTotal] = useState<number | null>(null);
  const [retry, setRetry] = useState(0);
  const [live, setLive] = useState(false);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const pageIndex = cursors.length - 1;
  const cursor = cursors[pageIndex];

  useEffect(() => {
    const trimmed = search.trim();
    if (!trimmed) return;
    const timer = setTimeout(() => {
      setAppliedSearch((current) => {
        if (current !== trimmed) {
          setPage(undefined);
          setCursors([""]);
        }
        return trimmed;
      });
    }, 250);
    return () => clearTimeout(timer);
  }, [search]);

  function navigate(history: string[]) {
    setPage(undefined);
    setCursors(history);
  }

  // Live mode refreshes the current page silently (no skeleton) every 15 seconds while the tab is visible.
  useVisiblePoll(() => setRetry((n) => n + 1), live ? 15000 : null);

  useEffect(() => {
    const controller = new AbortController();
    const query = new URLSearchParams({ limit: String(pageSize) });
    if (resourceType) query.set("resourceType", resourceType);
    if (outcome) query.set("outcome", outcome);
    if (appliedSearch) query.set("q", appliedSearch);
    if (cursor) {
      query.set("cursor", cursor);
    } else {
      query.set("includeTotal", "true");
    }
    gatewayClientFetch(`/api/gateway/namespaces/${encodeURIComponent(namespace)}/audit?${query}`, {
      cache: "no-store",
      signal: controller.signal,
    })
      .then(async (response) => {
        if (!response.ok) throw new Error(await readGatewayError(response));
        return (await response.json()) as AuditPage;
      })
      .then((data) => {
        if (controller.signal.aborted) return;
        setPage(data);
        if (typeof data.total === "number") {
          setTotal(data.total);
        } else if (!cursor) {
          setTotal(null);
        }
      })
      .catch((cause: unknown) => {
        if (controller.signal.aborted) return;
        setPage(null);
        toast.add({
          title: "Could not load audit log",
          description: cause instanceof Error ? cause.message : undefined,
          type: "error",
        });
      });
    return () => controller.abort();
  }, [namespace, resourceType, outcome, appliedSearch, pageSize, cursor, retry]);

  const matches = page?.items ?? [];
  const hasActiveFilter = Boolean(appliedSearch || search.trim() || resourceType || outcome);

  const table = useReactTable({
    data: matches,
    columns,
    getCoreRowModel: getCoreRowModel(),
    getRowId: (event) => event.eventId,
    manualPagination: true,
    state: { pagination: { pageIndex, pageSize } },
    pageCount: -1,
  });
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <div className="flex flex-wrap gap-2">
        {namespaces && (
          <Select value={namespace} items={namespaces} onValueChange={value => {
            if (value && value !== namespace) router.push(`/admin/audit-log?namespace=${encodeURIComponent(value)}`);
          }}>
            <SelectTrigger aria-label="Namespace" className="w-full sm:w-56">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {namespaces.map(item => (
                  <SelectItem key={item.value} value={item.value}>
                    <span className="flex min-w-0 flex-col">
                      <span>{item.label}</span>
                      {item.value !== item.label && <span className="text-muted-foreground">{item.value}</span>}
                    </span>
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        )}
        <form
          className="w-full sm:max-w-xs"
          onSubmit={(event) => {
            event.preventDefault();
            const trimmed = search.trim();
            if (trimmed !== appliedSearch) {
              navigate([""]);
              setAppliedSearch(trimmed);
            }
          }}
        >
          <InputGroup className="w-full">
            <InputGroupAddon>
              <MagnifyingGlassIcon aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              type="search"
              aria-label="Search audit events"
              placeholder="Search audit events"
              value={search}
              onChange={(event) => {
                const next = event.target.value;
                setSearch(next);
                if (!next.trim() && appliedSearch) {
                  navigate([""]);
                  setAppliedSearch("");
                }
              }}
            />
          </InputGroup>
        </form>
        <Select
          items={resourceLabels}
          value={resourceType || ALL_VALUE}
          onValueChange={(next) => {
            navigate([""]);
            setResourceType(next === ALL_VALUE ? "" : (next ?? ""));
          }}
        >
          <SelectTrigger className="w-full sm:w-36" aria-label="Filter by resource type">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {Object.entries(resourceLabels).map(([value, label]) => (
                <SelectItem key={value} value={value}>{label}</SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Select
          items={outcomeLabels}
          value={outcome || ALL_VALUE}
          onValueChange={(next) => {
            navigate([""]);
            setOutcome(next === ALL_VALUE ? "" : (next ?? ""));
          }}
        >
          <SelectTrigger className="w-full sm:w-32" aria-label="Filter by outcome">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {Object.entries(outcomeLabels).map(([value, label]) => (
                <SelectItem key={value} value={value}>{label}</SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Field orientation="horizontal" className="ml-auto w-auto">
          <Switch id="audit-live" checked={live} onCheckedChange={setLive} />
          <FieldLabel htmlFor="audit-live">Live</FieldLabel>
        </Field>
      </div>

      {page === undefined ? (
        <TableSkeleton label="Loading audit log" />
      ) : page === null ? (
        <LoadError title="Could not load audit log" onRetry={() => {
            setPage(undefined);
            setRetry((n) => n + 1);
          }} />
      ) : matches.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon"><ListMagnifyingGlassIcon aria-hidden="true" /></EmptyMedia><EmptyTitle>
              {hasActiveFilter ? "No matching audit events" : "No audit events"}
            </EmptyTitle>
            <EmptyDescription>
              {hasActiveFilter
                ? "Try another search or change the filters."
                : "New namespace activity will appear here."}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="min-w-0 overflow-x-auto rounded-lg border">
          <Table aria-label="Audit log" className="table-fixed">
            <TableHeader>
              {table.getHeaderGroups().map((group) => (
                <TableRow key={group.id}>
                  {group.headers.map((header) => (
                    <TableHead key={header.id} className={auditColumnClass(header.column.id)}>
                      {flexRender(header.column.columnDef.header, header.getContext())}
                    </TableHead>
                  ))}
                  <TableHead className="w-11">
                    <span className="sr-only">Event details</span>
                  </TableHead>
                </TableRow>
              ))}
            </TableHeader>
            <TableBody>
              {table.getRowModel().rows.map((row, index, rows) => {
                const day = new Date(row.original.occurredAt).toLocaleDateString();
                const previousDay = index > 0 ? new Date(rows[index - 1].original.occurredAt).toLocaleDateString() : "";
                const isOpen = Boolean(expanded[row.id]);
                return (
                  <Fragment key={row.id}>
                    {day !== previousDay && (
                      <TableRow className="hover:bg-transparent">
                        <TableCell colSpan={columns.length + 1} className="bg-muted/50 text-xs font-medium text-muted-foreground">
                          {day}
                          <span className="ml-2 font-normal tabular-nums">
                            {rows.filter((other) => new Date(other.original.occurredAt).toLocaleDateString() === day).length} events
                          </span>
                        </TableCell>
                      </TableRow>
                    )}
                    <TableRow>
                      {row.getVisibleCells().map((cell) => (
                        <TableCell key={cell.id} className={auditColumnClass(cell.column.id)}>
                          {flexRender(cell.column.columnDef.cell, cell.getContext())}
                        </TableCell>
                      ))}
                      <TableCell className="text-right">
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          aria-expanded={isOpen}
                          aria-label={isOpen ? "Hide event details" : "Show event details"}
                          onClick={() => setExpanded((current) => ({ ...current, [row.id]: !isOpen }))}
                        >
                          <CaretDown aria-hidden="true" className={isOpen ? "rotate-180 transition-transform" : "transition-transform"} />
                        </Button>
                      </TableCell>
                    </TableRow>
                    {isOpen && (
                      <TableRow className="hover:bg-transparent">
                        <TableCell colSpan={columns.length + 1}>
                          <CodeBlock size="sm">
                            <CodeBlockHeader>
                              <CodeBlockTitle>Event</CodeBlockTitle>
                              <CodeBlockActions>
                                <CodeBlockCopyButton value={JSON.stringify(eventDetails(row.original), null, 2)} />
                              </CodeBlockActions>
                            </CodeBlockHeader>
                            <CodeBlockContent>{JSON.stringify(eventDetails(row.original), null, 2)}</CodeBlockContent>
                          </CodeBlock>
                        </TableCell>
                      </TableRow>
                    )}
                  </Fragment>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <span className="text-sm">Rows per page</span>
          <Select
            value={String(pageSize)}
            onValueChange={(value) => {
              if (value && Number(value) !== pageSize) {
                setPageSize(Number(value));
                navigate([""]);
              }
            }}
          >
            <SelectTrigger aria-label="Rows per page" size="sm">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {[10, 25, 50, 100].map((size) => (
                  <SelectItem key={size} value={String(size)}>
                    {size}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>
        <div className="flex items-center gap-2">
          <span aria-live="polite" className="mr-2 inline-flex items-center gap-2 text-sm text-muted-foreground">
            <span>Page {pageIndex + 1}</span>
            {total !== null && <Badge variant="outline">{total.toLocaleString()} total</Badge>}
          </span>
          <Button
            variant="outline"
            size="sm"
            disabled={!table.getCanPreviousPage()}
            onClick={() => navigate(cursors.slice(0, -1))}
          >
            Previous
          </Button>
          <Button
            variant="outline"
            size="sm"
            disabled={!page?.hasMore || !page.nextCursor}
            onClick={() => page?.nextCursor && navigate([...cursors, page.nextCursor])}
          >
            Next
          </Button>
        </div>
      </div>
    </div>
  );
}

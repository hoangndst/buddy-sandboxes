"use client";
import { ExportAgent } from "@/components/export-agent";

import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { CredentialName } from "@/components/credential-name";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { inWorkspace } from "./agent-types";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { StatusBadge } from "@/components/status-badge";
import { DotsThreeIcon, MagnifyingGlassIcon, PlusIcon, Rows, SquaresFour } from "@phosphor-icons/react";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatRelativeTime } from "@/lib/relative-time";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";

export function AgentsConsole({ canManage = false, canManageNamespace = false, namespace = "", platform = false, userFilter = "", limit = "25" }: { canManage?: boolean; canManageNamespace?: boolean; namespace?: string; platform?: boolean; userFilter?: string; limit?: string }) {
  const [allAgents, setAgents] = useState<Agent[] | null>();

  const [busy, setBusy] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<Agent | null>(null);
  const [exportTarget, setExportTarget] = useState<Agent | null>(null);
  const [cursors, setCursors] = useState([""]);
  const [nextCursor, setNextCursor] = useState("");
  const [total, setTotal] = useState<number | null>(null);
  const [search, setSearch] = useState("");
  const [appliedSearch, setAppliedSearch] = useState("");
  const [statusFilter, setStatusFilter] = useState("all");
  const [view, setView] = useState<"table" | "cards">("table");
  const requestGenRef = useRef(0);
  const cursor = cursors.at(-1) ?? "";
  useEffect(() => {
    const trimmed = search.trim();
    if (!trimmed) return;
    const timer = setTimeout(() => {
      setAppliedSearch((current) => {
        if (current !== trimmed) {
          setCursors([""]);
          setAgents(undefined);
        }
        return trimmed;
      });
    }, 250);
    return () => clearTimeout(timer);
  }, [search]);
  const refresh = useCallback(async (signal?: AbortSignal) => {
    const gen = ++requestGenRef.current;
    const query = new URLSearchParams();
    if (platform) query.set("limit", limit);
    if (platform && namespace) query.set("namespace", namespace);
    if (platform && userFilter) query.set("user", userFilter);
    if (cursor) query.set("cursor", cursor);
    if (appliedSearch) query.set("q", appliedSearch);
    if (statusFilter !== "all") query.set("status", statusFilter);
    if (platform && !cursor) query.set("includeTotal", "true");
    const qs = query.toString();
    const path = `${platform ? "admin/agents" : "agents"}${qs ? `?${qs}` : ""}`;
    const response = await gatewayClientFetch(`/api/gateway/${path}`, { cache: "no-store", signal });
    if (!response.ok) throw new Error(await readGatewayError(response));
    const data = await response.json() as { agents?: Agent[]; items?: Agent[]; nextCursor?: string; total?: number };
    if (signal?.aborted || requestGenRef.current !== gen) return;
    setAgents(data.agents ?? data.items ?? []);
    setNextCursor(data.nextCursor ?? "");
    if (typeof data.total === "number") {
      setTotal(data.total);
    } else if (!cursor) {
      setTotal(null);
    }
  }, [platform, namespace, cursor, userFilter, limit, appliedSearch, statusFilter]);
  useEffect(() => {
    const controller = new AbortController();
    Promise.resolve().then(() => refresh(controller.signal)).catch((cause: unknown) => {
      if (controller.signal.aborted) return;
      setAgents(null);
      toast.add({ title: "Could not load agents", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
    return () => {
      requestGenRef.current += 1;
      controller.abort();
    };
  }, [refresh]);
  async function remove() {
    if (!deleteTarget) return;
    setBusy(true);
    try {
      const response = await fetch(`/api/gateway/agents/${encodeURIComponent(deleteTarget.id)}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || `Delete failed (${response.status})`);
      setDeleteTarget(null); await refresh(); toast.add({ title: "Agent removed or disabled", type: "success" });
    } catch (cause) { toast.add({ title: "Could not delete agent", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(false); }
  }
  const agents = useMemo(() => {
    return (
      allAgents?.filter((agent) =>
        platform
          ? !namespace || agent.ownerNamespace === namespace
          : inWorkspace(agent, namespace),
      ) ?? allAgents
    );
  }, [allAgents, platform, namespace]);
  const visibleAgents = agents;
  const hasActiveFilter = Boolean(appliedSearch || search.trim() || statusFilter !== "all");
  const canCreateAgent = !platform && (canManage || canManageNamespace);
  const canManageAgent = (agent: Agent) => !platform && (agent.ownerKind === "namespace" && canManageNamespace && agent.ownerNamespace === namespace);
  const renderActions = (agent: Agent) => (
    <DropdownMenu><DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${agent.name}`} />}><DotsThreeIcon weight="bold" /></DropdownMenuTrigger><DropdownMenuContent align="end"><DropdownMenuItem onClick={() => setExportTarget(agent)}>Export YAML</DropdownMenuItem>{canManageAgent(agent) && <><DropdownMenuItem render={<Link href={`/agents/${encodeURIComponent(agent.id)}/edit`} />}>Edit</DropdownMenuItem><DropdownMenuSeparator /><DropdownMenuItem variant="destructive" disabled={busy} onClick={() => setDeleteTarget(agent)}>Remove</DropdownMenuItem></>}</DropdownMenuContent></DropdownMenu>
  );
  const retryLoad = () => {
    setAgents(undefined);
    const pending = refresh();
    const gen = requestGenRef.current;
    void pending.catch((cause: unknown) => {
      if (requestGenRef.current !== gen) return;
      setAgents(null);
      toast.add({ title: "Could not load agents", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
  };
  return <div className="flex min-w-0 flex-col gap-6">
    {!platform && <header className="flex flex-wrap items-center justify-between gap-3">
      <h1 className="text-page-title">Agents</h1>
      {canCreateAgent && <Button nativeButton={false} render={<Link href="/agents/new"/>}><PlusIcon data-icon="inline-start" aria-hidden="true" />Create agent</Button>}
    </header>}
    <AlertDialog open={Boolean(deleteTarget)} onOpenChange={(open) => { if (!open && !busy) setDeleteTarget(null); }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Remove {deleteTarget?.name}?</AlertDialogTitle>
          <AlertDialogDescription>Agents with task history are disabled so you can still review past runs.</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>Keep agent</AlertDialogCancel>
          <AlertDialogAction variant="destructive" disabled={busy} onClick={() => void remove()}>Remove agent</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
    {exportTarget && <ExportAgent agent={exportTarget} open={Boolean(exportTarget)} onOpenChange={(open) => { if (!open) setExportTarget(null); }} />}
    {(hasActiveFilter || (agents && agents.length > 0)) && (
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          const trimmed = search.trim();
          if (trimmed !== appliedSearch) {
            setCursors([""]);
            setAgents(undefined);
            setAppliedSearch(trimmed);
          }
        }}
      >
        <InputGroup className="w-full sm:max-w-xs">
          <InputGroupAddon>
            <MagnifyingGlassIcon aria-hidden="true" />
          </InputGroupAddon>
          <InputGroupInput
            type="search"
            aria-label="Search agents"
            placeholder="Search agents"
            value={search}
            onChange={(event) => {
              const next = event.target.value;
              setSearch(next);
              if (!next.trim() && appliedSearch) {
                setCursors([""]);
                setAgents(undefined);
                setAppliedSearch("");
              }
            }}
          />
        </InputGroup>
        <Select
          items={{ all: "All statuses", enabled: "Enabled", disabled: "Disabled" }}
          value={statusFilter}
          onValueChange={(next) => {
            if (next && next !== statusFilter) {
              setCursors([""]);
              setAgents(undefined);
              setStatusFilter(next);
            }
          }}
        >
          <SelectTrigger className="w-full sm:w-36" aria-label="Filter by status">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="all">All statuses</SelectItem>
              <SelectItem value="enabled">Enabled</SelectItem>
              <SelectItem value="disabled">Disabled</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>
        {hasActiveFilter && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => {
              const willRefetch = Boolean(appliedSearch || statusFilter !== "all" || cursor);
              setSearch("");
              setAppliedSearch("");
              setStatusFilter("all");
              setCursors([""]);
              if (willRefetch) setAgents(undefined);
            }}
          >
            Clear
          </Button>
        )}
        <ToggleGroup
          aria-label="Agent view"
          variant="outline"
          size="sm"
          spacing={0}
          className="sm:ml-auto"
          value={[view]}
          onValueChange={(values) => {
            const next = values[0];
            if (next === "table" || next === "cards") setView(next);
          }}
        >
          <ToggleGroupItem value="table" aria-label="Table view"><Rows aria-hidden="true" />Table</ToggleGroupItem>
          <ToggleGroupItem value="cards" aria-label="Card view"><SquaresFour aria-hidden="true" />Cards</ToggleGroupItem>
        </ToggleGroup>
        {total !== null && (
          <span className="font-mono text-xs tabular-nums text-muted-foreground">
            {total.toLocaleString()} total
          </span>
        )}
      </form>
    )}
    {agents === undefined ? <TableSkeleton label="Loading agents" /> : agents === null ? <LoadError title="Could not load agents" message="Check your connection or retry." onRetry={retryLoad} /> : visibleAgents && visibleAgents.length && view === "cards" ? <div data-stagger="cards" className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">{visibleAgents.map((agent) => <Card key={agent.id}><CardHeader><div className="flex min-w-0 items-center gap-2.5"><span className="flex size-5 shrink-0 items-center justify-center"><HarnessIcon id={agent.harnessId}/></span><div className="min-w-0"><CardTitle className="truncate"><Link className="hover:underline" href={`/agents/${encodeURIComponent(agent.id)}`}>{agent.name}</Link></CardTitle><CardDescription>{harnessNames[agent.harnessId] || agent.harnessId}</CardDescription></div></div>{!platform && <CardAction>{renderActions(agent)}</CardAction>}</CardHeader><CardContent className="grid gap-3 text-sm"><div className="flex flex-wrap items-center gap-2"><StatusBadge status={agent.enabled === false ? "disabled" : "enabled"} label={agent.enabled === false ? "Disabled" : "Enabled"}/>{agent.modelName ? <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{agent.modelName}</code> : <span className="text-muted-foreground">Default model</span>}</div><div className="grid gap-1 text-muted-foreground">{platform && <span className="truncate text-xs">Namespace {agent.ownerNamespace || "Platform"}</span>}<CredentialName binding={agent} id={agent.credentialId} fallback="No credential assigned"/><span className="font-mono text-xs tabular-nums">{(agent.threadCount ?? 0).toLocaleString()} threads, {(agent.taskCount ?? 0).toLocaleString()} tasks{agent.lastActiveAt ? `, active ${formatRelativeTime(agent.lastActiveAt)}` : ""}</span></div></CardContent></Card>)}</div> : visibleAgents && visibleAgents.length ? <div className="min-w-0 overflow-x-auto rounded-xl border bg-card"><Table className="table-fixed"><TableHeader><TableRow><TableHead className="w-full min-w-0">Agent</TableHead>{platform && <TableHead className="hidden w-36 lg:table-cell xl:w-44">Namespace</TableHead>}<TableHead className="hidden w-40 md:table-cell">Runtime</TableHead><TableHead className={platform ? "hidden w-32 xl:table-cell" : "hidden w-32 lg:table-cell"}>Model</TableHead><TableHead className="hidden w-40 xl:table-cell">Credential</TableHead><TableHead className="hidden w-32 xl:table-cell">Activity</TableHead><TableHead className="w-32">Status</TableHead>{!platform && <TableHead className="w-16 text-right"><span className="sr-only">Actions</span></TableHead>}</TableRow></TableHeader><TableBody>{visibleAgents.map((agent) => <TableRow key={agent.id}><TableCell className="min-w-0 whitespace-normal"><div className="flex min-w-0 items-center gap-2.5"><span className="flex size-5 shrink-0 items-center justify-center"><HarnessIcon id={agent.harnessId}/></span><div className="min-w-0"><Link className="block wrap-anywhere font-medium hover:underline" href={`/agents/${encodeURIComponent(agent.id)}`} title={agent.name}>{agent.name}</Link><span className="block wrap-anywhere font-mono text-xs text-muted-foreground" title={agent.id}>{agent.id}</span></div></div></TableCell>{platform && <TableCell className="hidden min-w-0 truncate lg:table-cell" title={agent.ownerNamespace || "Platform"}>{agent.ownerNamespace || "Platform"}</TableCell>}<TableCell className="hidden whitespace-nowrap md:table-cell">{harnessNames[agent.harnessId] || agent.harnessId}</TableCell><TableCell className={platform ? "hidden min-w-0 truncate xl:table-cell" : "hidden min-w-0 truncate lg:table-cell"}>{agent.modelName ? <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{agent.modelName}</code> : <span className="text-muted-foreground">-</span>}</TableCell><TableCell className="hidden xl:table-cell"><CredentialName key="credential" binding={agent} id={agent.credentialId} fallback="Not assigned"/></TableCell><TableCell className="hidden whitespace-nowrap xl:table-cell"><div className="flex flex-col gap-0.5"><span className="flex flex-wrap gap-x-3 font-mono text-xs tabular-nums"><span>{(agent.threadCount ?? 0).toLocaleString()} threads</span><span>{(agent.taskCount ?? 0).toLocaleString()} tasks</span></span><span className="text-xs text-muted-foreground">{agent.lastActiveAt ? formatRelativeTime(agent.lastActiveAt) : "No activity yet"}</span></div></TableCell><TableCell><StatusBadge status={agent.enabled === false ? "disabled" : "enabled"} label={agent.enabled === false ? "Disabled" : "Enabled"}/></TableCell>{!platform && <TableCell className="text-right">{renderActions(agent)}</TableCell>}</TableRow>)}</TableBody></Table></div> : <Empty className="border"><EmptyHeader><EmptyTitle>{hasActiveFilter ? "No matching agents" : "No agents configured"}</EmptyTitle>{!hasActiveFilter && canCreateAgent && <EmptyDescription>Create an agent to run tasks.</EmptyDescription>}</EmptyHeader></Empty>}
  {platform && (nextCursor || cursors.length > 1) && <div className="flex items-center justify-end gap-2">
      <span className="text-sm text-muted-foreground">Page {cursors.length}</span>
      <Button variant="outline" size="sm" disabled={cursors.length === 1 || !allAgents} onClick={() => {setAgents(undefined); setCursors(cursors.slice(0,-1));}}>Previous</Button>
      <Button variant="outline" size="sm" disabled={!nextCursor || !allAgents} onClick={() => {setAgents(undefined); setCursors([...cursors,nextCursor]);}}>Next</Button>
    </div>}
  </div>;
}

"use client";

import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { ChatCircleDotsIcon, MagnifyingGlassIcon, PencilSimpleIcon, PlusIcon, SidebarSimpleIcon } from "@phosphor-icons/react";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { LoadError } from "@/components/load-error";
import { RelativeTime } from "@/components/local-time";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { activeThreadCounts, agentThreadsPath, isComplete, markThreadListStale, matchesSearch, oversizedBatch, readThreadView, selectedThreadAgent, sliceThreads, takeThreadListStale, threadPagePath, threadPageSize, threadTitle, threadTitleError, threadViewHref, toThreadBatch, withRenames, type ThreadBatch, type ThreadStatus, type ThreadView } from "@/lib/thread-list";
import { cn } from "@/lib/utils";
import { RenameThreadDialog, useThreadRenames } from "./rename-thread";
import { ThreadState, type Thread } from "./thread-state";

type ThreadAgent = Pick<Agent, "id" | "name" | "harnessId" | "modelName" | "threadCount"> & { usable: boolean };
type Batches = Record<string, ThreadBatch<Thread>>;

const emptyTitles: Record<ThreadStatus, string> = { active: "No active threads", archived: "No archived threads", all: "No threads yet" };

const tablet = "(min-width: 768px) and (max-width: 1023px)";
function subscribeTablet(notify: () => void) {
  const media = window.matchMedia(tablet);
  media.addEventListener("change", notify);
  return () => media.removeEventListener("change", notify);
}

function CreateThreadDialog({
  agents: allAgents,
  defaultAgentId: currentAgentId,
  variant = "default",
  size = "default",
}: {
  agents: ThreadAgent[];
  defaultAgentId: string;
  variant?: "default" | "outline";
  size?: "default" | "sm";
}) {
  const agents = useMemo(() => allAgents.filter((agent) => agent.usable), [allAgents]);
  // Without a default the dialog asks for the agent, for example when the current one is disabled.
  const defaultAgentId = agents.some((agent) => agent.id === currentAgentId) ? currentAgentId : "";
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [selectedAgent, setSelectedAgent] = useState(
    defaultAgentId || agents[0]?.id || "",
  );
  const [title, setTitle] = useState("");
  const agentItems = useMemo(
    () => (open ? agents.map((a) => ({ value: a.id, label: a.name })) : []),
    [open, agents],
  );

  if (!agents.length) {
    return (
      <Link href="/agents/new" className={buttonVariants({ variant, size })}>
        <PlusIcon data-icon="inline-start" />
        Create agent
      </Link>
    );
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) {
          setSelectedAgent(defaultAgentId || agents[0]?.id || "");
          setTitle("");
        }
      }}
    >
      <DialogTrigger render={<Button variant={variant} size={size} />}>
        <PlusIcon data-icon="inline-start" />
        New thread
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New thread</DialogTitle>
          {defaultAgentId && <DialogDescription className="wrap-anywhere">With {agents.find((agent) => agent.id === defaultAgentId)?.name}</DialogDescription>}
        </DialogHeader>
        {open && <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!selectedAgent || !title.trim() || threadTitleError(title)) return;
            setBusy(true);
            try {
              const res = await fetch("/api/gateway/threads", {
                method: "POST",
                headers: { "content-type": "application/json" },
                body: JSON.stringify({
                  agentId: selectedAgent,
                  title: title.trim(),
                }),
              });
              if (!res.ok) throw new Error(await readGatewayError(res));
              const created = (await res.json()) as { id: string };
              setOpen(false);
              markThreadListStale();
              router.push("/threads/" + encodeURIComponent(created.id));
            } catch (error) {
              toast.add({
                title: "Could not create thread",
                description:
                  error instanceof Error ? error.message : String(error),
                type: "error",
              });
            } finally {
              setBusy(false);
            }
          }}
        >
          <FieldGroup>
            {!defaultAgentId && (
              <Field>
                <FieldLabel htmlFor="thread-agent">Agent</FieldLabel>
                <Select
                  value={selectedAgent}
                  onValueChange={(v) => setSelectedAgent(v ?? "")}
                  items={agentItems}
                >
                  <SelectTrigger id="thread-agent" aria-label="Agent" className="w-full">
                    <SelectValue placeholder="Choose agent" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {agentItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            )}
            <Field data-invalid={Boolean(threadTitleError(title)) || undefined}>
              <FieldLabel htmlFor="thread-title">Title</FieldLabel>
              <Input
                id="thread-title"
                required
                maxLength={120}
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="What should this thread work on?"
                aria-invalid={Boolean(threadTitleError(title)) || undefined}
              />
              {threadTitleError(title) && <FieldError>{threadTitleError(title)}</FieldError>}
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={() => setOpen(false)}
            >
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !selectedAgent || !title.trim() || Boolean(threadTitleError(title))}>
              {busy && <Spinner data-icon="inline-start" />}
              Create thread
            </Button>
          </DialogFooter>
        </form>}
      </DialogContent>
    </Dialog>
  );
}

// Reads the URL on the client so it follows shallow history updates.
export function ThreadsBreadcrumb({ agents }: { agents: Pick<ThreadAgent, "id" | "name">[] }) {
  const params = useSearchParams();
  const agent = selectedThreadAgent(agents, readThreadView(Object.fromEntries(params)).agentId);
  return (
    <Breadcrumb className="min-w-0">
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        <BreadcrumbItem className="shrink-0">
          {agent ? (
            <BreadcrumbLink
              render={
                <Link
                  href="/threads"
                  prefetch={false}
                  onNavigate={(event) => {
                    event.preventDefault();
                    if (window.location.search) window.history.pushState(null, "", "/threads");
                  }}
                />
              }
            >
              Threads
            </BreadcrumbLink>
          ) : <BreadcrumbPage>Threads</BreadcrumbPage>}
        </BreadcrumbItem>
        {agent && (
          <>
            <BreadcrumbSeparator className="shrink-0" />
            <BreadcrumbItem className="min-w-0">
              <BreadcrumbPage className="truncate" title={agent.name}>{agent.name}</BreadcrumbPage>
            </BreadcrumbItem>
          </>
        )}
      </BreadcrumbList>
    </Breadcrumb>
  );
}

export function ThreadsBrowser({
  agents,
  recent,
  batches,
  seesAll,
}: {
  agents: ThreadAgent[];
  recent: ThreadBatch<Thread>;
  batches: Batches;
  seesAll: boolean;
}) {
  const router = useRouter();
  useEffect(() => { if (takeThreadListStale(recent)) router.refresh(); }, [router, recent]);
  const params = useSearchParams();
  const requested = readThreadView(Object.fromEntries(params));
  const agent = selectedThreadAgent(agents, requested.agentId);
  const agentId = agent?.id ?? "";
  const { status, page } = requested;
  const view: ThreadView = { agentId, status, page };

  const [search, setSearch] = useState("");
  const [preference, setPreference] = useState<boolean | null>(null);
  const narrow = useSyncExternalStore(subscribeTablet, () => window.matchMedia(tablet).matches, () => false);
  const collapsed = preference ?? narrow;
  // The `rail` variant in globals.css collapses the panel on tablets before hydration.
  const rail = preference === null ? "auto" : preference ? "collapsed" : "expanded";

  // Batches fetched on demand belong to one server render, so a refresh drops them.
  const [fetched, setFetched] = useState<{ source: ThreadBatch<Thread>; batches: Batches; failed?: { path: string; message: string } }>({ source: recent, batches: {} });
  const cache = fetched.source === recent ? fetched : { source: recent, batches: {} as Batches, failed: undefined };
  const known = (path: string) => cache.batches[path] ?? batches[path];

  const complete = isComplete(recent);
  const agentPath = agentThreadsPath(agentId);
  const batch = complete ? recent : known(agentPath) ?? (seesAll ? oversizedBatch<Thread>(agent?.threadCount) : undefined);
  const pagePath = threadPagePath(view);
  const local = batch && isComplete(batch) ? batch : undefined;
  const remote = batch && !local ? known(pagePath) : undefined;
  const missing = !agentId || local || remote ? "" : batch ? pagePath : agentPath;
  const failure = missing && cache.failed?.path === missing ? cache.failed.message : "";

  useEffect(() => {
    if (!missing || failure) return;
    let current = true;
    const update = (change: (previous: typeof fetched) => typeof fetched) => {
      if (current) setFetched((previous) => change(previous.source === recent ? previous : { source: recent, batches: {} }));
    };
    gatewayClientFetch(`/api/gateway/${missing}`, { cache: "no-store" })
      .then(async (response) => {
        if (!response.ok) throw new Error(await readGatewayError(response));
        const loaded = toThreadBatch<Thread>(await response.json());
        update((previous) => ({ ...previous, batches: { ...previous.batches, [missing]: loaded } }));
      })
      .catch((cause) => update((previous) => ({ ...previous, failed: { path: missing, message: cause instanceof Error ? cause.message : "Check your connection or retry." } })));
    return () => { current = false; };
  }, [missing, failure, recent]);

  const renames = useThreadRenames();
  const [renaming, setRenaming] = useState<{ thread: Thread; open: boolean }>();
  const list: ThreadBatch<Thread> = local
    ? sliceThreads(withRenames(local.threads, renames, true), { agentId, status, page }, search)
    : remote ? { threads: withRenames(remote.threads, renames, false).filter((thread) => matchesSearch(thread, search)), total: remote.total } : { threads: [], total: 0 };
  const counts = useMemo(() => activeThreadCounts(recent.threads), [recent]);

  // Counts come only from data already loaded, never from one request per agent.
  // The agent's own threadCount includes archived threads, so it is not shown here.
  function countFor(item: ThreadAgent) {
    if (complete) return counts.get(item.id) ?? 0;
    const loaded = known(agentThreadsPath(item.id));
    return loaded && isComplete(loaded) ? activeThreadCounts(loaded.threads).get(item.id) ?? 0 : 0;
  }

  // Shallow history updates keep every switch on the client.
  const show = (next: Partial<ThreadView>, replace = false) => {
    const href = threadViewHref({ ...view, page: 1, ...next });
    if (replace) window.history.replaceState(null, "", href);
    else window.history.pushState(null, "", href);
  };
  const pages = Math.max(1, Math.ceil(list.total / threadPageSize));
  const searching = Boolean(search.trim());

  return (
    <div className="flex min-h-0 w-full flex-1 flex-col md:flex-row">
      {agents.length > 0 && (
        <aside
          aria-label="Agents"
          data-rail={rail}
          className="flex shrink-0 flex-col border-b transition-[width] duration-200 ease-standard md:min-h-0 md:w-56 md:border-r md:border-b-0 rail:w-14"
        >
          <div className="hidden h-12 shrink-0 items-center justify-between px-3 md:flex rail:justify-center rail:px-0">
            <span className="text-xs font-medium text-muted-foreground rail:hidden">Agents</span>
            <div className="flex items-center gap-0.5">
              <Link href="/agents/new" prefetch={false} aria-label="Create agent" title="Create agent" className={cn(buttonVariants({ variant: "ghost", size: "icon-xs" }), "text-muted-foreground rail:hidden")}>
                <PlusIcon aria-hidden="true" />
              </Link>
              <Button type="button" variant="ghost" size="icon-xs" aria-label={collapsed ? "Expand agents panel" : "Collapse agents panel"} aria-expanded={!collapsed} className="text-muted-foreground" onClick={() => setPreference(!collapsed)}>
                <SidebarSimpleIcon aria-hidden="true" />
              </Button>
            </div>
          </div>
          <nav aria-label="Threads by agent" className="no-scrollbar flex min-w-0 max-w-full gap-1 overflow-x-auto overscroll-x-contain p-2 md:min-h-0 md:flex-1 md:flex-col md:gap-0.5 md:overflow-x-hidden md:overflow-y-auto">
            {agents.map((item) => {
              const active = item.id === agentId;
              const count = countFor(item);
              const button = (
                <Button
                  type="button"
                  variant={active ? "secondary" : "ghost"}
                  aria-current={active ? "true" : undefined}
                  aria-label={collapsed ? item.name : undefined}
                  onClick={() => { if (!active) show({ agentId: item.id }); }}
                  className={cn("h-8 min-h-8 w-auto max-w-64 shrink-0 justify-start gap-2 overflow-hidden px-2.5 py-1 text-left text-sm font-normal text-foreground md:w-full md:max-w-full rail:w-full rail:justify-center rail:px-0", active && "bg-accent")}
                >
                  <span className="flex size-5 shrink-0 items-center justify-center"><HarnessIcon id={item.harnessId} /></span>
                  <span className="min-w-0 flex-1 truncate rail:hidden" title={item.name}>{item.name}</span>
                  {count > 0 && (
                    <span title={`${count} active ${count === 1 ? "thread" : "threads"}`} className="text-xs text-muted-foreground tabular-nums rail:hidden">
                      {count}
                      <span className="sr-only"> active {count === 1 ? "thread" : "threads"}</span>
                    </span>
                  )}
                </Button>
              );
              // Always wrapped, so hydration doesn't replace the buttons.
              return (
                <Tooltip key={item.id} disabled={!collapsed}>
                  <TooltipTrigger render={button} className="w-auto shrink-0 md:w-full md:min-w-0 md:max-w-full rail:w-full" />
                  <TooltipContent side="right">{item.name}</TooltipContent>
                </Tooltip>
              );
            })}
          </nav>
        </aside>
      )}

      <section className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <div className="shrink-0 border-b">
          <header className="flex min-h-12 flex-col gap-2 px-4 pt-3 pb-1 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-3 sm:py-2 lg:h-14 lg:flex-nowrap lg:py-0">
            <div className="flex min-w-0 flex-1 items-center gap-2.5 sm:basis-56">
              {agent && <span className="flex size-5 shrink-0 items-center justify-center *:max-h-5 *:max-w-5"><HarnessIcon id={agent.harnessId} /></span>}
              <div className="min-w-0">
                <h1 className="whitespace-normal wrap-anywhere text-sm leading-tight font-semibold" title={agent?.name}>{agent?.name ?? "Threads"}</h1>
                {agent && (
                  <p className="flex min-w-0 items-center gap-x-2 text-xs text-muted-foreground">
                    <span className="shrink-0">{harnessNames[agent.harnessId] || agent.harnessId}</span>
                    {agent.modelName && <span className="min-w-0 break-all font-mono text-muted-foreground/80" title={agent.modelName}>{agent.modelName}</span>}
                  </p>
                )}
              </div>
            </div>
            {agent && (
              <div className="flex shrink-0 items-center gap-2 *:flex-1 sm:*:flex-none">
                <Link href={`/agents/${encodeURIComponent(agent.id)}`} prefetch={false} className={buttonVariants({ variant: "outline", size: "sm" })}>Agent details</Link>
                <CreateThreadDialog agents={agents} defaultAgentId={agent.id} size="sm" />
              </div>
            )}
          </header>
          {agent && (
            <div className="flex flex-col gap-2 px-4 py-2.5 sm:flex-row sm:flex-wrap sm:items-center">
              <InputGroup className="w-full sm:max-w-xs sm:flex-1 sm:basis-40">
                <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
                <InputGroupInput
                  type="search"
                  aria-label={local ? "Search threads" : "Search this page"}
                  placeholder={local ? "Search threads" : "Search this page"}
                  value={search}
                  onChange={(event) => {
                    setSearch(event.target.value);
                    if (local && page > 1) show({ page: 1 }, true);
                  }}
                />
              </InputGroup>
              <Tabs value={status} onValueChange={(value) => show({ status: readThreadView({ status: value }).status })} className="shrink-0">
                <TabsList aria-label="Thread status" className="w-full sm:w-fit">
                  <TabsTrigger value="active" className="px-3">Active</TabsTrigger>
                  <TabsTrigger value="archived" className="px-3">Archived</TabsTrigger>
                  <TabsTrigger value="all" className="px-3">All</TabsTrigger>
                </TabsList>
              </Tabs>
            </div>
          )}
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto">
          {failure ? (
            <LoadError className="m-4" title="Could not load threads" message={failure} onRetry={() => setFetched({ source: recent, batches: cache.batches })} />
          ) : missing ? (
            <div role="status" aria-label="Loading agent threads" className="divide-y">
              {[0, 1, 2, 3, 4].map((row) => (
                <div key={row} className="flex items-center justify-between gap-4 px-4 py-3.5">
                  <div className="grid min-w-0 flex-1 gap-1.5">
                    <Skeleton className="h-4 w-64 max-w-full" />
                    <Skeleton className="h-3 w-36 max-w-full" />
                  </div>
                  <Skeleton className="h-4 w-20 shrink-0" />
                </div>
              ))}
            </div>
          ) : list.threads.length ? (
            <ItemGroup key={`${agentId}:${status}:${page}`} role="presentation" data-stagger className="gap-0">
              {list.threads.map((thread) => {
                const title = threadTitle(thread.title);
                return (
                  <div key={thread.id} className="group/row relative border-b last:border-b-0">
                    <Item
                      render={<Link href={`/threads/${encodeURIComponent(thread.id)}`} prefetch={false} />}
                      className="gap-x-4 gap-y-2 rounded-none border-0 py-3 pr-12 pl-4 focus-visible:ring-inset sm:flex-nowrap [a]:hover:bg-muted/60"
                    >
                      <ItemContent className="min-w-0 basis-full gap-0.5 sm:basis-0">
                        <ItemTitle className="line-clamp-2 block max-w-full text-sm leading-snug wrap-anywhere sm:line-clamp-1" title={title}>{title}</ItemTitle>
                        <ItemDescription className="line-clamp-1 font-mono leading-4 break-all" title={thread.workspaceName || thread.id}>{thread.workspaceName || thread.id}</ItemDescription>
                      </ItemContent>
                      <ItemActions className="w-full shrink-0 justify-between gap-2.5 sm:w-auto sm:justify-end">
                        <ThreadState thread={thread} quiet />
                        <span className="text-right text-xs whitespace-nowrap text-muted-foreground tabular-nums sm:w-14"><RelativeTime value={thread.updatedAt} /></span>
                      </ItemActions>
                    </Item>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={`Rename ${title}`}
                      title="Rename thread"
                      className="absolute right-3 bottom-2.5 text-muted-foreground sm:top-1/2 sm:bottom-auto sm:-translate-y-1/2 pointer-fine:opacity-0 pointer-fine:group-hover/row:opacity-100 pointer-fine:group-focus-within/row:opacity-100"
                      onClick={() => setRenaming({ thread, open: true })}
                    >
                      <PencilSimpleIcon aria-hidden="true" />
                    </Button>
                  </div>
                );
              })}
            </ItemGroup>
          ) : (
            <Empty className="border-0 py-16">
              <EmptyHeader>
                <EmptyMedia variant="icon"><ChatCircleDotsIcon aria-hidden="true" /></EmptyMedia>
                <EmptyTitle>{searching ? "No matching threads" : !agent ? "No agents yet" : page > 1 ? "No more threads" : emptyTitles[status]}</EmptyTitle>
                <EmptyDescription>
                  {searching
                    ? "Try a different search term or status filter."
                    : !agent
                      ? "Create an agent to start a conversation."
                      : page > 1
                        ? "This page is past the end of the list."
                        : status === "archived"
                          ? "Threads you archive show up here."
                          : !agent.usable
                            ? `${agent.name} can't start new threads right now.`
                            : `Start a conversation with ${agent.name}.`}
                </EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                {searching ? (
                  <Button variant="outline" onClick={() => setSearch("")}>Clear search</Button>
                ) : page > 1 ? (
                  <Button variant="outline" onClick={() => show({ page: 1 })}>Back to first page</Button>
                ) : status === "archived" && agent ? (
                  <Button variant="outline" onClick={() => show({ status: "active" })}>Show active threads</Button>
                ) : (
                  <CreateThreadDialog agents={agents} defaultAgentId={agentId} variant={agent ? "outline" : "default"} />
                )}
              </EmptyContent>
            </Empty>
          )}
        </div>

        {!missing && (page > 1 || pages > 1) && (
          <nav aria-label="Thread pages" className="flex shrink-0 items-center justify-between gap-2 border-t px-4 py-2.5">
            <span className="text-xs text-muted-foreground tabular-nums">{page > pages ? "No threads on this page" : `Page ${page} of ${pages}`}</span>
            <div className="flex gap-2">
              <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => show({ page: Math.min(page - 1, pages) })}>Previous</Button>
              <Button variant="outline" size="sm" disabled={page >= pages} onClick={() => show({ page: page + 1 })}>Next</Button>
            </div>
          </nav>
        )}
      </section>
      <RenameThreadDialog thread={renaming?.thread} open={Boolean(renaming?.open)} onOpenChange={(open) => setRenaming((current) => current && { ...current, open })} />
    </div>
  );
}

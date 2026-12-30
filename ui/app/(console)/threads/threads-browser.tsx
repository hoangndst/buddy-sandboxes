"use client";

import { useEffect, useMemo, useOptimistic, useRef, useState, useTransition } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  ChatCircleDotsIcon,
  MagnifyingGlassIcon,
  PlusIcon,
  SidebarSimpleIcon,
} from "@phosphor-icons/react";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { RelativeTime } from "@/components/local-time";
import { Button, buttonVariants } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Separator } from "@/components/ui/separator";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { agentChoices } from "@/lib/agent-choices";
import { readGatewayError } from "@/lib/gateway-error";
import { threadPageSize, threadsHref, threadStatusFilter, type ThreadStatusFilter } from "@/lib/thread-list";
import { cn } from "cn";
import { ThreadState, type Thread } from "./thread-state";

const emptyTitles: Record<ThreadStatusFilter, string> = {
  active: "No active threads",
  archived: "No archived threads",
  all: "No threads yet",
};

function CreateThreadDialog({
  agents: allAgents,
  namespace,
  currentAgentId,
}: {
  agents: Agent[];
  namespace: string;
  currentAgentId: string;
}) {
  const agents = useMemo(() => agentChoices(allAgents, namespace), [allAgents, namespace]);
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
      <Link href="/agents/new" className={buttonVariants({ size: "sm" })}>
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
      <DialogTrigger render={<Button size="sm" />}>
        <PlusIcon data-icon="inline-start" />
        New thread
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New thread</DialogTitle>
        </DialogHeader>
        {open && <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!selectedAgent || !title.trim()) return;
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
                  <SelectTrigger id="thread-agent" aria-label="Agent">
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
            <Field>
              <FieldLabel htmlFor="thread-title">Title</FieldLabel>
              <Input
                id="thread-title"
                required
                maxLength={120}
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="What should this thread work on?"
              />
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
            <Button type="submit" disabled={busy || !selectedAgent}>
              Create thread
            </Button>
          </DialogFooter>
        </form>}
      </DialogContent>
    </Dialog>
  );
}

export function ThreadsBrowser({
  agents,
  threads,
  total,
  selectedAgentId,
  namespace,
  status,
  page,
}: {
  agents: Agent[];
  threads: Thread[];
  total: number;
  selectedAgentId: string;
  namespace: string;
  status: ThreadStatusFilter;
  page: number;
}) {
  const [search, setSearch] = useState("");

  const activeAgent = agents.find((a) => a.id === selectedAgentId);
  const filteredThreads = useMemo(() => {
    const q = search.trim().toLowerCase();
    return threads.filter((t) => {
      if (!q) return true;
      return [t.title, t.id, t.agentName]
        .filter(Boolean)
        .some((v) => String(v).toLowerCase().includes(q));
    });
  }, [threads, search]);

  const countsByAgent = useMemo(() => {
    const map = new Map<string, number>();
    for (const t of threads) {
      if (t.agentId && t.status !== "archived") {
        map.set(t.agentId, (map.get(t.agentId) ?? 0) + 1);
      }
    }
    return map;
  }, [threads]);

  const pageHref = (p: number) =>
    threadsHref({ agentId: selectedAgentId, status, page: p });

  const router = useRouter();
  const [isPending, startTransition] = useTransition();
  const [displayedStatus, setDisplayedStatus] = useOptimistic(status);
  const [collapsed, setCollapsed] = useState(false);
  const collapsedPreference = useRef<boolean | null>(null);
  const [pendingAgentId, setPendingAgentId] = useState<string | null>(null);

  useEffect(() => {
    const media = window.matchMedia("(min-width: 768px) and (max-width: 1023px)");
    const apply = () => {
      if (collapsedPreference.current !== null) return;
      setCollapsed(media.matches);
    };
    apply();
    media.addEventListener("change", apply);
    return () => media.removeEventListener("change", apply);
  }, []);

  const displayedAgentId = isPending && pendingAgentId ? pendingAgentId : selectedAgentId;
  const displayedAgent = agents.find((a) => a.id === displayedAgentId) ?? activeAgent;

  const selectAgent = (id: string) => {
    if (id === selectedAgentId && !isPending) return;
    setPendingAgentId(id);
    startTransition(() => {
      router.push(threadsHref({ agentId: id, status: displayedStatus }));
    });
  };
  const selectStatus = (next: ThreadStatusFilter) => {
    if (next === displayedStatus) return;
    startTransition(() => {
      setDisplayedStatus(next);
      router.push(threadsHref({ agentId: displayedAgentId, status: next }));
    });
  };

  return (
    <div className="-mx-4 -my-4 flex min-h-0 flex-1 flex-col md:flex-row lg:-mx-6">
      {/* Collapsible agent rail */}
      <aside
        aria-label="Agents"
        className={cn(
          "flex shrink-0 flex-col transition-[width] duration-150 md:min-h-0",
          collapsed ? "md:w-14" : "md:w-56",
        )}
      >
        <div
          className={cn(
            "flex h-12 shrink-0 items-center px-3",
            collapsed ? "md:justify-center md:px-2" : "justify-between",
          )}
        >
          {!collapsed && (
            <span className="text-xs font-medium text-muted-foreground">
              Agents
            </span>
          )}
          <div className="flex items-center gap-0.5">
            {!collapsed && (
              <Link
                href="/agents/new"
                aria-label="Create agent"
                className={cn(
                  buttonVariants({ variant: "ghost", size: "icon-xs" }),
                  "text-muted-foreground",
                )}
              >
                <PlusIcon />
              </Link>
            )}
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label={collapsed ? "Expand agents panel" : "Collapse agents panel"}
              className="hidden text-muted-foreground md:inline-flex"
              onClick={() =>
                setCollapsed((value) => {
                  const next = !value;
                  collapsedPreference.current = next;
                  return next;
                })
              }
            >
              <SidebarSimpleIcon />
            </Button>
          </div>
        </div>

                <nav className="flex gap-1 overflow-x-auto px-2 pb-2 md:min-h-0 md:flex-1 md:flex-col md:gap-0.5 md:overflow-y-auto md:p-2">
          {agents.map((agent) => {
            const active = displayedAgentId === agent.id;
            const count = agent.id === selectedAgentId ? total : countsByAgent.get(agent.id);
            return (
              <Button
                key={agent.id}
                type="button"
                size="sm"
                variant={active ? "secondary" : "ghost"}
                title={collapsed ? agent.name : undefined}
                aria-current={active ? "true" : undefined}
                onClick={() => selectAgent(agent.id)}
                className={cn("shrink-0 justify-start gap-2 text-left text-sm font-normal md:h-8", active && "bg-accent", collapsed && "md:justify-center")}
              >
                <span className="flex size-5 shrink-0 items-center justify-center">
                  <HarnessIcon id={agent.harnessId} />
                </span>
                {!collapsed && (
                  <>
                    <span className="min-w-0 flex-1 truncate text-foreground">
                      {agent.name}
                    </span>
                    {count !== undefined && (
                      <span className="hidden text-xs tabular-nums text-muted-foreground md:inline">
                        {count}
                      </span>
                    )}
                  </>
                )}
              </Button>
            );
          })}
        </nav>
      </aside>
      <Separator className="md:hidden" />
      
      {/* Main threads pane */}
      <section className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden max-md:pt-2 md:border-l">
        <header className="flex min-h-12 shrink-0 flex-col items-stretch gap-2 px-4 py-2 lg:h-14 lg:flex-row lg:flex-nowrap lg:items-center lg:gap-3 lg:py-0">
          {displayedAgent ? (
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <span className="flex size-5 shrink-0 items-center justify-center">
                <HarnessIcon id={displayedAgent.harnessId} />
              </span>
              <div className="min-w-0">
                <h1 className="wrap-anywhere text-sm font-semibold leading-tight" title={displayedAgent.name}>
                  {displayedAgent.name}
                </h1>
                <p className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted-foreground">
                  <span>{harnessNames[displayedAgent.harnessId] || displayedAgent.harnessId}</span>
                  {displayedAgent.modelName && (
                    <span className="font-mono text-muted-foreground/80">
                      {displayedAgent.modelName}
                    </span>
                  )}
                </p>
              </div>
            </div>
          ) : (
            <div className="min-w-0 flex-1">
              <h1 className="text-sm font-medium leading-tight">Threads</h1>
            </div>
          )}
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            {displayedAgent && (
              <Link
                href={`/agents/${encodeURIComponent(displayedAgent.id)}`}
                className={buttonVariants({ variant: "outline", size: "sm" })}
              >
                Agent details
              </Link>
            )}
            <CreateThreadDialog
              agents={agents}
              namespace={namespace}
              currentAgentId={displayedAgentId}
            />
          </div>
        </header>

        <div className="flex flex-wrap items-center gap-2 px-4 py-2.5">
          <InputGroup className="w-full sm:max-w-xs">
            <InputGroupAddon>
              <MagnifyingGlassIcon aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              type="search"
              aria-label="Filter threads"
              placeholder="Search threads"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </InputGroup>
          <Tabs
            value={displayedStatus}
            onValueChange={(value) => selectStatus(threadStatusFilter(value))}
          >
            <TabsList>
              <TabsTrigger value="active">
                Active
              </TabsTrigger>
              <TabsTrigger value="archived">
                Archived
              </TabsTrigger>
              <TabsTrigger value="all">
                All
              </TabsTrigger>
            </TabsList>
          </Tabs>
        </div>
        <Separator />

        <div className="min-h-0 flex-1 overflow-y-auto">
          {isPending ? (
            <div
              role="status"
              aria-label="Loading agent threads"
              className="divide-y"
            >
              {[0, 1, 2, 3, 4].map((row) => (
                <div key={row} className="flex items-center justify-between gap-4 px-4 py-3">
                  <div className="grid min-w-0 flex-1 gap-1.5">
                    <Skeleton className="h-4 w-52 max-w-full" />
                    <Skeleton className="h-3 w-32 max-w-full" />
                  </div>
                  <div className="flex shrink-0 items-center gap-3">
                    <Skeleton className="h-5 w-16" />
                    <Skeleton className="h-3.5 w-8" />
                  </div>
                </div>
              ))}
            </div>
          ) : filteredThreads.length ? (
            <div className="divide-y">
              {filteredThreads.map((t) => (
                <Link
                  key={t.id}
                  href={"/threads/" + encodeURIComponent(t.id)}
                  prefetch={false}
                  className="flex flex-col gap-2 px-4 py-3 transition-colors hover:bg-muted/40 sm:flex-row sm:items-center sm:justify-between sm:gap-4"
                >
                  <div className="min-w-0 flex-1">
                    <p className="wrap-anywhere text-sm font-medium leading-tight" title={t.title?.trim() || "Untitled thread"}>
                      {t.title?.trim() || "Untitled thread"}
                    </p>
                    <p className="mt-0.5 wrap-anywhere font-mono text-xs text-muted-foreground" title={t.workspaceName || t.id}>
                      {t.workspaceName || t.id}
                    </p>
                  </div>
                  <div className="flex shrink-0 items-center gap-2.5">
                    <ThreadState thread={t} />
                    <span className="w-14 whitespace-nowrap text-right text-xs tabular-nums text-muted-foreground">
                      <RelativeTime value={t.updatedAt} />
                    </span>
                  </div>
                </Link>
              ))}
            </div>
          ) : (
            <Empty className="border-0 py-16">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <ChatCircleDotsIcon />
                </EmptyMedia>
                <EmptyTitle>
                  {search ? "No matching threads" : emptyTitles[status]}
                </EmptyTitle>
                <EmptyDescription>
                  {search
                    ? "Try a different search term or status filter."
                    : displayedAgent
                      ? `Start a conversation with ${displayedAgent.name}.`
                      : "Create an agent to start a conversation."}
                </EmptyDescription>
              </EmptyHeader>
              {!search && (
                <EmptyContent>
                  <CreateThreadDialog
                    agents={agents}
                    namespace={namespace}
                    currentAgentId={displayedAgentId}
                  />
                </EmptyContent>
              )}
            </Empty>
          )}
        </div>

        {(page > 1 || page * threadPageSize < total) && (
          <div className="flex items-center justify-end gap-2 border-t px-4 py-2.5">
            {page > 1 && (
              <Link
                className={buttonVariants({ variant: "outline", size: "sm" })}
                href={pageHref(page - 1)}
              >
                Previous
              </Link>
            )}
            {page * threadPageSize < total && (
              <Link
                className={buttonVariants({ variant: "outline", size: "sm" })}
                href={pageHref(page + 1)}
              >
                Next
              </Link>
            )}
          </div>
        )}
      </section>
    </div>
  );
}

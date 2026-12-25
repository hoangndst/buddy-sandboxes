"use client";

import { useEffect, useMemo, useRef, useState, useTransition } from "react";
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
import { readGatewayError } from "@/lib/gateway-error";
import { cn } from "cn";
import { ThreadState, type Thread } from "./thread-state";

function relativeTime(iso?: string): string {
  if (!iso) return "";
  const ms = Date.now() - new Date(iso).getTime();
  if (!Number.isFinite(ms)) return "";
  const mins = Math.floor(ms / 60000);
  if (mins < 1) return "now";
  if (mins < 60) return `${mins}m`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h`;
  const days = Math.floor(hrs / 24);
  if (days < 7) return `${days}d`;
  return new Date(iso).toLocaleDateString();
}

function CreateThreadDialog({
  agents,
  defaultAgentId,
}: {
  agents: Agent[];
  defaultAgentId: string;
}) {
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
  page,
}: {
  agents: Agent[];
  threads: Thread[];
  total: number;
  selectedAgentId: string;
  page: number;
}) {
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<"all" | "active" | "archived">("active");

  const activeAgent = agents.find((a) => a.id === selectedAgentId);
  const filteredThreads = useMemo(() => {
    const q = search.trim().toLowerCase();
    return threads.filter((t) => {
      if (filter === "active" && t.status === "archived") return false;
      if (filter === "archived" && t.status !== "archived") return false;
      if (!q) return true;
      return [t.title, t.id, t.agentName]
        .filter(Boolean)
        .some((v) => String(v).toLowerCase().includes(q));
    });
  }, [threads, search, filter]);

  const countsByAgent = useMemo(() => {
    const map = new Map<string, number>();
    for (const t of threads) {
      if (t.agentId && t.status !== "archived") {
        map.set(t.agentId, (map.get(t.agentId) ?? 0) + 1);
      }
    }
    return map;
  }, [threads]);

  const agentHref = (id: string) =>
    id ? "/threads?" + new URLSearchParams({ agent: id }) : "/threads";
  const pageHref = (p: number) =>
    "/threads?" +
    new URLSearchParams({
      ...(selectedAgentId ? { agent: selectedAgentId } : {}),
      page: String(p),
    });

  const router = useRouter();
  const [isPending, startTransition] = useTransition();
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
      router.push(agentHref(id));
    });
  };

  return (
    <div className="flex h-full min-h-0 w-full flex-1 flex-col md:flex-row">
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

        <Separator className="hidden md:block" />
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
                className={cn("shrink-0 justify-start text-left", collapsed && "md:justify-center")}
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
      <Separator orientation="vertical" className="hidden md:block" />

      {/* Main threads pane */}
      <section className="flex min-h-0 min-w-0 flex-1 flex-col bg-background">
        <header className="flex min-h-12 shrink-0 flex-col items-stretch gap-2 px-4 py-2 lg:h-12 lg:flex-row lg:flex-nowrap lg:items-center lg:gap-3 lg:py-0">
          {displayedAgent ? (
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <span className="flex size-5 shrink-0 items-center justify-center">
                <HarnessIcon id={displayedAgent.harnessId} />
              </span>
              <div className="min-w-0">
                <h1 className="wrap-anywhere text-sm font-medium leading-tight" title={displayedAgent.name}>
                  {displayedAgent.name}
                </h1>
                <p className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-xs leading-none text-muted-foreground">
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
              defaultAgentId={displayedAgentId}
            />
          </div>
        </header>
        <Separator />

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
            value={filter}
            onValueChange={(v) =>
              setFilter((v as "all" | "active" | "archived") || "active")
            }
          >
            <TabsList className="h-8">
              <TabsTrigger value="active" className="text-xs">
                Active
              </TabsTrigger>
              <TabsTrigger value="archived" className="text-xs">
                Archived
              </TabsTrigger>
              <TabsTrigger value="all" className="text-xs">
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
                    <span className="w-10 text-right text-xs tabular-nums text-muted-foreground">
                      {relativeTime(t.updatedAt)}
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
                  {search ? "No matching threads" : "No threads yet"}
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
                    defaultAgentId={displayedAgentId}
                  />
                </EmptyContent>
              )}
            </Empty>
          )}
        </div>

        {(page > 1 || page * 20 < total) && (
          <div className="flex items-center justify-end gap-2 border-t px-4 py-2.5">
            {page > 1 && (
              <Link
                className={buttonVariants({ variant: "outline", size: "sm" })}
                href={pageHref(page - 1)}
              >
                Previous
              </Link>
            )}
            {page * 20 < total && (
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

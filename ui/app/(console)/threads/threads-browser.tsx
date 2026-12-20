"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  ChatCircleDotsIcon,
  MagnifyingGlassIcon,
  PlusIcon,
  RobotIcon,
} from "@phosphor-icons/react";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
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
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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

  return (
    <div className="flex min-h-[calc(100svh-3.5rem)] w-full flex-col md:flex-row">
      {/* Agent rail: horizontal strip on mobile, compact vertical sidebar on desktop */}
      <aside
        aria-label="Agents"
        className="flex shrink-0 flex-col border-b bg-muted/20 md:w-64 md:border-r md:border-b-0"
      >
        <div className="flex items-center justify-between px-3 py-2.5 md:border-b">
          <span className="text-xs font-medium text-muted-foreground">
            Agents
          </span>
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
        </div>

        <nav className="flex gap-1 overflow-x-auto px-2 pb-2 md:flex-col md:gap-0.5 md:overflow-y-auto md:p-2">
          <Link
            href={agentHref("")}
            prefetch={false}
            className={cn(
              "flex shrink-0 items-center gap-2.5 rounded-md px-2.5 py-2 text-sm transition-colors hover:bg-muted",
              !selectedAgentId
                ? "bg-muted font-medium text-foreground"
                : "text-muted-foreground",
            )}
          >
            <Avatar className="size-7 shrink-0">
              <AvatarFallback className="text-xs">
                <RobotIcon className="size-3.5" />
              </AvatarFallback>
            </Avatar>
            <span className="min-w-0 flex-1 truncate">All threads</span>
            <Badge
              variant="secondary"
              title={`${total} total threads across ${agents.length} agents`}
              className="hidden text-[10px] md:inline-flex"
            >
              {total}
            </Badge>
          </Link>

          {agents.map((agent) => {
            const active = selectedAgentId === agent.id;
            const count = countsByAgent.get(agent.id);
            return (
              <Link
                key={agent.id}
                href={agentHref(agent.id)}
                prefetch={false}
                className={cn(
                  "flex shrink-0 items-center gap-2.5 rounded-md px-2.5 py-2 text-sm transition-colors hover:bg-muted",
                  active
                    ? "bg-muted font-medium text-foreground"
                    : "text-muted-foreground",
                )}
              >
                <Avatar className="size-7 shrink-0">
                  <AvatarFallback className="text-xs font-medium">
                    {agent.name.slice(0, 1).toUpperCase()}
                  </AvatarFallback>
                </Avatar>
                <div className="min-w-0 flex-1">
                  <span className="block truncate text-sm leading-tight text-foreground">
                    {agent.name}
                  </span>
                  <span className="hidden items-center gap-1 truncate text-[11px] leading-tight text-muted-foreground md:flex">
                    <HarnessIcon id={agent.harnessId} />
                    {harnessNames[agent.harnessId] || agent.harnessId}
                  </span>
                </div>
                <Badge
                  variant="outline"
                  className="hidden text-[10px] md:inline-flex"
                >
                  {count ?? 0}
                </Badge>
              </Link>
            );
          })}
        </nav>
      </aside>

      {/* Main threads pane */}
      <section className="flex min-w-0 flex-1 flex-col">
        <header className="flex flex-wrap items-center gap-3 border-b px-4 py-3">
          {activeAgent ? (
            <div className="flex min-w-0 flex-1 items-center gap-2.5">
              <Avatar className="size-8 shrink-0">
                <AvatarFallback className="text-xs font-medium">
                  {activeAgent.name.slice(0, 1).toUpperCase()}
                </AvatarFallback>
              </Avatar>
              <div className="min-w-0">
                <h1 className="truncate text-sm font-medium leading-tight">
                  {activeAgent.name}
                </h1>
                <p className="flex items-center gap-1.5 truncate text-xs text-muted-foreground">
                  <HarnessIcon id={activeAgent.harnessId} />
                  {harnessNames[activeAgent.harnessId] || activeAgent.harnessId}
                  {activeAgent.modelName ? ` · ${activeAgent.modelName}` : ""}
                </p>
              </div>
            </div>
          ) : (
            <div className="min-w-0 flex-1">
              <h1 className="text-sm font-medium leading-tight">All threads</h1>
              <p className="text-xs text-muted-foreground">
                {total} {total === 1 ? "conversation" : "conversations"}
              </p>
            </div>
          )}
          <div className="flex items-center gap-2">
            {activeAgent && (
              <Link
                href={`/agents/${encodeURIComponent(activeAgent.id)}`}
                className={buttonVariants({ variant: "outline", size: "sm" })}
              >
                Agent details
              </Link>
            )}
            <CreateThreadDialog
              agents={agents}
              defaultAgentId={selectedAgentId}
            />
          </div>
        </header>

        <div className="flex flex-wrap items-center gap-2 border-b px-4 py-2.5">
          <div className="relative min-w-0 flex-1 sm:max-w-xs">
            <MagnifyingGlassIcon className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input
              aria-label="Filter threads"
              placeholder="Search threads..."
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              className="h-8 pl-8 text-xs"
            />
          </div>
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

        <div className="min-h-0 flex-1 overflow-y-auto">
          {filteredThreads.length ? (
            <div className="divide-y">
              {filteredThreads.map((t) => (
                <Link
                  key={t.id}
                  href={"/threads/" + encodeURIComponent(t.id)}
                  prefetch={false}
                  className="flex items-center gap-3 px-4 py-3 transition-colors hover:bg-muted/40"
                >
                  <Avatar className="size-8 shrink-0">
                    <AvatarFallback className="text-xs font-medium">
                      {(t.agentName || t.agentId || "A")
                        .slice(0, 1)
                        .toUpperCase()}
                    </AvatarFallback>
                  </Avatar>
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-medium leading-tight">
                      {t.title?.trim() || "Untitled thread"}
                    </p>
                    <p className="mt-0.5 flex items-center gap-1.5 truncate text-xs text-muted-foreground">
                      {!selectedAgentId && (
                        <span>{t.agentName || t.agentId}</span>
                      )}
                      {!selectedAgentId && t.workspaceName && <span>·</span>}
                      {t.workspaceName && (
                        <span className="font-mono">{t.workspaceName}</span>
                      )}
                      {!selectedAgentId && !t.workspaceName && null}
                      {selectedAgentId && !t.workspaceName && (
                        <span className="font-mono">{t.id}</span>
                      )}
                    </p>
                  </div>
                  <div className="flex shrink-0 items-center gap-2.5">
                    <ThreadState thread={t} />
                    <span className="w-10 text-right text-xs text-muted-foreground tabular-nums">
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
                    : activeAgent
                      ? `Start a conversation with ${activeAgent.name}.`
                      : "Pick an agent and start your first conversation."}
                </EmptyDescription>
              </EmptyHeader>
              {!search && (
                <EmptyContent>
                  <CreateThreadDialog
                    agents={agents}
                    defaultAgentId={selectedAgentId}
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

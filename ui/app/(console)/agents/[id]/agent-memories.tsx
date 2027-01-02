"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { ArrowClockwiseIcon, CaretDownIcon, FolderSimpleIcon, LockSimpleIcon, PencilSimpleIcon, PlusIcon, PushPinIcon, RobotIcon, TrashIcon, WarningCircleIcon } from "@phosphor-icons/react";
import { Buddy } from "@/components/buddy";
import { ByteCounter } from "@/components/byte-counter";
import { OptionSelect } from "@/components/connector-controls";
import { LoadError } from "@/components/load-error";
import { TableSkeleton } from "@/components/loading-content";
import { RelativeTime } from "@/components/local-time";
import { MarkdownContent } from "@/components/markdown-content";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { Autocomplete, AutocompleteContent, AutocompleteInput, AutocompleteItem } from "@/components/ui/autocomplete";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemActions, ItemContent, ItemDescription, ItemFooter, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Progress, ProgressLabel, ProgressValue } from "@/components/ui/progress";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import {
  displaySummary, filterMemories, formatCount, maxPinnedSlotBytes, maxPinnedTotalBytes, maxSummaryLength, memoryDraft, memoryKeyPattern,
  memoryKind, memoryKindLabel, memoryKinds, memoryListLimit, memoryPath, memoryPayload, memoryScope, memoryTabs, pinnedSlots, pinnedUsage,
  removeMemory, upsertMemory, validateMemory, withKind, type AgentMemory, type MemoryDraft, type MemoryKind,
} from "@/lib/agent-context";
import { apiGet, apiSend, errorMessage, errorStatus } from "@/lib/api-client";
import { utf8Bytes } from "@/lib/bytes";
import { cn } from "@/lib/utils";

const allScopes = "*";
const scopeValue = (scope: string) => `scope:${scope}`;

function writeError(cause: unknown) {
  if (errorStatus(cause) === 403) return "Only namespace owners and admins can edit memories.";
  const message = errorMessage(cause).replace(/^invalid input: /, "");
  return message.charAt(0).toUpperCase() + message.slice(1);
}

function Budget({ label, used, max, className }: { label: string; used: number; max: number; className?: string }) {
  const text = `${formatCount(used)} / ${formatCount(max)} bytes`;
  return (
    <Progress
      value={Math.min(used, max)}
      max={max}
      getAriaValueText={() => text}
      className={cn(
        "min-w-0 gap-x-2 gap-y-1.5 [&_[data-slot=progress-track]]:h-1.5 [&_[data-slot=progress-track]]:bg-foreground/10",
        used > max ? "[&_[data-slot=progress-indicator]]:bg-destructive" : used > max * 0.9 && "[&_[data-slot=progress-indicator]]:bg-warning",
        className,
      )}
    >
      <ProgressLabel className="text-muted-foreground">{label}</ProgressLabel>
      <ProgressValue className={cn("font-mono", used > max && "text-destructive")}>{() => text}</ProgressValue>
    </Progress>
  );
}

function AuthorBadge({ updatedBy }: { updatedBy?: string }) {
  if (updatedBy === "user") {
    return <Badge variant="secondary" className="text-primary" title="Saved by a person. The agent can't change or delete it."><LockSimpleIcon data-icon="inline-start" aria-hidden="true" />User-managed</Badge>;
  }
  if (updatedBy === "agent") {
    return <Badge variant="outline" title="Saved by the agent during a run."><RobotIcon data-icon="inline-start" aria-hidden="true" />Agent</Badge>;
  }
  return null;
}

function MemoryRow({ memory, showScope, canManage, onEdit, onDelete }: { memory: AgentMemory; showScope: boolean; canManage: boolean; onEdit: () => void; onDelete: () => void }) {
  const [open, setOpen] = useState(false);
  const summary = displaySummary(memory.summary) || memory.content;
  const scope = memoryScope(memory);
  return (
    <Item variant="outline" role="listitem" className="items-start p-3">
      <Collapsible open={open} onOpenChange={setOpen} className="flex min-w-0 flex-1 flex-col gap-2">
        <div className="flex min-w-0 items-start gap-2">
          <ItemContent className="min-w-0 gap-1.5">
            <ItemTitle className="flex w-full min-w-0 flex-wrap gap-1.5">
              <CollapsibleTrigger className="group/memory flex min-w-0 max-w-full items-center gap-1.5 rounded-sm text-left outline-none hover:underline focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring">
                <CaretDownIcon aria-hidden="true" className="size-3.5 shrink-0 -rotate-90 text-muted-foreground transition-transform group-data-panel-open/memory:rotate-0" />
                <span className="min-w-0 wrap-anywhere font-mono">{memory.key}</span>
              </CollapsibleTrigger>
              {memory.pinned && <span title="Pinned" className="inline-flex text-primary"><PushPinIcon weight="fill" aria-hidden="true" className="size-3.5" /><span className="sr-only">Pinned</span></span>}
              <Badge variant="muted">{memoryKindLabel(memoryKind(memory))}</Badge>
              <AuthorBadge updatedBy={memory.updatedBy} />
            </ItemTitle>
            {!open && <ItemDescription className="wrap-anywhere">{summary}</ItemDescription>}
          </ItemContent>
          {canManage && (
            <ItemActions className="-mt-1 -mr-1 gap-0.5">
              {memoryKeyPattern.test(memory.key) && <Button variant="ghost" size="icon-sm" aria-label={`Edit ${memory.key}`} onClick={onEdit}><PencilSimpleIcon aria-hidden="true" /></Button>}
              <Button variant="ghost" size="icon-sm" aria-label={`Delete ${memory.key}`} onClick={onDelete}><TrashIcon aria-hidden="true" /></Button>
            </ItemActions>
          )}
        </div>
        <CollapsibleContent className="min-w-0 border-t pt-3"><MarkdownContent content={memory.content} /></CollapsibleContent>
        <ItemFooter className="flex-wrap justify-start gap-x-4 gap-y-1 text-muted-foreground">
          {showScope && scope && <span className="inline-flex min-w-0 items-center gap-1"><FolderSimpleIcon aria-hidden="true" className="size-3.5 shrink-0" /><span className="sr-only">Workspace</span><span className="truncate font-mono">{scope}</span></span>}
          <span className="font-mono tabular-nums">{formatCount(utf8Bytes(memory.content))} bytes</span>
          {memory.updatedAt && <span>Updated <RelativeTime value={memory.updatedAt} /></span>}
          {memory.sourceTaskId && <Link prefetch={false} href={`/tasks/${encodeURIComponent(memory.sourceTaskId)}`} className="underline-offset-4 hover:text-foreground hover:underline">Source task</Link>}
        </ItemFooter>
      </Collapsible>
    </Item>
  );
}

function MemoryDialog({ agentId, memory, initial, memories, workspaces, onClose, onSaved }: {
  agentId: string; memory?: AgentMemory; initial: MemoryDraft; memories: AgentMemory[]; workspaces: string[]; onClose: () => void; onSaved: (memory: AgentMemory) => void;
}) {
  const [draft, setDraft] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const check = validateMemory(draft, memories, Boolean(memory));
  const set = (patch: Partial<MemoryDraft>) => { setDraft((current) => ({ ...current, ...patch })); setError(""); };
  const over = check.bytes > check.limit;

  async function save(event: React.FormEvent) {
    event.preventDefault();
    if (!check.valid || busy) return;
    setBusy(true);
    setError("");
    try {
      const saved = await apiSend<AgentMemory>(memoryPath(agentId), "PUT", memoryPayload(draft));
      if (!saved?.key) throw new Error("The API returned an unexpected response.");
      toast.add({ title: memory ? "Memory updated" : "Memory added", type: "success" });
      onSaved(saved);
    } catch (cause) {
      setError(writeError(cause));
      setBusy(false);
    }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
      <DialogContent className="flex max-h-[calc(100dvh-2rem)] flex-col overflow-hidden sm:max-w-xl">
        <DialogHeader className="pr-8">
          <DialogTitle>{memory ? "Edit memory" : "Add memory"}</DialogTitle>
          <DialogDescription>
            {memory?.updatedBy === "agent" ? "Saving makes this memory user-managed, so the agent can no longer change it." : "The agent can read memories you save here, but can't change or delete them."}
          </DialogDescription>
        </DialogHeader>
        <form noValidate onSubmit={save} className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden">
          <div className="-mx-1 min-h-0 flex-1 overflow-y-auto overscroll-contain p-1 pb-4">
            <FieldGroup className="gap-4">
              <div className="grid gap-4 sm:grid-cols-2">
                <Field data-invalid={Boolean(check.keyError) || undefined}>
                  <FieldLabel htmlFor="memory-key">Key</FieldLabel>
                  <Input id="memory-key" className="font-mono" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={128} placeholder="pr-style" required disabled={Boolean(memory)} value={draft.key} aria-invalid={Boolean(check.keyError) || undefined} aria-describedby={check.keyError ? "memory-key-error" : undefined} onChange={(event) => set({ key: event.target.value.toLowerCase().replace(/\s/g, "-") })} />
                  {check.keyError && <FieldError id="memory-key-error">{check.keyError}</FieldError>}
                </Field>
                <Field>
                  <FieldLabel htmlFor="memory-kind">Kind</FieldLabel>
                  <OptionSelect id="memory-kind" value={draft.kind} options={[...memoryKinds]} onChange={(kind) => { setDraft((current) => withKind(current, kind as MemoryKind)); setError(""); }} />
                </Field>
              </div>
              <Field data-invalid={over || undefined}>
                <FieldLabel htmlFor="memory-content">Content</FieldLabel>
                <Textarea id="memory-content" required rows={3} className="field-sizing-fixed max-h-32 resize-y sm:max-h-none" placeholder="Run go vet before opening a PR." value={draft.content} aria-invalid={over || undefined} aria-describedby="memory-content-bytes" onChange={(event) => set({ content: event.target.value })} />
                <div className="-mt-1 flex flex-wrap justify-between gap-x-3 gap-y-1">
                  {over ? <FieldError className="w-auto">Remove {formatCount(check.bytes - check.limit)} bytes{draft.pinned ? " or unpin this memory" : ""}.</FieldError> : <FieldDescription>Never store secrets here.</FieldDescription>}
                  <ByteCounter id="memory-content-bytes" bytes={check.bytes} max={check.limit} className="ml-auto" />
                </div>
              </Field>
              <Field orientation="horizontal">
                <FieldContent>
                  <FieldLabel htmlFor="memory-pinned">Pinned</FieldLabel>
                  <FieldDescription>{draft.kind === "topic" ? "Topics can't be pinned. The agent sees the summary and reads the rest when needed." : draft.pinned ? "Included in full on every run." : "The agent sees the summary and reads the rest when needed."}</FieldDescription>
                </FieldContent>
                <Switch id="memory-pinned" checked={draft.pinned} disabled={draft.kind === "topic"} onCheckedChange={(pinned) => set({ pinned })} />
              </Field>
              {check.slot && (
                <div className="flex flex-col gap-2">
                  <Budget label={`${check.slot.label} budget`} used={check.slotUsed} max={maxPinnedSlotBytes} />
                  {check.budgetError && <FieldError>{check.budgetError}</FieldError>}
                </div>
              )}
              <Field>
                <FieldLabel htmlFor="memory-summary">Summary (optional)</FieldLabel>
                <Input id="memory-summary" autoComplete="off" maxLength={maxSummaryLength} placeholder="Uses the first line of the content" value={draft.summary} onChange={(event) => set({ summary: event.target.value })} />
              </Field>
              <Field>
                <FieldLabel htmlFor="memory-workspace">Workspace (optional)</FieldLabel>
                <Autocomplete items={workspaces} openOnInputClick disabled={Boolean(memory)} value={draft.workspaceName} onValueChange={(workspaceName) => set({ workspaceName })}>
                  <AutocompleteInput id="memory-workspace" className="font-mono" placeholder="Shared across workspaces" />
                  <AutocompleteContent className="font-mono">
                    {(name: string) => <AutocompleteItem key={name} value={name} className="wrap-anywhere">{name}</AutocompleteItem>}
                  </AutocompleteContent>
                </Autocomplete>
                {!memory && <FieldDescription>Leave blank to share it, or enter a workspace to limit it to runs there.</FieldDescription>}
              </Field>
            </FieldGroup>
          </div>
          {error && <Alert variant="destructive"><WarningCircleIcon aria-hidden="true" /><AlertDescription>{error}</AlertDescription></Alert>}
          <DialogFooter className="border-t bg-popover pt-3">
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={!check.valid || busy}>
              {busy && <Spinner data-icon="inline-start" />}
              {memory ? "Save changes" : "Add memory"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function AgentMemories({ agentId, canManage }: { agentId: string; canManage: boolean }) {
  const [memories, setMemories] = useState<AgentMemory[]>();
  const [truncated, setTruncated] = useState(false);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [refreshing, setRefreshing] = useState(false);
  const [tab, setTab] = useState("all");
  const [filter, setFilter] = useState(allScopes);
  const [editing, setEditing] = useState<{ memory?: AgentMemory; initial: MemoryDraft }>();
  const [deleting, setDeleting] = useState<AgentMemory>();
  // `deleting` outlives the dialog so its text stays put while closing.
  const [confirming, setConfirming] = useState(false);
  const [removing, setRemoving] = useState(false);

  // One request covers every kind and scope. Filters and writes then update this list locally.
  useEffect(() => {
    const controller = new AbortController();
    apiGet<{ memories?: AgentMemory[] | null }>(memoryPath(agentId), controller.signal).then((body) => {
      if (controller.signal.aborted) return;
      const list = body?.memories ?? [];
      setMemories(list);
      setTruncated(list.length >= memoryListLimit);
      setError("");
      setRefreshing(false);
    }).catch((cause: unknown) => {
      if (controller.signal.aborted) return;
      setError(errorMessage(cause));
      setRefreshing(false);
    });
    return () => controller.abort();
  }, [agentId, attempt]);

  function reload() {
    setRefreshing(true);
    setAttempt((n) => n + 1);
  }

  async function remove() {
    if (!deleting) return;
    setRemoving(true);
    try {
      await apiSend(memoryPath(agentId, deleting), "DELETE").catch((cause: unknown) => { if (errorStatus(cause) !== 404) throw cause; });
      setMemories((current) => removeMemory(current ?? [], deleting));
      setConfirming(false);
      toast.add({ title: "Memory deleted", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not delete memory", description: writeError(cause), type: "error" });
    } finally {
      setRemoving(false);
    }
  }

  if (!memories) {
    return error
      ? <LoadError title="Could not load memories" message={error} onRetry={() => { setError(""); setAttempt((n) => n + 1); }} />
      : <TableSkeleton label="Loading memories" rows={3} />;
  }

  const workspaces = [...new Set(memories.map(memoryScope).filter(Boolean))].sort();
  const activeFilter = workspaces.some((name) => scopeValue(name) === filter) || (workspaces.length > 0 && filter === scopeValue("")) ? filter : allScopes;
  const scope = activeFilter === allScopes ? "" : activeFilter.slice(6);
  const scoped = activeFilter === allScopes ? memories : memories.filter((memory) => memoryScope(memory) === scope);
  const visible = filterMemories(scoped, tab);
  const usage = pinnedUsage(memories, scope);
  const activeTab = memoryTabs.find((item) => item.id === tab) ?? memoryTabs[0];
  const add = () => setEditing({ initial: memoryDraft(undefined, tab === "all" ? "fact" : activeTab.kinds[0], scope) });
  const addButton = <Button variant="outline" size="sm" onClick={add}><PlusIcon data-icon="inline-start" aria-hidden="true" />Add memory</Button>;
  const refreshButton = (
    <Button variant="ghost" size="icon-sm" aria-label="Refresh memories" title="Refresh memories" disabled={refreshing} onClick={reload}>
      {refreshing ? <Spinner /> : <ArrowClockwiseIcon aria-hidden="true" />}
    </Button>
  );

  return (
    <div className="@container flex min-w-0 flex-col gap-4">
      {error && <LoadError title="Could not refresh memories" message={error} onRetry={reload} />}
      {memories.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia><Buddy mood="sleeping" className="h-24" /></EmptyMedia>
            <EmptyTitle>No memories yet</EmptyTitle>
            <EmptyDescription>Context this agent keeps across threads shows up here.</EmptyDescription>
          </EmptyHeader>
          <EmptyContent className="flex-row flex-wrap justify-center">
            {canManage && addButton}
            <Button variant="ghost" size="sm" disabled={refreshing} onClick={reload}>{refreshing && <Spinner data-icon="inline-start" />}Refresh</Button>
          </EmptyContent>
        </Empty>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            {workspaces.length > 0 ? (
              <OptionSelect
                label="Workspace"
                className="w-full @md:w-56"
                value={activeFilter}
                onChange={setFilter}
                options={[{ value: allScopes, label: "All workspaces" }, { value: scopeValue(""), label: "Shared" }, ...workspaces.map((name) => ({ value: scopeValue(name), label: name }))]}
              />
            ) : !canManage && <p className="text-muted-foreground">Only namespace owners and admins can edit memories.</p>}
            <div className="ml-auto flex items-center gap-1">{refreshButton}{canManage && addButton}</div>
          </div>
          {!canManage && workspaces.length > 0 && <p className="text-muted-foreground">Only namespace owners and admins can edit memories.</p>}
          {truncated && <Alert><AlertDescription>Showing the first {memoryListLimit} memories, pinned ones first.</AlertDescription></Alert>}
          <Card size="sm">
            <CardHeader>
              <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
                <CardTitle className="wrap-anywhere">{scope ? `Pinned budget for ${scope}` : workspaces.length > 0 ? "Pinned budget for shared memories" : "Pinned budget"}</CardTitle>
                <ByteCounter bytes={usage.total} max={maxPinnedTotalBytes} />
              </div>
              <CardDescription>Pinned memories are included in full on every run.</CardDescription>
            </CardHeader>
            <CardContent className="grid gap-x-6 gap-y-3 @md:grid-cols-2">
              {pinnedSlots.map((slot) => <Budget key={slot.id} label={slot.label} used={usage.slots[slot.id]} max={maxPinnedSlotBytes} />)}
            </CardContent>
          </Card>
          <Tabs value={tab} onValueChange={(next) => { if (next) setTab(next); }} className="min-w-0 gap-3">
            <TabsList aria-label="Memory kind" className="h-auto max-w-full flex-wrap justify-start overflow-visible">
              {memoryTabs.map((item) => (
                <TabsTrigger key={item.id} value={item.id} className="flex-none px-2">
                  {item.label}
                  <span className="font-mono tabular-nums text-muted-foreground">{filterMemories(scoped, item.id).length}</span>
                </TabsTrigger>
              ))}
            </TabsList>
            <TabsContent value={tab} className="min-w-0">
              {visible.length === 0 ? (
                <Empty className="border">
                  <EmptyHeader><EmptyTitle>{tab === "all" ? scope ? "No memories in this workspace" : "No shared memories" : `Nothing in ${activeTab.label}`}</EmptyTitle></EmptyHeader>
                  {canManage && <EmptyContent>{addButton}</EmptyContent>}
                </Empty>
              ) : (
                <ItemGroup aria-label="Memories" className="gap-2">
                  {visible.map((memory) => (
                    <MemoryRow key={memory.id || `${memoryScope(memory)}/${memory.key}`} memory={memory} showScope={activeFilter === allScopes} canManage={canManage} onEdit={() => setEditing({ memory, initial: memoryDraft(memory) })} onDelete={() => { setDeleting(memory); setConfirming(true); }} />
                  ))}
                </ItemGroup>
              )}
            </TabsContent>
          </Tabs>
        </>
      )}
      {editing && (
        <MemoryDialog
          agentId={agentId}
          {...editing}
          memories={memories}
          workspaces={workspaces}
          onClose={() => setEditing(undefined)}
          onSaved={(saved) => {
            setMemories((current) => upsertMemory(current ?? [], saved));
            if (!filterMemories([saved], tab).length) setTab("all");
            if (activeFilter !== allScopes && memoryScope(saved) !== scope) setFilter(allScopes);
            setEditing(undefined);
          }}
        />
      )}
      <AlertDialog open={confirming} onOpenChange={(open) => { if (!open && !removing) setConfirming(false); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">Delete {deleting?.key}?</AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">
              {deleting?.workspaceName ? `This agent will forget it in ${deleting.workspaceName}.` : "This agent will forget it."} You can&apos;t undo this.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={removing}>Keep memory</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={removing} onClick={() => void remove()}>
              {removing && <Spinner data-icon="inline-start" />}
              Delete memory
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

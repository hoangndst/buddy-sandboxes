import { readQueryValue } from "./query-state.ts";
import { utf8Bytes } from "./bytes.ts";

export const threadStatuses = ["active", "archived", "all"] as const;
export type ThreadStatus = (typeof threadStatuses)[number];

export const threadPageSize = 20;
// The largest page the API returns.
export const threadBatchSize = 100;

type ListedThread = { id: string; title?: string; agentId?: string; agentName?: string; status: string; workspaceName?: string; updatedAt?: string };
export type ThreadBatch<T extends ListedThread = ListedThread> = { threads: T[]; total: number };
export type ThreadView = { agentId: string; status: ThreadStatus; page: number };

export function readThreadView(query: { agent?: unknown; status?: unknown; page?: unknown }): ThreadView {
  return {
    agentId: typeof query.agent === "string" ? query.agent : "",
    status: readQueryValue(typeof query.status === "string" ? query.status : null, threadStatuses, "active"),
    page: Math.max(1, Number.parseInt(typeof query.page === "string" ? query.page : "", 10) || 1),
  };
}

// Falls back to the first agent when the URL names none or an unknown one.
export function selectedThreadAgent<A extends { id: string }>(agents: A[], agentId: string): A | undefined {
  return agents.find((agent) => agent.id === agentId) ?? agents[0];
}

export function threadViewHref({ agentId, status, page }: ThreadView) {
  const query = new URLSearchParams();
  if (agentId) query.set("agent", agentId);
  if (status !== "active") query.set("status", status);
  if (page > 1) query.set("page", String(page));
  return query.size ? `/threads?${query}` : "/threads";
}

export const agentThreadsPath = (agentId: string) => `threads?${new URLSearchParams({ agentId, limit: String(threadBatchSize) })}`;

// For agents with more threads than one batch holds. The API filters before it pages.
export function threadPagePath({ agentId, status, page }: ThreadView) {
  const query = new URLSearchParams({ agentId });
  if (status !== "all") query.set("status", status);
  query.set("limit", String(threadPageSize));
  query.set("offset", String((page - 1) * threadPageSize));
  return `threads?${query}`;
}

export function toThreadBatch<T extends ListedThread>(response: { threads?: T[] | null; total?: number }): ThreadBatch<T> {
  const threads = response.threads ?? [];
  return { threads, total: response.total ?? threads.length };
}

export const isComplete = (batch: ThreadBatch) => batch.threads.length >= batch.total;

// For viewers who see every thread, the agent's own count tells whether one batch would hold them all.
export function oversizedBatch<T extends ListedThread>(threadCount: number | undefined): ThreadBatch<T> | undefined {
  return threadCount && threadCount > threadBatchSize ? { threads: [], total: threadCount } : undefined;
}

export function matchesStatus(thread: ListedThread, status: ThreadStatus) {
  if (status === "all") return true;
  return (thread.status === "archived") === (status === "archived");
}

export function matchesSearch(thread: ListedThread, search: string) {
  const query = search.trim().toLowerCase();
  return !query || [thread.title, thread.id, thread.agentName, thread.workspaceName].some((value) => value?.toLowerCase().includes(query));
}

// One page of a view, cut from a batch that holds every matching thread.
export function sliceThreads<T extends ListedThread>(threads: T[], view: ThreadView, search = ""): ThreadBatch<T> {
  const matching = threads.filter((thread) => thread.agentId === view.agentId && matchesStatus(thread, view.status) && matchesSearch(thread, search));
  const start = (view.page - 1) * threadPageSize;
  return { threads: matching.slice(start, start + threadPageSize), total: matching.length };
}

export function activeThreadCounts(threads: ListedThread[]) {
  const counts = new Map<string, number>();
  for (const thread of threads) {
    if (thread.agentId && thread.status !== "archived") counts.set(thread.agentId, (counts.get(thread.agentId) ?? 0) + 1);
  }
  return counts;
}

// Most recently used agents first, then by name.
export function sortAgentsByActivity<A extends { id: string; name: string }>(agents: A[], threads: ListedThread[]) {
  const latest = new Map<string, number>();
  for (const thread of threads) {
    const time = Date.parse(thread.updatedAt ?? "");
    if (thread.agentId && time > (latest.get(thread.agentId) ?? 0)) latest.set(thread.agentId, time);
  }
  return [...agents].sort((a, b) => (latest.get(b.id) ?? 0) - (latest.get(a.id) ?? 0) || a.name.localeCompare(b.name));
}

// Lists this tab has shown, with the number of changes made before each. A list seen before was
// restored from history, while an unseen one was just rendered on the server.
const shownLists = new WeakMap<object, number>();
let listChanges = 0;
export function markThreadListStale() { listChanges++; }
export function takeThreadListStale(list: object) {
  const stale = (shownLists.get(list) ?? listChanges) < listChanges;
  shownLists.set(list, listChanges);
  return stale;
}

// The API trims titles and counts UTF-8 bytes.
export const maxThreadTitleBytes = 120;
export const threadTitle = (title?: string) => title?.trim() || "Untitled thread";
export const threadTitleBytes = (title: string) => utf8Bytes(title.trim());
export function threadTitleError(title: string) {
  const over = threadTitleBytes(title) - maxThreadTitleBytes;
  if (over <= 0) return "";
  return [...title.trim()].length !== over + maxThreadTitleBytes
    ? "This title is too long. Accented letters and emoji take up more room."
    : `Remove ${over} ${over === 1 ? "character" : "characters"}.`;
}

// Renames made in this tab. Every copy of a thread read before the rename shows the new title,
// including pages restored from history.
export type ThreadRename = { title: string; updatedAt: string };
export type ThreadRenames = ReadonlyMap<string, ThreadRename>;
let renames: ThreadRenames = new Map();
const listeners = new Set<() => void>();
export const getThreadRenames = () => renames;
export function subscribeThreadRenames(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
export function recordThreadRename(id: string, rename: ThreadRename) {
  renames = new Map(renames).set(id, rename);
  listeners.forEach((listener) => listener());
}
export function clearThreadRenames() {
  renames = new Map();
  listeners.forEach((listener) => listener());
}
export function withRename<T extends { id: string; title?: string; updatedAt?: string }>(thread: T, known: ThreadRenames): T {
  const rename = known.get(thread.id);
  if (!rename || Date.parse(thread.updatedAt ?? "") >= Date.parse(rename.updatedAt)) return thread;
  return { ...thread, ...rename };
}
// A rename counts as an update, and the API lists the most recently updated thread first.
export function withRenames<T extends ListedThread>(threads: T[], known: ThreadRenames, reorder: boolean): T[] {
  if (!known.size) return threads;
  const next = threads.map((thread) => withRename(thread, known));
  if (!reorder || next.every((thread, index) => thread === threads[index])) return next;
  return next.sort((a, b) => (Date.parse(b.updatedAt ?? "") || 0) - (Date.parse(a.updatedAt ?? "") || 0));
}

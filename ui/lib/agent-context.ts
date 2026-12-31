import { utf8Bytes } from "./bytes.ts";

// Limits and rules mirror internal/store/agent_memories.go and internal/agents/prompts/prompts.go.
export const maxPlatformInstructionsBytes = 16384;
export const maxIdentityBytes = 2048;
export const maxSoulBytes = 8192;
export const maxPinnedSlotBytes = 2048;
export const maxPinnedTotalBytes = 8192;
export const maxUnpinnedBytes = 16384;
export const maxSummaryLength = 160;
export const memoryListLimit = 200;

export const identityTemplate = "Character: (an AI assistant? a coding partner? something specific?)\nVibe: (sharp, calm, warm, playful?)\nEmoji: (optional signature emoji)";
export const soulTemplate = [
  "Be genuinely helpful, not performatively helpful. Skip \"Great question!\" and \"I'd be happy to help!\" Just help.",
  "Have opinions when they help. You are allowed to prefer things, disagree, and explain tradeoffs plainly.",
  "Be resourceful before asking. Read the file, check the context, try the tool. Come back with answers, then ask if you are truly stuck.",
  "You are a guest in someone's workspace. Treat that access with care, and never be preachy.",
].join("\n\n");

export function formatCount(value: number) {
  return value.toLocaleString("en-US");
}

// Keeps single line breaks, so "Character: ..." and "Vibe: ..." render on their own lines.
export function keepLineBreaks(markdown: string) {
  return markdown.split(/(```[\s\S]*?(?:```|$))/g).map((part, index) => (index % 2 ? part : part.replace(/([^\n])\n(?=[^\n])/g, "$1  \n"))).join("");
}

export type PlatformInstructions = {
  content: string;
  isDefault: boolean;
  defaultContent: string;
  updatedBy?: string;
  updatedAt?: string | null;
  maxBytes: number;
};

export const memoryKinds = [
  { value: "user", label: "User" },
  { value: "convention", label: "Convention" },
  { value: "tool_note", label: "Tool note" },
  { value: "fact", label: "Fact" },
  { value: "preference", label: "Preference" },
  { value: "topic", label: "Topic" },
] as const;
export type MemoryKind = (typeof memoryKinds)[number]["value"];

export type AgentMemory = {
  id: string;
  agentId?: string;
  namespace?: string;
  workspaceName?: string;
  key: string;
  content: string;
  summary?: string;
  kind?: string;
  updatedBy?: string;
  pinned: boolean;
  sourceTaskId?: string;
  createdAt?: string;
  updatedAt?: string;
};

export type MemoryDraft = { workspaceName: string; key: string; content: string; summary: string; kind: MemoryKind; pinned: boolean };

export const pinnedSlots = [
  { id: "user", label: "User", kinds: ["user"] },
  { id: "convention", label: "Conventions", kinds: ["convention"] },
  { id: "tool_note", label: "Tool Notes", kinds: ["tool_note"] },
  { id: "fact", label: "Facts & Preferences", kinds: ["fact", "preference"] },
] as const satisfies readonly { id: string; label: string; kinds: readonly MemoryKind[] }[];

export const memoryTabs: { id: string; label: string; kinds: readonly MemoryKind[] }[] = [
  { id: "all", label: "All", kinds: memoryKinds.map((kind) => kind.value) },
  ...pinnedSlots,
  { id: "topic", label: "Topics", kinds: ["topic"] },
];

// Older gateways omit kind. This matches the migration backfill.
export function memoryKind(memory: Pick<AgentMemory, "kind" | "pinned">): MemoryKind {
  return memoryKinds.find((kind) => kind.value === memory.kind)?.value ?? (memory.pinned ? "fact" : "topic");
}
export function memoryKindLabel(kind: MemoryKind) {
  return memoryKinds.find((item) => item.value === kind)?.label ?? kind;
}
export function slotFor(kind: MemoryKind) {
  return pinnedSlots.find((slot) => (slot.kinds as readonly MemoryKind[]).includes(kind));
}
export function memoryScope(memory: Pick<AgentMemory, "workspaceName">) {
  return memory.workspaceName ?? "";
}
const sameMemory = (a: Pick<AgentMemory, "workspaceName" | "key">, b: Pick<AgentMemory, "workspaceName" | "key">) =>
  a.key === b.key && memoryScope(a) === memoryScope(b);

export function filterMemories(memories: AgentMemory[], tab: string) {
  const kinds = memoryTabs.find((item) => item.id === tab)?.kinds;
  return !kinds || tab === "all" ? memories : memories.filter((memory) => kinds.includes(memoryKind(memory)));
}

// Budgets apply to each scope: the shared memories, or one workspace.
export function pinnedUsage(memories: AgentMemory[], scope: string, exceptKey?: string) {
  const slots: Record<string, number> = Object.fromEntries(pinnedSlots.map((slot) => [slot.id, 0]));
  let total = 0;
  for (const memory of memories) {
    if (!memory.pinned || memoryScope(memory) !== scope || memory.key === exceptKey) continue;
    const bytes = utf8Bytes(memory.content);
    slots[(slotFor(memoryKind(memory)) ?? pinnedSlots[3]).id] += bytes;
    total += bytes;
  }
  return { slots, total };
}

const compare = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
// Same order as the API: pinned first, then workspace, then key.
export function upsertMemory(memories: AgentMemory[], next: AgentMemory) {
  return [...memories.filter((memory) => !sameMemory(memory, next)), next].sort(
    (a, b) => Number(b.pinned) - Number(a.pinned) || compare(memoryScope(a), memoryScope(b)) || compare(a.key, b.key),
  );
}
export function removeMemory(memories: AgentMemory[], target: AgentMemory) {
  return memories.filter((memory) => !sameMemory(memory, target));
}

export const memoryKeyPattern = /^[a-z0-9][a-z0-9_-]{0,127}$/;

export function memoryPath(agentId: string, memory?: Pick<AgentMemory, "workspaceName" | "key">) {
  const base = `agents/${encodeURIComponent(agentId)}/memories`;
  if (!memory) return base;
  const scope = memoryScope(memory);
  return `${base}/${encodeURIComponent(memory.key)}${scope ? `?workspace=${encodeURIComponent(scope)}` : ""}`;
}

function sanitizeSummary(raw: string) {
  let out = "";
  for (const char of raw) {
    if (/\p{Cc}/u.test(char)) { if (out && !out.endsWith(" ")) out += " "; }
    else out += char === "<" ? "&lt;" : char === ">" ? "&gt;" : char;
  }
  return [...out.trim()].slice(0, maxSummaryLength).join("").trim();
}

// The API stores angle brackets escaped. React escapes on render, so show the original characters.
export function displaySummary(summary = "") {
  return summary.replace(/&lt;/g, "<").replace(/&gt;/g, ">");
}

function deriveSummary(content: string) {
  for (const line of content.split("\n")) {
    const clean = line.trim().replace(/^[#\-* ]+/, "");
    if (clean) return sanitizeSummary(clean);
  }
  return "";
}

export function memoryDraft(memory?: AgentMemory, kind: MemoryKind = "fact", workspaceName = ""): MemoryDraft {
  if (!memory) return { workspaceName, key: "", content: "", summary: "", kind, pinned: kind !== "topic" };
  // A summary the API derived stays blank, so it follows later edits to the content.
  const summary = memory.summary && memory.summary !== deriveSummary(memory.content) ? displaySummary(memory.summary) : "";
  return { workspaceName: memoryScope(memory), key: memory.key, content: memory.content, summary, kind: memoryKind(memory), pinned: memory.pinned };
}

export function withKind(draft: MemoryDraft, kind: MemoryKind): MemoryDraft {
  return { ...draft, kind, pinned: kind === "topic" ? false : draft.kind === "topic" ? true : draft.pinned };
}

// Every field is sent, because the API replaces the whole entry.
export function memoryPayload(draft: MemoryDraft) {
  return {
    workspaceName: draft.workspaceName.trim(),
    key: draft.key.trim(),
    content: draft.content.trim(),
    summary: draft.summary.trim(),
    kind: draft.kind,
    pinned: draft.kind !== "topic" && draft.pinned,
  };
}

export function validateMemory(draft: MemoryDraft, memories: AgentMemory[], editing: boolean) {
  const body = memoryPayload(draft);
  const bytes = utf8Bytes(body.content);
  const limit = body.pinned ? maxPinnedSlotBytes : maxUnpinnedBytes;
  const slot = body.pinned ? slotFor(body.kind) : undefined;
  const usage = pinnedUsage(memories, body.workspaceName, body.key);
  const slotUsed = slot ? usage.slots[slot.id] + bytes : 0;
  let keyError = "";
  if (body.key && !memoryKeyPattern.test(body.key)) keyError = "Use lowercase letters, numbers, hyphens, and underscores.";
  else if (!editing && memories.some((memory) => sameMemory(memory, body))) keyError = "A memory with this key already exists here.";
  let budgetError = "";
  if (slot && bytes <= limit) {
    if (slotUsed > maxPinnedSlotBytes) budgetError = `Only ${formatCount(Math.max(0, maxPinnedSlotBytes - usage.slots[slot.id]))} pinned bytes are left in ${slot.label}. Shorten this or unpin it.`;
  }
  return { bytes, limit, slot, slotUsed, keyError, budgetError, valid: Boolean(body.key && body.content) && !keyError && !budgetError && bytes <= limit };
}

// On edit, unchanged text is left out so an older, oversized prompt does not block other changes.
export function agentTextPayload(agent: { identity?: string; systemPrompt?: string } | undefined, identity: string, soul: string) {
  const out: { identity?: string; systemPrompt?: string } = {};
  for (const [key, value] of [["identity", identity], ["systemPrompt", soul]] as const) {
    const next = value.trim();
    if (agent ? next !== (agent[key] ?? "").trim() : next !== "") out[key] = next;
  }
  return out;
}

export function agentTextError(agent: { identity?: string; systemPrompt?: string } | undefined, identity: string, soul: string) {
  const changed = agentTextPayload(agent, identity, soul);
  if (changed.identity && utf8Bytes(changed.identity) > maxIdentityBytes) return `Identity is over ${formatCount(maxIdentityBytes)} bytes`;
  if (changed.systemPrompt && utf8Bytes(changed.systemPrompt) > maxSoulBytes) return `Soul is over ${formatCount(maxSoulBytes)} bytes`;
  return "";
}

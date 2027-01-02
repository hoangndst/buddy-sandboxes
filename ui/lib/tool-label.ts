const platformToolPatterns = [
  /^buddy_platform\.(.+)$/i,
  /^buddy-platform[_./](.+)$/i,
  /^mcp__editor_buddy_platform_.+__(.+)$/i,
  /^mcp__buddy[-_]platform__(.+)$/i,
];

export type ToolLabel = {
  label: string;
  raw: string;
};

// Codex, OpenCode, and Hermes name the same platform tools differently.
// The timeline shows buddy-platform / <tool>, and the raw name stays on the row.
export function toolDisplayName(raw?: string | null): ToolLabel {
  const name = (raw ?? "").trim();
  if (!name) return { label: "", raw: "" };
  for (const pattern of platformToolPatterns) {
    const match = pattern.exec(name);
    const tool = match?.[1]?.trim();
    if (tool) return { label: `buddy-platform / ${tool}`, raw: name };
  }
  return { label: name, raw: name };
}

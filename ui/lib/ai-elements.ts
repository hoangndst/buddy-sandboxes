export type Source = { url: string; title: string; description?: string };
export function safeSourceUrl(value: string) {
  try {
    const url = new URL(value);
    return url.protocol === "https:" || url.protocol === "http:"
      ? url.href
      : undefined;
  } catch {
    return undefined;
  }
}
export type FileChange = { path: string; diff?: string; operation?: string };
export type FileNode = {
  name: string;
  path: string;
  file?: FileChange;
  children: FileNode[];
};
export function fileTree(files: FileChange[]): FileNode[] {
  const root: FileNode = { name: "", path: "", children: [] };
  for (const file of files) {
    let node = root;
    let path = "";
    for (const part of file.path.split("/").filter(Boolean)) {
      path += (path ? "/" : "") + part;
      let child = node.children.find((c) => c.name === part);
      if (!child) {
        child = { name: part, path, children: [] };
        node.children.push(child);
      }
      node = child;
    }
    node.file = file;
  }
  return root.children;
}
export function records(value: unknown): Record<string, unknown>[] {
  return Array.isArray(value)
    ? value.filter(
        (v): v is Record<string, unknown> =>
          v != null && typeof v === "object" && !Array.isArray(v),
      )
    : [];
}
export function activitySteps(value: unknown) {
  return records(value).map((v) => ({
    title: String(v.title ?? v.content ?? v.step ?? "Step"),
    status: String(v.status ?? "pending"),
  }));
}
export function eventSources(value: unknown): Source[] {
  return records(value)
    .filter((v) => typeof v.url === "string" && safeSourceUrl(v.url))
    .map((v) => ({
      url: String(v.url),
      title: String(v.title ?? v.url),
      description:
        typeof v.description === "string" ? v.description : undefined,
    }));
}
export function compactToolTitle(raw: string): string {
  const trimmed = raw.trim();
  if (trimmed.length <= 72) return trimmed;
  try {
    if (/^https?:\/\//i.test(trimmed)) {
      const u = new URL(trimmed.split(/\s+/)[0]);
      const parts = u.pathname.split("/").filter(Boolean);
      const tail =
        parts.length > 2 ? `…/${parts.slice(-2).join("/")}` : u.pathname;
      return `${u.host}${tail}`;
    }
  } catch {
    // Fall through to text truncation.
  }
  return trimmed.slice(0, 69) + "…";
}
export function eventSuites(value: unknown) {
  return records(value).map((s) => ({
    name: String(s.name ?? "Tests"),
    tests: records(s.tests).map((t) => ({
      name: String(t.name ?? "Test"),
      status: String(t.status ?? "pending"),
      error: typeof t.error === "string" ? t.error : undefined,
    })),
  }));
}

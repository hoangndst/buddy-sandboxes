export function resolveWorkspacePath(
  baseFilePath: string,
  href?: string | null,
): string | null {
  const raw = (href ?? "").trim();
  if (!raw || raw.startsWith("#") || raw.startsWith("//")) return null;
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(raw)) return null;

  const cleanHref = raw.split(/[?#]/, 1)[0];
  if (!cleanHref) return null;

  const baseParts = cleanHref.startsWith("/")
    ? []
    : baseFilePath.split("/").filter(Boolean).slice(0, -1);

  const out = [...baseParts];
  for (const segment of cleanHref.split("/")) {
    if (!segment || segment === ".") continue;
    if (segment === "..") {
      if (out.length === 0) return null;
      out.pop();
    } else {
      out.push(segment);
    }
  }

  return out.length > 0 ? out.join("/") : null;
}

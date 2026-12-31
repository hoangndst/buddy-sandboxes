const THESVG_ICON = /^https:\/\/cdn\.jsdelivr\.net\/npm\/@thesvg\/static@[^/]+\/dist\/svg\/([^/?#]+)\/(?:default|light|dark|mono)\.svg$/;

const svgText = new Map<string, Promise<string | null>>();
const variantLists = new Map<string, Promise<Set<string> | null>>();

export type CatalogIconTone = "light" | "dark" | "mixed";

export type ResolvedCatalogIcon = {
  src: string;
  invert: boolean;
};

function channel(value: number) {
  const scaled = value / 255;
  return scaled <= 0.03928 ? scaled / 12.92 : ((scaled + 0.055) / 1.055) ** 2.4;
}

function luminance(color: string): number | null {
  const value = color.trim().toLowerCase();
  if (value === "white") return 1;
  if (value === "black") return 0;
  const hex = value.startsWith("#") ? value.slice(1) : "";
  const full = hex.length === 3 ? hex.split("").map((part) => part + part).join("") : hex;
  if (!/^[0-9a-f]{6}$/.test(full)) return null;
  const red = channel(Number.parseInt(full.slice(0, 2), 16));
  const green = channel(Number.parseInt(full.slice(2, 4), 16));
  const blue = channel(Number.parseInt(full.slice(4, 6), 16));
  return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
}

export function catalogIconTone(svg: string): CatalogIconTone {
  const fills: string[] = [];
  for (const match of svg.matchAll(/\bfill="([^"]+)"/g)) fills.push(match[1]);
  for (const match of svg.matchAll(/\bfill:\s*([^;"}]+)/g)) fills.push(match[1]);
  for (const match of svg.matchAll(/<(?:path|circle|rect|polygon|ellipse)\b([^>]*)\/?>/g)) {
    const attrs = match[1] ?? "";
    if (!/\bfill=/.test(attrs) && !/\bfill:/.test(attrs) && !/\bstroke=/.test(attrs)) fills.push("#000");
  }
  const paints = fills.map((fill) => fill.trim()).filter((fill) => fill && fill !== "none");
  if (paints.some((fill) => fill.startsWith("url("))) return "mixed";
  const tones = paints.map(luminance);
  if (tones.some((value) => value === null) || tones.length === 0) return "mixed";
  if (tones.every((value) => value !== null && value >= 0.82)) return "light";
  if (tones.every((value) => value !== null && value <= 0.08)) return "dark";
  return "mixed";
}

export function thesvgIconBase(url: string): string | null {
  const match = THESVG_ICON.exec(url);
  return match ? url.slice(0, url.lastIndexOf("/")) : null;
}

function readSvg(url: string) {
  const cached = svgText.get(url);
  if (cached) return cached;
  const pending = fetch(url, { mode: "cors", credentials: "omit" })
    .then(async (response) => (response.ok ? response.text() : null))
    .catch(() => null);
  svgText.set(url, pending);
  return pending;
}

function listedVariants(base: string) {
  const cached = variantLists.get(base);
  if (cached) return cached;
  const pending = fetch(`${base}/`, { mode: "cors", credentials: "omit" })
    .then(async (response) => {
      if (!response.ok) return null;
      const html = await response.text();
      const names = new Set<string>();
      for (const match of html.matchAll(/\/(default|light|dark|mono)\.svg"/g)) names.add(match[1]);
      return names;
    })
    .catch(() => null);
  variantLists.set(base, pending);
  return pending;
}

async function iconExists(base: string, variant: "light" | "dark" | "mono") {
  const listed = await listedVariants(base);
  if (listed) return listed.has(variant);
  return false;
}

export async function resolveCatalogIcon(url: string, dark: boolean): Promise<ResolvedCatalogIcon> {
  const base = thesvgIconBase(url);
  if (!base) return { src: url, invert: false };
  const svg = await readSvg(url);
  if (!svg) return { src: url, invert: false };
  const tone = catalogIconTone(svg);
  if (!dark && tone === "light") {
    if (await iconExists(base, "light")) return { src: `${base}/light.svg`, invert: false };
    if (await iconExists(base, "mono")) return { src: `${base}/mono.svg`, invert: false };
  }
  if (dark && tone === "dark") {
    if (await iconExists(base, "dark")) return { src: `${base}/dark.svg`, invert: false };
    if (await iconExists(base, "mono")) return { src: `${base}/mono.svg`, invert: true };
  }
  return { src: url, invert: false };
}

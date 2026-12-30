// Theme ids match the [data-palette] selectors in app/palettes.css. "default" lives in app/globals.css.
export const palettes = [
  { id: "default", label: "Default" },
  { id: "mono", label: "Monochrome" },
  { id: "slate", label: "Slate" },
  { id: "sand", label: "Sand" },
  { id: "contrast", label: "High contrast" },
  { id: "colorblind", label: "Colorblind" },
] as const;

export const motions = [
  { id: "full", label: "Full", description: "All animations, with an expressive Buddy." },
  { id: "reduced", label: "Reduced", description: "Only motion that shows what changed." },
  { id: "off", label: "Off", description: "No animations except loading spinners." },
] as const;

export type PaletteId = (typeof palettes)[number]["id"];
export type MotionId = (typeof motions)[number]["id"];

export const paletteKey = "buddy-palette";
export const motionKey = "buddy-motion";

export function parsePalette(value: unknown): PaletteId {
  return palettes.find((item) => item.id === value)?.id ?? "default";
}

// Without a saved choice, the operating system decides. A saved choice wins over it.
export function parseMotion(value: unknown, prefersReduced: boolean): MotionId {
  return motions.find((item) => item.id === value)?.id ?? (prefersReduced ? "reduced" : "full");
}

const ids = (items: readonly { id: string }[]) => JSON.stringify(items.map((item) => item.id));

// Runs before first paint, so saved settings never flash the defaults.
export const appearanceScript = `(function(){var d=document.documentElement.dataset,g=function(k){try{return localStorage.getItem(k)}catch(e){return null}},p=g("${paletteKey}"),m=g("${motionKey}");if(${ids(palettes)}.indexOf(p)>=0)d.palette=p;d.motion=${ids(motions)}.indexOf(m)>=0?m:matchMedia("(prefers-reduced-motion: reduce)").matches?"reduced":"full"})()`;

// Ids match the [data-palette] selectors in app/palettes.css. "buddy" is the default in app/globals.css.
export const palettes = [
  { id: "buddy", label: "Buddy" },
  { id: "cobalt", label: "Cobalt" },
  { id: "lagoon", label: "Lagoon" },
  { id: "moss", label: "Moss" },
  { id: "berry", label: "Berry" },
  { id: "cloud", label: "Cloud" },
  { id: "graphite", label: "Graphite" },
  { id: "classic", label: "Classic" },
] as const;

export type PaletteId = (typeof palettes)[number]["id"];

export const defaultPalette: PaletteId = "buddy";
export const paletteStorageKey = "buddy-palette";

export function parsePalette(value: unknown): PaletteId {
  return palettes.find((palette) => palette.id === value)?.id ?? defaultPalette;
}

// Runs before first paint, so a saved palette never flashes the default one.
export const paletteScript = `try{var p=localStorage.getItem(${JSON.stringify(paletteStorageKey)});if(${JSON.stringify(
  palettes.map((palette) => palette.id),
)}.indexOf(p)>=0)document.documentElement.dataset.palette=p}catch(e){}`;

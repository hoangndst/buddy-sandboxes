// Themes and styles are defined in registry.json. Add an entry there and it shows up in every picker.
import registry from "./registry.json";

export type AppearanceOption = { id: string; label: string; description?: string };
export type UiStyle = AppearanceOption & { chartBarRadius: number };

export type Preference<T extends AppearanceOption = AppearanceOption> = {
  name: PreferenceName;
  label: string;
  storageKey: string;
  attribute: string;
  fallback: string;
  options: readonly T[];
  // The option for a saved or chosen value, or the default when the value is unknown.
  find: (value: unknown) => T;
  // Props that give one element this option's tokens, for previews.
  scope: (id: string) => Record<string, string>;
};

export type PreferenceName = keyof typeof registry.preferences;

function preference<T extends AppearanceOption>(name: PreferenceName, options: T[]): Preference<T> {
  const { label, storageKey, attribute, default: fallback } = registry.preferences[name];
  const initial = options.find((option) => option.id === fallback);
  if (!initial) throw new Error(`Unknown default "${fallback}" for ${name}`);
  return {
    name,
    label,
    storageKey,
    attribute,
    fallback,
    options,
    find: (value) => options.find((option) => option.id === value) ?? initial,
    scope: (id) => ({ [attribute]: id }),
  };
}

export const preferences = {
  theme: preference<AppearanceOption>("theme", registry.themes.map(({ id, label }) => ({ id, label }))),
  style: preference<UiStyle>("style", registry.styles.map(({ id, label, description, chartBarRadius }) => ({ id, label, description, chartBarRadius }))),
} satisfies Record<PreferenceName, Preference>;

export const allPreferences: Preference[] = Object.values(preferences);

export const switchingAttribute = "data-appearance-switching";

// Runs before first paint, so a saved choice never flashes the default.
export const appearanceScript = `(function(){try{${JSON.stringify(
  allPreferences.map((item) => [item.storageKey, item.attribute, item.options.map((option) => option.id).filter((id) => id !== item.fallback)]),
)}.forEach(function(p){var v=localStorage.getItem(p[0]);if(p[2].indexOf(v)>=0)document.documentElement.setAttribute(p[1],v)})}catch(e){}})()`;

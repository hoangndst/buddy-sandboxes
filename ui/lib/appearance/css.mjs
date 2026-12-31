// Turns lib/appearance/registry.json into the color-theme CSS imported by globals.css.

/** @typedef {Record<string, string>} Tokens */
/** @typedef {{ light?: Tokens, dark?: Tokens }} Modes */
/** @typedef {Modes & { id: string, label: string, base?: string }} Theme */
/** @typedef {{ attribute: string, default: string }} Preference */
/** @typedef {{ preferences: { theme: Preference }, themeDefaults: Tokens, themeBases: Record<string, Modes>, themes: Theme[] }} Registry */

/** @returns {Tokens} */
export function themeTokens(/** @type {Registry} */ registry, /** @type {Theme} */ theme, /** @type {"light" | "dark"} */ mode) {
  const base = theme.base ? registry.themeBases[theme.base] : {};
  if (!base) throw new Error(`Theme "${theme.id}" uses unknown base "${theme.base}"`);
  return { ...registry.themeDefaults, ...base[mode], ...theme[mode] };
}

function rule(/** @type {string[]} */ selectors, /** @type {Tokens} */ tokens) {
  const body = Object.entries(tokens).map(([name, value]) => `  --${name}: ${value};\n`).join("");
  return body ? `${selectors.join(",\n")} {\n${body}}\n` : "";
}

// The default applies to :root. Every option also applies to any element that carries its attribute,
// so a preview can show its own theme.
export function appearanceCss(/** @type {Registry} */ registry) {
  const themes = registry.preferences.theme;
  const light = (/** @type {string} */ match) => [`:root:not(.dark)${match}`, `:root:not(.dark) ${match}`];
  const dark = (/** @type {string} */ match) => [`:root.dark${match}`, `.dark ${match}`];
  const is = (/** @type {string} */ attribute, /** @type {string} */ id) => `[${attribute}="${id}"]`;
  let css = "/* Color themes from lib/appearance/registry.json. */\n";

  for (const theme of registry.themes) {
    const match = is(themes.attribute, theme.id);
    const fallback = theme.id === themes.default;
    css += rule(fallback ? [":root", match] : light(match), themeTokens(registry, theme, "light"));
    css += rule(fallback ? [".dark", `.dark ${match}`] : dark(match), themeTokens(registry, theme, "dark"));
  }
  return css;
}

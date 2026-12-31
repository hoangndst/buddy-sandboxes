// Turns lib/appearance/registry.json into CSS. Runs at build time in scripts/appearance-loader.mjs.

/** @typedef {Record<string, string>} Tokens */
/** @typedef {{ light?: Tokens, dark?: Tokens }} Modes */
/** @typedef {Modes & { id: string, label: string, base?: string }} Theme */
/** @typedef {{ id: string, tokens: Tokens }} Style */
/** @typedef {{ attribute: string, default: string }} Preference */
/** @typedef {{ preferences: { theme: Preference, style: Preference }, styles: Style[], themeDefaults: Tokens, themeBases: Record<string, Modes>, themes: Theme[] }} Registry */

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
// so a preview can show its own theme or style.
export function appearanceCss(/** @type {Registry} */ registry) {
  const { theme: themes, style: styles } = registry.preferences;
  const light = (/** @type {string} */ match) => [`:root:not(.dark)${match}`, `:root:not(.dark) ${match}`];
  const dark = (/** @type {string} */ match) => [`:root.dark${match}`, `.dark ${match}`];
  const is = (/** @type {string} */ attribute, /** @type {string} */ id) => `[${attribute}="${id}"]`;
  let css = "";

  for (const theme of registry.themes) {
    const match = is(themes.attribute, theme.id);
    const fallback = theme.id === themes.default;
    css += rule(fallback ? [":root", match] : light(match), themeTokens(registry, theme, "light"));
    css += rule(fallback ? [".dark", `.dark ${match}`] : dark(match), themeTokens(registry, theme, "dark"));
  }
  for (const style of registry.styles) {
    const match = is(styles.attribute, style.id);
    css += rule(style.id === styles.default ? [":root", match] : [match], style.tokens);
  }
  return css;
}

// Scopes a class to one style. The default style applies whenever no other style is set.
export function styleScope(/** @type {Registry} */ registry, /** @type {string} */ id) {
  const { attribute, default: fallback } = registry.preferences.style;
  if (id !== fallback) return `:where([${attribute}="${id}"] *)`;
  const others = registry.styles.filter((style) => style.id !== fallback).map((style) => `[${attribute}="${style.id}"]`);
  return others.length ? `:where(:root:not(${others.join(",")}) *)` : ":where(:root *)";
}

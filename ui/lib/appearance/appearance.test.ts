import assert from "node:assert/strict";
import test from "node:test";
import { readdirSync, readFileSync } from "node:fs";
import { appearanceCss, styleScope, themeTokens, type Registry } from "./css.mjs";
import { allPreferences, appearanceScript, preferences } from "./index.ts";

type Tokens = Record<string, string>;
const registry: Registry = JSON.parse(readFileSync(new URL("./registry.json", import.meta.url), "utf8"));

const root = new URL("../../", import.meta.url);
const read = (file: string) => readFileSync(new URL(file, root), "utf8");
const globals = read("app/globals.css").replace(/\/\*[\s\S]*?\*\//g, "");

function block(selector: string): Tokens {
  const start = globals.indexOf(`\n${selector} {`);
  assert.ok(start >= 0, `missing ${selector}`);
  const body = globals.slice(start, globals.indexOf("}", start));
  return Object.fromEntries([...body.matchAll(/--([\w-]+):\s*([^;]+);/g)].map((match) => [match[1], match[2]]));
}

function run(getItem: (key: string) => string | null) {
  const attributes: Record<string, string> = {};
  const documentElement = { setAttribute: (name: string, value: string) => { attributes[name] = value; } };
  new Function("localStorage", "document", appearanceScript)({ getItem }, { documentElement });
  return attributes;
}

function luminance(value: string) {
  const match = /^oklch\(([\d.]+) ([\d.]+) ([\d.]+)\)$/.exec(value);
  assert.ok(match, `expected an opaque oklch color, got ${value}`);
  const [lightness, chroma, hue] = match.slice(1).map(Number);
  const a = chroma * Math.cos((hue * Math.PI) / 180);
  const b = chroma * Math.sin((hue * Math.PI) / 180);
  const l = (lightness + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (lightness - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (lightness - 0.0894841775 * a - 1.291485548 * b) ** 3;
  const clamp = (channel: number) => Math.min(1, Math.max(0, channel));
  return 0.2126 * clamp(4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s)
    + 0.7152 * clamp(-1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s)
    + 0.0722 * clamp(-0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s);
}

function contrast(tokens: Tokens, first: string, second: string) {
  const resolve = (name: string): string => {
    const alias = /^var\(--([\w-]+)\)$/.exec(tokens[name]);
    return alias ? resolve(alias[1]) : tokens[name];
  };
  const [low, high] = [luminance(resolve(first)), luminance(resolve(second))].sort((x, y) => x - y);
  return (high + 0.05) / (low + 0.05);
}

const shared = { light: block(":root"), dark: block(".dark") };
const modes = ["light", "dark"] as const;

test("unknown saved values fall back to the default", () => {
  for (const saved of ["blue", "violet", "teal", "neutral"]) assert.equal(preferences.theme.find(saved).id, saved);
  for (const preference of allPreferences) {
    assert.equal(preference.find("nope").id, preference.fallback);
    assert.equal(preference.find(null).id, preference.fallback);
    assert.equal(new Set(preference.options.map((option) => option.id)).size, preference.options.length);
  }
});

test("the pre-paint script applies only known choices", () => {
  for (const { storageKey, attribute, fallback, options } of allPreferences) {
    for (const { id } of options) {
      assert.deepEqual(run((key) => (key === storageKey ? id : null)), id === fallback ? {} : { [attribute]: id });
    }
  }
  assert.deepEqual(run(() => "<b>"), {});
  assert.deepEqual(run(() => null), {});
  assert.deepEqual(run(() => { throw new Error("blocked"); }), {});
});

test("every theme and style defines the same tokens", () => {
  const css = appearanceCss(registry);
  const expected = Object.keys(themeTokens(registry, registry.themes[0], "light")).sort();
  for (const theme of registry.themes) {
    assert.ok(css.includes(`[${preferences.theme.attribute}="${theme.id}"]`), theme.id);
    for (const mode of modes) {
      const tokens = themeTokens(registry, theme, mode);
      assert.deepEqual(Object.keys(tokens).sort(), expected, `${theme.id} ${mode}`);
      for (const name of Object.keys(shared[mode])) assert.ok(!(name in tokens), `${theme.id} overrides shared ${name}`);
    }
  }
  for (const style of registry.styles) {
    assert.deepEqual(Object.keys(style.tokens).sort(), Object.keys(registry.styles[0].tokens).sort(), style.id);
  }
});

test("a new style is only data", () => {
  const next = { ...registry, styles: [...registry.styles, { ...registry.styles[0], id: "extra", tokens: { radius: "1rem" } }] };
  const { attribute, default: fallback } = registry.preferences.style;
  assert.ok(appearanceCss(next).includes(`[${attribute}="extra"]`));
  assert.ok(styleScope(next, fallback).includes(`[${attribute}="extra"]`));
});

test("components do not branch on a theme or style name", () => {
  const names = registry.styles.map((style) => style.id).join("|");
  const attributes = allPreferences.map((item) => item.attribute.replace("data-", "")).join("|");
  const banned = new RegExp(`=== "(${names})"|data-\\[?(${attributes})\\]?=|(?<![\\w-])(${names}):[a-z*]`);
  for (const dir of ["app", "components", "hooks"]) {
    for (const file of readdirSync(new URL(`${dir}/`, root), { recursive: true, encoding: "utf8" })) {
      if (/\.(tsx?|css)$/.test(file)) assert.equal(banned.exec(read(`${dir}/${file}`))?.[0], undefined, file);
    }
  }
});

test("every theme meets contrast targets in light and dark", () => {
  const text: [string, string][] = [
    ["foreground", "background"],
    ["card-foreground", "card"],
    ["popover-foreground", "popover"],
    ["primary-foreground", "primary"],
    ["secondary-foreground", "secondary"],
    ["accent-foreground", "accent"],
    ["sidebar-accent-foreground", "sidebar-accent"],
    ["muted-foreground", "background"],
    ["muted-foreground", "muted"],
    ["muted-foreground", "sidebar"],
    ["primary-text", "background"],
    ["primary-text", "card"],
    ["primary-text", "secondary"],
    ["primary-text", "sidebar-accent"],
    ["destructive", "background"],
    ["destructive", "card"],
    ["success-foreground", "card"],
    ["warning-foreground", "card"],
  ];
  for (const theme of registry.themes) {
    for (const mode of modes) {
      const tokens = { ...shared[mode], ...themeTokens(registry, theme, mode) };
      for (const [first, second] of text) {
        const ratio = contrast(tokens, first, second);
        assert.ok(ratio >= 4.5, `${theme.id} ${mode}: ${first} on ${second} is ${ratio.toFixed(2)}`);
      }
      assert.ok(contrast(tokens, "chart-series", "card") >= 3, `${theme.id} ${mode}: chart-series`);
    }
  }
});

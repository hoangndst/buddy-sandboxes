import assert from "node:assert/strict";
import test from "node:test";
import { readdirSync, readFileSync } from "node:fs";
import { twMerge } from "cn";
import table from "./appearance/classes.json" with { type: "json" };
import registry from "./appearance/registry.json" with { type: "json" };
import { cn, styled } from "./utils.ts";

const classes: Record<string, Record<string, string>> = table;
const fallback = registry.preferences.style.default;
const styles = registry.styles.map((style) => style.id);
const of = (style: string, name: string) => classes[name][style] ?? classes[name][fallback];
const only = (value: string, style: string) =>
  value.split(" ").filter((name) => !name.includes("~") || name.startsWith(`${style}~`)).map((name) => name.slice(name.indexOf("~") + 1)).join(" ");

test("each style merges exactly as its own classes would", () => {
  for (const name of Object.keys(classes)) {
    const extra = "cn-button p-0 text-sm";
    const merged = cn(name, extra);
    for (const style of styles) assert.equal(only(merged, style), twMerge(`${of(style, name)} ${of(style, "cn-button")} p-0 text-sm`), `${style} ${name}`);
    assert.equal(cn(merged, "px-1"), cn(name, extra, "px-1"), name);
  }
});

test("plain classes pass through and variant helpers expand without merging", () => {
  assert.equal(cn("p-2", false, "p-4"), "p-4");
  const variants = styled(() => "cn-button cn-button-variant-outline");
  for (const style of styles) assert.equal(only(variants(), style), `${of(style, "cn-button")} ${of(style, "cn-button-variant-outline")}`);
});

test("components and the style table stay in sync", () => {
  for (const [name, entry] of Object.entries(classes)) {
    assert.ok(fallback in entry, `${name} has no ${fallback} classes`);
    for (const style of Object.keys(entry)) assert.ok(styles.includes(style), `${name}: unknown style ${style}`);
  }
  const used = new Set<string>();
  for (const dir of ["../components/", "../app/"]) {
    const base = new URL(dir, import.meta.url);
    for (const file of readdirSync(base, { recursive: true, encoding: "utf8" })) {
      if (!file.endsWith(".tsx")) continue;
      const source = readFileSync(new URL(file, base), "utf8");
      assert.doesNotMatch(source, /className="cn-/, file);
      for (const [name] of source.matchAll(/(?<=[" ])cn-[a-z0-9-]+(?=[" ])/g)) {
        if (name === "cn-input-otp") continue;
        assert.ok(name in classes, `${file}: ${name} is missing from lib/appearance/classes.json`);
        used.add(name);
      }
    }
  }
  assert.deepEqual(Object.keys(classes).filter((name) => !used.has(name)), []);
});

import assert from "node:assert/strict";
import { test } from "node:test";
import { readFileSync } from "node:fs";
import { appearanceScript, motions, palettes, parseMotion, parsePalette } from "./appearance.ts";

const css = readFileSync(new URL("../app/palettes.css", import.meta.url), "utf8");

function run(saved: Record<string, string>, prefersReduced = false) {
  const dataset: Record<string, string> = {};
  new Function("localStorage", "document", "matchMedia", appearanceScript)(
    { getItem: (key: string) => saved[key] ?? null },
    { documentElement: { dataset } },
    () => ({ matches: prefersReduced }),
  );
  return dataset;
}

test("unknown saved values fall back to the defaults", () => {
  assert.equal(parsePalette("slate"), "slate");
  assert.equal(parsePalette("nope"), "default");
  assert.equal(parseMotion("nope", false), "full");
  assert.equal(parseMotion(null, true), "reduced");
  assert.equal(parseMotion("full", true), "full");
});

test("every theme has light and dark tokens", () => {
  for (const { id } of palettes) {
    if (id === "default") continue;
    assert.ok(css.includes(`\n[data-palette="${id}"] {`), id);
    assert.ok(css.includes(`.dark[data-palette="${id}"],\n.dark [data-palette="${id}"] {`), id);
  }
});

test("the pre-paint script agrees with the parsers", () => {
  for (const { id } of palettes) assert.equal(run({ "buddy-palette": id }).palette, id);
  for (const { id } of motions) assert.equal(run({ "buddy-motion": id }, true).motion, id);
  assert.deepEqual(run({ "buddy-palette": "<b>", "buddy-motion": "x" }), { motion: "full" });
  assert.equal(run({}, true).motion, "reduced");
});

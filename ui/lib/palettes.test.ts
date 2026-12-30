import assert from "node:assert/strict";
import { test } from "node:test";
import { readFileSync } from "node:fs";
import { defaultPalette, paletteScript, palettes, parsePalette } from "./palettes";

const css = readFileSync(new URL("../app/palettes.css", import.meta.url), "utf8");

test("falls back to the default palette for unknown values", () => {
  assert.equal(parsePalette("moss"), "moss");
  assert.equal(parsePalette("nope"), defaultPalette);
  assert.equal(parsePalette(null), defaultPalette);
});

test("every palette has light and dark tokens", () => {
  for (const { id } of palettes) {
    if (id === defaultPalette) continue;
    assert.ok(css.includes(`\n[data-palette="${id}"] {`));
    assert.ok(css.includes(`.dark[data-palette="${id}"],\n.dark [data-palette="${id}"] {`));
  }
});

test("the pre-paint script applies only known saved palettes", () => {
  const run = (saved: string | null) => {
    const dataset: Record<string, string> = {};
    new Function("localStorage", "document", paletteScript)({ getItem: () => saved }, { documentElement: { dataset } });
    return dataset.palette;
  };
  assert.equal(run("lagoon"), "lagoon");
  assert.equal(run("<script>"), undefined);
  assert.equal(run(null), undefined);
});

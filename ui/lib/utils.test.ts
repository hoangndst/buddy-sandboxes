import assert from "node:assert/strict";
import test from "node:test";
import { readdirSync, readFileSync } from "node:fs";
import { cn } from "./utils.ts";

test("class names merge the way the official helper does", () => {
  assert.equal(cn("p-2", false, "p-4"), "p-4");
  assert.equal(cn("px-2", "px-4"), "px-4");
});

test("components no longer depend on the style table", () => {
  for (const dir of ["../components/", "../app/"]) {
    const base = new URL(dir, import.meta.url);
    for (const file of readdirSync(base, { recursive: true, encoding: "utf8" })) {
      if (!file.endsWith(".tsx") && !file.endsWith(".ts")) continue;
      const source = readFileSync(new URL(file, base), "utf8");
      assert.doesNotMatch(source, /(?<![\w-])cn-[a-z0-9-]+/, file);
    }
  }
});

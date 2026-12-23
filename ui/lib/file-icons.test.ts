import assert from "node:assert/strict";
import { test } from "node:test";
import { resolveFileIcon, resolveFolderIcon } from "./file-icons";

test("ignores inherited object properties for file and folder icon lookups", () => {
  for (const name of ["__proto__", "constructor", "toString", "valueOf", "hasOwnProperty"]) {
    assert.equal(resolveFileIcon(name), null);
    assert.equal(resolveFileIcon(`file.${name}`), null);
    assert.equal(resolveFolderIcon(name), null);
  }
});

test("resolves known file and folder icons", () => {
  assert.notEqual(resolveFileIcon("Dockerfile"), null);
  assert.notEqual(resolveFileIcon("main.go"), null);
  assert.notEqual(resolveFileIcon("README.md"), null);
  assert.notEqual(resolveFileIcon(".env.local"), null);
  assert.notEqual(resolveFolderIcon("components"), null);
  assert.notEqual(resolveFolderIcon("src"), null);
});

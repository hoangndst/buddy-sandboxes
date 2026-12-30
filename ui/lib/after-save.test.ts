import assert from "node:assert/strict";
import test from "node:test";
import { toast } from "@/components/ui/toast";
import { reloadAfterSave } from "./after-save.ts";

test("a failed reload after a saved change is a warning and does not throw", async () => {
  const add = toast.add;
  const shown: { title?: unknown; type?: string }[] = [];
  toast.add = ((item: { title?: unknown; type?: string }) => { shown.push(item); return ""; }) as typeof toast.add;
  try {
    await reloadAfterSave(async () => undefined);
    assert.equal(shown.length, 0);
    await reloadAfterSave(() => Promise.reject(new Error("503")));
    assert.deepEqual(shown.map(({ title, type }) => [title, type]), [["Could not refresh the list", "warning"]]);
  } finally {
    toast.add = add;
  }
});

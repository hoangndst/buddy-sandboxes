import assert from "node:assert/strict";
import test from "node:test";
import { createReplayGate, createTextPacer, revealTickMs, wordEnd } from "./smooth-text.ts";

const words = "alpha beta gamma delta ".repeat(20);

function drain(pacer: ReturnType<typeof createTextPacer>, start: number) {
  let now = start;
  const seen: string[] = [];
  while (pacer.pending) {
    seen.push(pacer.step(now));
    now += revealTickMs;
  }
  return { seen, took: now - start - revealTickMs };
}

test("reveals whole words gradually and drains within the lag cap", () => {
  const pacer = createTextPacer();
  pacer.push(words, 0);
  const { seen, took } = drain(pacer, 0);
  assert.ok(new Set(seen).size > 8);
  assert.ok(seen.every((part) => part.length === words.length || words[part.length] === " "));
  assert.ok(took <= 1000);
  assert.equal(pacer.text, words);
});

test("finishes sooner once the message is complete", () => {
  const pacer = createTextPacer();
  pacer.push(words, 0);
  pacer.push(words, 0, true);
  assert.ok(drain(pacer, 0).took <= 400 + revealTickMs);
});

test("continues after history and snaps on rewrites", () => {
  const pacer = createTextPacer("History. ");
  assert.equal(pacer.pending, false);
  pacer.push("History. " + words, 0);
  assert.ok(pacer.step(0).startsWith("History. "));
  assert.equal(pacer.push("Rewritten", 10), false);
  assert.equal(pacer.text, "Rewritten");
});

test("long tokens and unspaced scripts still advance in steps", () => {
  assert.ok(wordEnd("x".repeat(500), 5) < 100);
  assert.equal(wordEnd("日本語のテキスト", 2), 2);
});

test("the first burst on a connection is history", () => {
  const isReplay = createReplayGate(0);
  assert.equal(isReplay(20), true);
  assert.equal(isReplay(200), true);
  assert.equal(isReplay(700), false);
  assert.equal(isReplay(710), false);
  assert.equal(createReplayGate(0)(600), false);
});

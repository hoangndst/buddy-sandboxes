export const revealTickMs = 33;
const initialGapMs = 600;
const minGapMs = 250;
const maxLagMs = 1000;
const finishLagMs = 400;
const idleGapMs = 2500;
const longestWord = 40;

const unspaced = /[\u0e00-\u0e7f\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af]/;
const space = /\s/;

// Moves `index` forward to the end of the word it falls in.
export function wordEnd(text: string, index: number) {
  let end = Math.min(text.length, Math.max(0, Math.ceil(index)));
  const limit = Math.min(text.length, end + longestWord);
  while (end < limit && !space.test(text[end]) && !unspaced.test(text[end]) && !(end > 0 && unspaced.test(text[end - 1]))) end++;
  const code = text.charCodeAt(end - 1);
  if (code >= 0xd800 && code <= 0xdbff && end < text.length) end++;
  return end;
}

// Paces text that arrives in bursts, so each burst drains over the usual gap between bursts.
export function createTextPacer(initial = "") {
  let target = initial;
  let shown = initial.length;
  let cursor = initial.length;
  let rate = 0;
  let gap = initialGapMs;
  let arrivedAt: number | undefined;
  let deadline = 0;
  let steppedAt = 0;

  const aim = (now: number) => {
    rate = (target.length - cursor) / Math.max(revealTickMs, deadline - now);
  };
  const snap = (text: string) => {
    target = text;
    shown = cursor = text.length;
  };

  return {
    get text() { return shown >= target.length ? target : target.slice(0, shown); },
    get pending() { return shown < target.length; },
    snap,
    // Returns false when the text was rewritten and had to be shown at once.
    push(text: string, now: number, finishing = false) {
      if (text === target) {
        if (finishing && shown < target.length && deadline > now + finishLagMs) {
          deadline = now + finishLagMs;
          aim(now);
        }
        return true;
      }
      if (!text.startsWith(target)) {
        snap(text);
        return false;
      }
      if (arrivedAt !== undefined) {
        const observed = now - arrivedAt;
        if (observed > 50 && observed < idleGapMs) gap = Math.min(maxLagMs, Math.max(minGapMs, gap * 0.5 + observed * 0.5));
      }
      arrivedAt = now;
      if (shown >= target.length) steppedAt = now - revealTickMs;
      target = text;
      deadline = now + (finishing ? Math.min(gap, finishLagMs) : gap);
      aim(now);
      return true;
    },
    step(now: number) {
      if (shown >= target.length) return target;
      if (now >= deadline) {
        shown = cursor = target.length;
        return target;
      }
      cursor = Math.min(target.length, cursor + rate * Math.max(0, now - steppedAt));
      steppedAt = now;
      if (cursor > shown) shown = wordEnd(target, cursor);
      return shown >= target.length ? target : target.slice(0, shown);
    },
  };
}

// The server sends stored events at once and then waits at least 500 ms before looking for new ones.
// Events in that first burst are history.
export const replayQuietMs = 300;

export function createReplayGate(openedAt: number) {
  let last = openedAt;
  let quiet = replayQuietMs + 150;
  let replaying = true;
  return (now: number) => {
    if (replaying && now - last > quiet) replaying = false;
    last = now;
    quiet = replayQuietMs;
    return replaying;
  };
}

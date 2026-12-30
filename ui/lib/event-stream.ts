// Gives out at most `max` slots. The last one in line goes first, because a thread opens at its last turn.
export function createSlots(max: number) {
  let used = 0;
  const waiting: (() => void)[] = [];
  return function take(signal: AbortSignal) {
    return new Promise<() => void>((resolve, reject) => {
      const start = () => {
        signal.removeEventListener("abort", cancel);
        used += 1;
        resolve(() => {
          used -= 1;
          waiting.pop()?.();
        });
      };
      const cancel = () => {
        waiting.splice(waiting.indexOf(start), 1);
        reject(signal.reason);
      };
      if (signal.aborted) return reject(signal.reason);
      if (used < max) return start();
      waiting.push(start);
      signal.addEventListener("abort", cancel, { once: true });
    });
  };
}

const healthyMs = 30_000;

// The server ends a quiet stream after 10 minutes. A connection that lasted this long worked, so the count starts again.
export function streamFailures(failures: number, openMs: number) {
  return openMs >= healthyMs ? 1 : failures + 1;
}

// At most `max` history reads run at once. The newest waiter goes first, since a thread opens at its end.
export function createLimiter(max: number) {
  let running = 0;
  const waiting: (() => void)[] = [];
  return (signal: AbortSignal) =>
    new Promise<() => void>((resolve, reject) => {
      const start = () => {
        signal.removeEventListener("abort", cancel);
        running++;
        let released = false;
        resolve(() => {
          if (released) return;
          released = true;
          running--;
          waiting.pop()?.();
        });
      };
      const cancel = () => {
        waiting.splice(waiting.indexOf(start), 1);
        reject(signal.reason);
      };
      if (signal.aborted) reject(signal.reason);
      else if (running < max) start();
      else {
        waiting.push(start);
        signal.addEventListener("abort", cancel, { once: true });
      }
    });
}

// A small least-recently-used store.
export function createHistoryCache<T>(max: number) {
  const entries = new Map<string, T>();
  return {
    get(key: string) {
      const value = entries.get(key);
      if (value !== undefined) {
        entries.delete(key);
        entries.set(key, value);
      }
      return value;
    },
    set(key: string, value: T) {
      entries.delete(key);
      entries.set(key, value);
      if (entries.size > max) entries.delete(entries.keys().next().value!);
    },
    delete: (key: string) => void entries.delete(key),
    clear: () => entries.clear(),
  };
}

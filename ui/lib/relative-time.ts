const MINUTE = 60 * 1000;
const units: [string, number][] = [
  ["y", 365 * 24 * 60 * 60 * 1000],
  ["mo", 30 * 24 * 60 * 60 * 1000],
  ["w", 7 * 24 * 60 * 60 * 1000],
  ["d", 24 * 60 * 60 * 1000],
  ["h", 60 * MINUTE],
  ["m", MINUTE],
];

// formatRelativeTime renders an ISO timestamp as a compact relative label such as "2h ago" or "in 3d".
// Returns "" for missing or invalid input.
export function formatRelativeTime(iso: string | null | undefined, now = Date.now()): string {
  if (!iso) return "";
  const time = Date.parse(iso);
  if (!Number.isFinite(time)) return "";
  const diff = time - now;
  const abs = Math.abs(diff);
  if (abs < MINUTE) return "just now";
  for (const [label, ms] of units) {
    if (abs >= ms) {
      const count = Math.floor(abs / ms);
      return diff < 0 ? `${count}${label} ago` : `in ${count}${label}`;
    }
  }
  return "just now";
}

const compactFormat = new Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 2 });

export function formatCompactNumber(value: number): string {
  return compactFormat.format(value);
}

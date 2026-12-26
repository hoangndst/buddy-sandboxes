const BINARY: Record<string, number> = {
  Ki: 1024,
  Mi: 1024 ** 2,
  Gi: 1024 ** 3,
  Ti: 1024 ** 4,
  Pi: 1024 ** 5,
  Ei: 1024 ** 6,
};

const DECIMAL: Record<string, number> = {
  n: 1e-9,
  u: 1e-6,
  m: 1e-3,
  k: 1e3,
  M: 1e6,
  G: 1e9,
  T: 1e12,
  P: 1e15,
  E: 1e18,
};

export function parseQuantity(value: string | undefined): number | null {
  if (!value) return null;
  const trimmed = value.trim();
  if (!trimmed) return null;
  const match = trimmed.match(/^([+-]?(?:\d+\.?\d*|\.\d+))([a-zA-Z]*)$/);
  if (!match) return null;
  const amount = Number(match[1]);
  if (!Number.isFinite(amount)) return null;
  const suffix = match[2];
  if (!suffix) return amount;
  const scale = BINARY[suffix] ?? DECIMAL[suffix];
  return scale ? amount * scale : null;
}

export function usagePercent(used: string | undefined, hard: string | undefined): number | null {
  const usedValue = parseQuantity(used);
  const hardValue = parseQuantity(hard);
  if (usedValue === null || hardValue === null || hardValue <= 0) return null;
  return Math.min(100, Math.max(0, Math.round((usedValue / hardValue) * 100)));
}

export function atHardLimit(used: string | undefined, hard: string | undefined): boolean {
  const usedValue = parseQuantity(used);
  const hardValue = parseQuantity(hard);
  if (usedValue === null || hardValue === null) return false;
  return usedValue >= hardValue && hardValue > 0;
}

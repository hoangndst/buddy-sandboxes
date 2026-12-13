export type HarnessProviderSummary = {
  id: string;
  provider?: string | null;
};

const builtinHarnessProviders: Record<string, string> = {
  codex: "openai",
  claude: "anthropic",
  "claude-code": "anthropic",
};

export function resolveHarnessProvider(
  harnessId: string,
  harnesses?: readonly HarnessProviderSummary[],
): string {
  const trimmed = harnessId.trim();
  if (!trimmed) return "";
  const matched = harnesses?.find((item) => item.id === trimmed);
  if (matched) return matched.provider?.trim().toLowerCase() ?? "";
  return builtinHarnessProviders[trimmed.toLowerCase()] ?? "";
}

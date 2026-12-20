export type DiscoveredCapabilities = {
  chatCompletions?: string;
  responsesApi?: string;
  supportedApiModes?: string[];
  recommendedApiMode?: string;
  probedAt?: string;
};

export type ApiModeCompatibility = {
  compatible: boolean;
  status: "compatible" | "incompatible" | "unknown";
  resolvedMode?: string;
  harnessSupported: string[];
  credentialSupported: string[];
  reason?: string;
};

const API_MODE_PREFERENCE = ["responses", "chat_completions"] as const;

export function isOpenAIDefaultHost(baseUrl?: string | null): boolean {
  const trimmed = (baseUrl ?? "").trim();
  if (!trimmed) return true;
  try {
    return new URL(trimmed).hostname.toLowerCase() === "api.openai.com";
  } catch {
    return false;
  }
}

function normalizeModes(modes?: readonly string[] | null): string[] {
  if (!modes?.length) return [];
  const out: string[] = [];
  for (const raw of modes) {
    const mode = raw.trim().toLowerCase();
    if (mode !== "responses" && mode !== "chat_completions") continue;
    if (!out.includes(mode)) out.push(mode);
  }
  return out;
}

function pickPreferredMode(candidates: readonly string[], preferred?: string | null): string | undefined {
  const pref = (preferred ?? "").trim().toLowerCase();
  if (pref && candidates.includes(pref)) return pref;
  for (const mode of API_MODE_PREFERENCE) {
    if (candidates.includes(mode)) return mode;
  }
  return candidates[0];
}

export function formatApiModeLabel(mode?: string | null): string {
  switch ((mode ?? "").trim().toLowerCase()) {
    case "responses":
      return "Responses API";
    case "chat_completions":
      return "Chat Completions";
    case "auto":
    case "":
      return "Auto";
    default:
      return String(mode);
  }
}

/**
 * Intersects harness-declared API modes with credential-pinned or discovered
 * API modes using global preference order (responses > chat_completions).
 */
export function resolveApiModeCompatibility(params: {
  harnessSupported?: readonly string[] | null;
  harnessPreferred?: string | null;
  credentialApiMode?: string | null;
  credentialDiscovered?: readonly string[] | null;
  credentialBaseUrl?: string | null;
}): ApiModeCompatibility {
  const harnessSupported = normalizeModes(params.harnessSupported);
  const pinned = (params.credentialApiMode ?? "").trim().toLowerCase();

  let credentialSupported: string[] = [];
  if (pinned === "responses" || pinned === "chat_completions") {
    credentialSupported = [pinned];
  } else {
    const discovered = normalizeModes(params.credentialDiscovered);
    if (discovered.length > 0) {
      credentialSupported = discovered;
    } else if (isOpenAIDefaultHost(params.credentialBaseUrl)) {
      credentialSupported = ["responses", "chat_completions"];
    }
  }

  if (harnessSupported.length === 0) {
    return {
      compatible: true,
      status: "compatible",
      resolvedMode: pickPreferredMode(credentialSupported),
      harnessSupported,
      credentialSupported,
    };
  }

  if (credentialSupported.length === 0) {
    return {
      compatible: true,
      status: "unknown",
      resolvedMode: pickPreferredMode(harnessSupported, params.harnessPreferred),
      harnessSupported,
      credentialSupported,
    };
  }

  const intersection = harnessSupported.filter((m) => credentialSupported.includes(m));
  if (intersection.length === 0) {
    return {
      compatible: false,
      status: "incompatible",
      harnessSupported,
      credentialSupported,
      reason: `Runtime requires ${harnessSupported.map(formatApiModeLabel).join(" or ")}; credential supports ${credentialSupported.map(formatApiModeLabel).join(" or ")}.`,
    };
  }

  return {
    compatible: true,
    status: "compatible",
    resolvedMode: pickPreferredMode(intersection, params.harnessPreferred),
    harnessSupported,
    credentialSupported,
  };
}

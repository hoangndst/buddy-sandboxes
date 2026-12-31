export type ExecutionError = {
  // One readable sentence.
  summary: string;
  // The full message, when the summary leaves something out.
  details?: string;
  // The full message laid out for reading.
  formatted?: string;
};

const shortLimit = 160;

const known: [RegExp, string][] = [
  [/^acquire runner:/i, "The sandbox could not be started."],
  [/^wake sandbox for resume:/i, "The sandbox could not be woken up."],
  [/^write [^:]+:/i, "Task inputs could not be copied into the sandbox."],
  [/^stream exec:/i, "The connection to the sandbox was lost."],
  [/^execution total deadline exceeded/i, "The execution ran out of time."],
  [/^worker heartbeat timeout/i, "The worker running this execution stopped responding."],
  [/^dispatcher shutting down/i, "The service restarted before this execution could resume."],
  [/^test oracle verification/i, "Verification did not pass."],
  [/^test oracle tampering/i, "Verification stopped because protected tests were changed."],
];

const causes: [RegExp, string][] = [
  [/deadline exceeded|timed out|timeout/i, "The request timed out."],
  [/connection refused|no such host|connection reset/i, "A service could not be reached."],
];

function sentence(text: string) {
  const trimmed = text.trim().replace(/[:;,]+$/, "");
  const capital = /^[a-z]+(\s|$)/.test(trimmed) ? trimmed[0].toUpperCase() + trimmed.slice(1) : trimmed;
  return /[.!?…)"'`\]]$/.test(capital) ? capital : `${capital}.`;
}

function clip(text: string) {
  if (text.length <= shortLimit) return text;
  const cut = text.slice(0, shortLimit);
  const space = cut.lastIndexOf(" ");
  return `${cut.slice(0, space > shortLimit / 2 ? space : shortLimit).trimEnd()}…`;
}

function decode(value: string) {
  try {
    return decodeURIComponent(value.replace(/\+/g, " "));
  } catch {
    return value;
  }
}

// Puts each wrapped cause and each query parameter on its own line.
export function formatExecutionError(message: string) {
  const text = message.trim();
  if (text.includes("\n")) return text;
  const parts: string[] = [];
  let rest = text;
  // Go errors chain short causes with ": ".
  for (let at = rest.indexOf(": "); at > 0 && at <= 80 && !/["{[]/.test(rest.slice(0, at)); at = rest.indexOf(": ")) {
    parts.push(rest.slice(0, at + 1));
    rest = rest.slice(at + 2);
  }
  parts.push(rest);
  return parts.join("\n")
    .replace(/(https?:\/\/[^\s"?]+)\?([^\s"]+)/g, (_, base: string, query: string) =>
      `${base}\n${query.split("&").map((part, index) => `  ${index ? "&" : "?"}${decode(part)}`).join("\n")}`)
    .replace(/": /g, '":\n');
}

export function describeExecutionError(message?: string | null): ExecutionError | undefined {
  const raw = message?.trim();
  if (!raw) return undefined;
  const match = known.find(([pattern]) => pattern.test(raw));
  const long = raw.length > shortLimit || raw.includes("\n") || /https?:\/\/\S{60,}/.test(raw);
  if (!match && !long) return { summary: sentence(raw) };
  if (match) {
    const at = raw.indexOf(":");
    if (at < 0 && !long) return { summary: match[1] };
    const cause = causes.find(([pattern]) => pattern.test(raw.slice(at + 1)));
    return { summary: cause ? `${match[1]} ${cause[1]}` : match[1], details: raw, formatted: formatExecutionError(raw) };
  }
  const firstLine = raw.split("\n")[0];
  // Stop before a URL or a quoted request, which rarely helps at a glance.
  const lead = firstLine.split(/:?\s*(?:(?:Get|Post|Put|Patch|Delete|Head)\s+)?"?https?:\/\//)[0].trim();
  const cause = causes.find(([pattern]) => pattern.test(raw));
  const head = clip(lead.length >= 12 ? lead : firstLine);
  const summary = cause && !cause[0].test(head) ? `${sentence(head)} ${cause[1]}` : sentence(head);
  return { summary, details: raw, formatted: formatExecutionError(raw) };
}

function isHtmlText(text: string): boolean {
  const trimmed = text.trimStart().toLowerCase();
  return (
    trimmed.startsWith("<!doctype") ||
    trimmed.startsWith("<html") ||
    trimmed.startsWith("<head") ||
    trimmed.startsWith("<body") ||
    /^<(?:div|h[1-6]|p|pre|title|meta|script|style)\b/i.test(trimmed)
  );
}

export function isHtmlResponse(response: Response, bodyText?: string): boolean {
  const contentType = response.headers.get("content-type")?.toLowerCase() ?? "";
  if (contentType.includes("text/html")) {
    return true;
  }
  if (response.ok && contentType.includes("text/plain")) {
    return false;
  }
  return bodyText !== undefined && isHtmlText(bodyText);
}

export function parseGatewayErrorText(
  rawText: string,
  status?: number,
  contentType?: string | null,
): string {
  if (contentType?.toLowerCase().includes("text/html") || isHtmlText(rawText)) {
    return status ? `Upstream gateway error (HTTP ${status})` : "Unexpected HTML response from gateway";
  }

  const trimmed = rawText.trim();
  if (!trimmed) {
    return status ? `Request failed (HTTP ${status})` : "Request failed";
  }

  try {
    const parsed: unknown = JSON.parse(trimmed);
    if (parsed && typeof parsed === "object") {
      const record = parsed as Record<string, unknown>;
      const candidate =
        typeof record.error === "string"
          ? record.error
          : typeof record.message === "string"
            ? record.message
            : typeof record.detail === "string"
              ? record.detail
              : "";
      if (candidate.trim()) {
        if (isHtmlText(candidate)) {
          return status ? `Upstream gateway error (HTTP ${status})` : "Request failed";
        }
        return candidate.trim();
      }
    }
  } catch {
    // Not JSON; fall through to plain text.
  }

  return trimmed;
}

export async function readGatewayError(response: Response): Promise<string> {
  const contentType = response.headers.get("content-type");
  if (contentType?.toLowerCase().includes("text/html")) {
    return `Upstream gateway error (HTTP ${response.status})`;
  }
  const text = await response.text();
  return parseGatewayErrorText(text, response.status, contentType);
}

export function shouldResumeSleepingThread(warmState?: string | null, warmSandboxName?: string | null) {
  return (warmState ?? "").trim().toLowerCase() === "sleeping" && Boolean(warmSandboxName?.trim());
}

export async function resumeSleepingThread(warmSandboxName: string) {
  const name = warmSandboxName.trim();
  if (!name) return;
  const response = await fetch(`/api/gateway/sandboxes/${encodeURIComponent(name)}/resume`, { method: "POST" });
  // Already waking, running, or suspending is the state this call wants.
  if (response.status === 409 || response.ok) return;
  const { readGatewayError } = await import("@/lib/gateway-error");
  throw new Error(await readGatewayError(response));
}

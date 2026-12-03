import "server-only";
import { getSession, buddyApiUrl } from "@/lib/session";

export async function gatewayGet<T>(path: string): Promise<T | null> {
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt || session.expiresAt < Date.now()) return null;
  const response = await fetch(buddyApiUrl(`/api/v1/${path}`), { headers: { Authorization: `Bearer ${session.buddyToken}`, Accept: "application/json" }, cache: "no-store" });
  if (response.status === 401) return null;
  if (!response.ok) throw new Error(`Buddy API returned ${response.status}`);
  return response.json();
}

import { connection } from "next/server";
import { AcceptInvitation } from "@/app/invitations/accept/accept-invitation";
import { apiFetch } from "@/lib/auth-flow";
import { getSession } from "@/lib/session";

export const instant = false;

function sessionHasLiveToken(token?: string, expiresAt?: number) {
  return Boolean(token && expiresAt && expiresAt > Date.now());
}

type Preview = { namespace: string; namespaceDisplayName?: string; invitedEmail: string; role: string; expiresAt: string };

export default async function AcceptInvitationPage({ searchParams }: PageProps<"/invitations/accept">) {
  await connection();
  const params = await searchParams;
  const rawToken = params.token;
  const token = typeof rawToken === "string" ? rawToken : "";
  const session = await getSession();
  let preview: Preview | undefined;
  let error = "";
  if (!token || token.length > 512) error = "This invitation link is invalid or has expired.";
  else {
    const response = await apiFetch(`/api/v1/invitations/verify?token=${encodeURIComponent(token)}`).catch(() => null);
    if (!response) error = "Buddy API is unavailable. Try again shortly.";
    else if (!response.ok) error = response.status === 404 ? "This invitation link is invalid or has expired." : "Could not verify this invitation.";
    else preview = await response.json() as Preview;
  }
  const signedIn = sessionHasLiveToken(session.buddyToken, session.expiresAt);
  return <AcceptInvitation token={token} preview={preview} signedIn={signedIn} error={error}/>;
}

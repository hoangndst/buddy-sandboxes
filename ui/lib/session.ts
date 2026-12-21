import "server-only";
import { cache } from "react";
import { cookies } from "next/headers";
import { getIronSession, type SessionOptions } from "iron-session";

export type NamespaceSummary = {
  name: string;
  displayName?: string;
  role: string;
  isDefault: boolean;
  memberCount?: number;
  isShared?: boolean;
};

export type UserIdentity = {
  id?: string;
  user: string;
  username?: string;
  email: string;
  namespace?: string;
  activeNamespace?: string;
  activeNamespaceDisplayName?: string;
  namespaces?: NamespaceSummary[];
  activeNamespaceRole?: "owner" | "admin" | "member" | string;
  ownedNamespaces?: number;
  maxOwnedNamespaces?: number | null;
  effectiveMaxOwnedNamespaces?: number;
  role?: string;
  roles?: string[];
  authMode?: string;
  externalIdentities?: Array<{ provider: string; login?: string }>;
};

type BuddySession = { buddyToken?: string; identity?: UserIdentity; activeNamespace?: string; expiresAt?: number };

function options(): SessionOptions {
  const password = process.env.SESSION_PASSWORD;
  if (!password || password.length < 32) throw new Error("SESSION_PASSWORD must be at least 32 characters");
  return {
    password,
    cookieName: process.env.NODE_ENV === "production" ? "__Host-buddy_session" : "buddy_session",
    ttl: 7 * 24 * 60 * 60,
    cookieOptions: { httpOnly: true, secure: process.env.NODE_ENV === "production", sameSite: "lax", path: "/", maxAge: 7 * 24 * 60 * 60 },
  };
}

export const getSession = cache(async () => {
  return getIronSession<BuddySession>(await cookies(), options());
});

export type { BuddySession };

export function buddyApiUrl(path: string) {
  const base = process.env.BUDDY_API_URL;
  if (!base) throw new Error("BUDDY_API_URL is not configured");
  return new URL(path, base.endsWith("/") ? base : `${base}/`);
}

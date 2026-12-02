# Buddy Sandboxes Console

Browser console built with Bun, Next.js, and shadcn/ui. All Buddy API calls go through server-side Next.js handlers.

## Local development

1. Copy `.env.example` to `.env.local` and set `BUDDY_API_URL` (the API root ending in `/api/v1`) and a random `SESSION_PASSWORD` (32+ characters).
2. From `ui/`, run `bun install` and `bun run dev`.
3. Open `http://localhost:3000` and sign in with a Buddy API token.

The token is exchanged for a browser session. The session token is held in an encrypted, HttpOnly cookie. HTTPS is required in production.

The HTTP BFF proxies the `/api/v1` API and streams archive transfers. The browser terminal requests a single-use ticket through the BFF, then connects directly to the Buddy API WebSocket endpoint. Configure `BUDDY_WS_ALLOWED_ORIGINS` on the API with the exact console origin.

## Vercel previews

Import this repository into Vercel and set the project root directory to `ui`. Vercel detects Next.js and creates a preview deployment for pull requests after the GitHub repository is connected.

Set `BUDDY_API_URL` and a random `SESSION_PASSWORD` of at least 32 characters in the Preview environment. Set the same variables for Production when a production deployment is needed. Keep the password out of Git.

The Buddy API accepts exact WebSocket origins. Vercel deployment URLs can change between builds, so use a stable preview domain and add that exact origin to `BUDDY_WS_ALLOWED_ORIGINS` if browser terminal access is needed in previews.

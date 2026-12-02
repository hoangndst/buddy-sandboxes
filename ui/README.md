# Buddy Sandboxes Console

Buddy Sandboxes Console is a web interface for developers and platform teams to create and operate Buddy sandboxes.

It can:

- Create sandboxes from Codex, Claude Code, or custom images, with an optional Git repository.
- Inspect sandbox configuration, runtime details, files, processes, and sessions.
- Open an interactive terminal in a sandbox.
- Submit tasks and inspect their executions.
- Manage provider and Git credentials, agent profiles, API tokens, and users with the required permissions.
- Send Buddy API requests through server-side handlers and keep the browser session in an HTTP-only cookie.

## Vercel

The Vercel project uses `ui` as its root directory. `main` is the production branch; other branches and pull requests use Preview deployments.

Set `BUDDY_API_URL` and `SESSION_PASSWORD` for Preview deployments. Set them for Production when deploying `main`. `BUDDY_API_URL` must end in `/api/v1`. `SESSION_PASSWORD` must contain at least 32 characters and should be stored as a sensitive environment variable.

The browser terminal connects to the Buddy API over WebSocket. Add the exact console origin to the API's `BUDDY_WS_ALLOWED_ORIGINS` setting.

## Requirements

| Requirement | Version or value |
| --- | --- |
| Node.js | 20.9 or newer |
| Bun | 1.4.5 |
| Buddy API | Reachable API root ending in `/api/v1`, with browser session and WebSocket ticket endpoints enabled |
| `SESSION_PASSWORD` | Random value with at least 32 characters |

## Install and run

1. From the repository root, enter the UI directory and copy the environment template:

   ```sh
   cd ui
   cp .env.example .env.local
   ```

2. Set `BUDDY_API_URL` in `.env.local`. Generate a session password with `openssl rand -base64 48` and set it as `SESSION_PASSWORD`.

3. Install dependencies and start the development server:

   ```sh
   bun install
   bun run dev
   ```

4. Open `http://localhost:3000` and sign in with a Buddy API token.

# Buddy Sandboxes Console

Buddy Sandboxes Console is a web interface for developers and platform teams to create and operate Buddy sandboxes.

It can:

- Create sandboxes from Codex, Claude Code, or custom images, with an optional Git repository.
- Inspect sandbox configuration, runtime details, files, processes, and sessions.
- Open an interactive terminal in a sandbox.
- Submit tasks and inspect their executions.
- Switch between light, dark, and system mode and eight color themes. The browser keeps the choice in local storage.
- Manage provider and Git credentials, agents, API tokens, and users with the required permissions.
- Send Buddy API requests through server-side handlers and keep the browser session in an HTTP-only cookie.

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

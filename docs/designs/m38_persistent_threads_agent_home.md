# Persistent Agent Threads, Agent Home, and Warm Pool Architecture

## 1. Problem Statement

Buddy Sandboxes executes each `Task` as an isolated one-shot pod run:
1. Follow-up prompts cannot reference prior turns in a multi-turn conversation.
2. Users cannot inspect or manage an agent's persistent namespace-level memory ("Agent Home") directly via the API or CLI.
3. Stateless scratch tasks and sequential thread turns cold-boot a new pod on every run instead of reusing warm capacity with an `idle_ttl` scale-to-zero policy.

## 2. Delivery Phases

This architecture is delivered in three focused pull requests:

1. **PR 1 (Core Threads, Multi-Turn Context, Agent Home API/CLI)**:
   - `threads` table and `tasks.thread_id` / `executions.thread_id` / `executions.harness_session_id` schema.
   - Execution-level serialization per `thread_id` in `ClaimNextExecution`.
   - Gateway-managed multi-turn conversation history injection into `PlanWithExecution`.
   - REST and CLI management for `/api/v1/threads` and `/api/v1/agents/{id}/memories` (Agent Home).
2. **PR 2 (Warm Thread Pods, Sleep/Wake, Auto-Thread Workspace, and `SandboxPool`/`SandboxLease` Scratch Wiring)**:
   - Dedicated `TaskSpec.ProviderEnv` delivery channel with per-turn broker capability issuance and immediate post-turn revocation, keeping `Sandbox` `creationID` pinned to the sandbox lifetime.
   - Single-owner warm thread `Sandbox` retention (`idle_ttl_seconds`, `idle_expires_at`) with atomic DB state machine (`none | waking | running_turn | idle_warm | suspending | sleeping`), sleep/wake via `Spec.Suspend`, inline PVC (`Ephemeral: false, Size: "5Gi", ReclaimPolicy: Delete`) when `thread.WorkspaceName == ""`, and preemptive workspace eviction.
   - `SandboxPool` / `SandboxLease` claiming strictly for stateless scratch tasks (`workspace_name == ""` and `thread_id == ""`) with `AllowAPIBroker` on `SandboxTemplateSpec`.
3. **PR 3 (Web Console UI)**:
   - Thread conversation view, Agent Home memory editor, and warm/idle status indicators.

## 3. PR 1 System Architecture

### 3.1 PostgreSQL Schema (`038_agent_threads.sql`)

- **`threads` table**:
  - `id text PRIMARY KEY`
  - `namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE`
  - `user_id text REFERENCES users(id) ON DELETE SET NULL`
  - `agent_id text REFERENCES agents(id) ON DELETE SET NULL`
  - `workspace_name text NOT NULL DEFAULT ''`
  - `title text NOT NULL DEFAULT ''`
  - `harness_session_id text NOT NULL DEFAULT ''`
  - `status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived'))`
  - `created_at timestamptz NOT NULL DEFAULT now()`
  - `updated_at timestamptz NOT NULL DEFAULT now()`
  - `last_task_at timestamptz`
- **Indexes on `threads`**:
  - `(namespace, user_id, updated_at DESC, id DESC)` for scoped listing.
- **`tasks` and `executions` extensions**:
  - `tasks.thread_id text REFERENCES threads(id) ON DELETE SET NULL`
  - `executions.thread_id text REFERENCES threads(id) ON DELETE SET NULL`
  - `executions.harness_session_id text NOT NULL DEFAULT ''`
  - `executions_active_thread_idx` UNIQUE partial index on `executions(thread_id) WHERE thread_id IS NOT NULL AND status IN ('running', 'verifying')`.
  - `executions_scheduled_thread_idx` partial index on `executions(thread_id, created_at) WHERE thread_id IS NOT NULL AND status = 'scheduled'`.
- **Grants & Schema Gate**:
  - Grant `SELECT, INSERT, UPDATE, DELETE` on `threads` to `buddy_runtime` when the role exists.
  - Register `038_agent_threads.sql` in `RequireCurrentSchema()`.

### 3.2 Thread Serialization & Multi-Turn Context

- **Execution Serialization**: `ClaimNextExecution` adds a `NOT EXISTS` check on `executions` for matching `thread_id` in `('running', 'verifying')` and handles SQLSTATE `23505` on `executions_active_thread_idx`, matching existing `workspace_name` serialization. Follow-up tasks queue naturally in Postgres without returning `409 Conflict`.
- **Multi-Turn Context Injection**: When `TaskDispatcher` prepares `PlanWithExecution` for a task with `thread_id != ""`, it queries the most recent completed turns (`tasks.prompt` + `executions.response`, up to 10 turns and capped at 32 KiB total) for that `thread_id` and injects them as a structured conversation history section in `SystemPromptText`. This works uniformly across all built-in and custom harnesses without storing large `bytea` tarballs in Postgres or overflowing the 64 MiB `/run/buddy` tmpfs.
- **Task Inheritance**: `CreateTaskHandler` resolves `threadId` before `validateTaskAgent` / `validateTaskCredential`:
  - Rejects cross-namespace threads (`404`/`403`), threads owned by another user (`403` unless namespace `owner`/`admin` or platform `admin`), or `archived` threads (`409`).
  - Inherits `agentId` and `workspaceName` from the thread when omitted, and rejects mismatched values (`400`/`409`) when explicitly provided.

### 3.3 Agent Home (Reusing `agent_memories`)

Instead of duplicating persistent agent state with tarball blobs, Agent Home builds directly on `agent_memories`:
- Row-level `(agent_id, namespace, workspace_name, memory_key)` upserts avoid last-writer-wins races when an agent runs concurrent tasks across different workspaces.
- `TaskDispatcher.loadAgentMemoriesForPlan` already loads namespace-global (`workspace_name = ''`) and workspace-specific memories into `/run/buddy/memory.md` and `SystemPromptText`, and `ResultSpec.ProposedMemories` persists agent-authored updates after each run.
- PR 1 exposes `GET /api/v1/agents/{id}/memories`, `PUT /api/v1/agents/{id}/memories`, and `DELETE /api/v1/agents/{id}/memories/{key}` (gated to namespace `owner`/`admin` or platform `admin` for writes, and namespace members for reads) plus `buddy-sbx` CLI commands.

## 4. API Contract (PR 1)

- `POST /api/v1/threads`: Create a thread (`agentId`, optional `workspaceName`, optional `title`).
- `GET /api/v1/threads`: List threads in the active namespace (filterable by `agentId`, `workspaceName`, `status`).
- `GET /api/v1/threads/{id}`: Fetch thread details and ordered turns (`tasks` + execution summary/response).
- `PATCH /api/v1/threads/{id}`: Update `title` or `status` (`active` / `archived`).
- `DELETE /api/v1/threads/{id}`: Delete a thread (`tasks.thread_id` becomes `NULL` via `ON DELETE SET NULL`).
- `POST /api/v1/tasks`: Accept optional `threadId` on `CreateTaskRequest`; return `threadId` on `TaskResponse`.
- `GET /api/v1/agents/{id}/memories`: List persistent memories (Agent Home) for an agent in the active namespace.
- `PUT /api/v1/agents/{id}/memories`: Upsert one or more memory keys (`workspaceName`, `key`, `content`).
- `DELETE /api/v1/agents/{id}/memories/{key}`: Remove a memory key.

## 5. Security Boundaries

- **Namespace & Owner Isolation**: Threads are strictly scoped to `(namespace, user_id)`. Only the thread creator (or namespace `owner`/`admin` / platform `admin`) can read, modify, delete, or submit tasks to a thread.
- **No Unsanitized Env Injection**: User-configured `Agent.Env` continues to pass through `sanitizeAgentEnv` and `setupAgentRunEnv`, keeping `BUDDY_*`, `OPENAI_*`, and `ANTHROPIC_*` stripped.
- **Prompt History Bounding**: Injected thread history is strictly bounded (max 10 turns, 32 KiB) and clearly delimited as prior conversation turns so prompt sizes remain predictable.

## 6. Acceptance Criteria (PR 1)

1. Migration `038_agent_threads.sql` passes `RequireCurrentSchema()` and grants runtime permissions to `buddy_runtime`.
2. Submitting two concurrent tasks to the same `thread_id` queues the second execution until the first reaches a terminal state (`ClaimNextExecution` test).
3. Turn 2 on a thread receives Turn 1's prompt and response context in `SystemPromptText` and completes cleanly.
4. `GET/PUT/DELETE /api/v1/agents/{id}/memories` and `/api/v1/threads` enforce namespace membership and RBAC, and pass OpenAPI/CLI doc generation (`make verify-docs`).
5. `make manifests generate && make fmt vet && make test && make lint` pass, and live verification succeeds on KinD cluster `dell-cluster`.

## 7. PR 2 Architecture: Warm Thread Pods, Sleep/Wake, and `SandboxPool` Scratch Wiring

### 7.1 Thread Sleep/Wake and Auto-Workspace Lifecycle

- **Omit `MaxDurationSeconds` on warm thread `Sandbox`es**: `MaxDurationSeconds` is an absolute wall-clock deadline from `FirstPodStartTime` that continues ticking while `Suspended`. Per-turn timeouts are enforced by `TaskDispatcher` (`harnessCtx` + `buddy-runner stop`), while idle cleanup is handled by the `Idle-TTL` sweeper.
- **Auto-Thread Workspace (`thread.WorkspaceName == ""`)**: Provision an inline PVC (`Workspace{Ephemeral: false, Size: "5Gi", ReclaimPolicy: WorkspaceReclaimDelete}`) on the thread `Sandbox`. This satisfies `SandboxSpec` suspension CEL rules, preserves `/workspace` files across sleep/wake (`Spec.Suspend = true/false`), and uses Kubernetes `OwnerReference` GC when the thread is deleted.
- **Preemptive Workspace Eviction (`thread.WorkspaceName != ""`)**: While `idle_warm`, a thread `Sandbox` holds the RWO `Workspace` PVC. When a non-thread task or another thread needs that `Workspace`, `TaskDispatcher` sets `Spec.Suspend = true` on the `idle_warm` thread `Sandbox` and waits for `SuspensionPhase == Suspended` (releasing `BoundSandboxRef`) before dispatching.

### 7.2 Per-Turn Broker Credentials on Warm and Resumed Pods

- **`TaskSpec.ProviderEnv`**: Control-plane-only environment map delivered in `/run/buddy/task.json`. `cmd/buddy-runner/agent_run.go` (`setupAgentRunEnv`) applies `ProviderEnv` after filtering `BUDDY_*`, `OPENAI_*`, and `ANTHROPIC_*` from user-supplied `TaskSpec.Env`.
- **Stable `creationID` Across Turns and Resumes**: Generate `sandboxes.buddy.io/creation-id` once at thread `Sandbox` creation and pass that same `creationID` to `BuildProviderBinding` on every turn (Turn 1, Turn 2 warm, Turn 3 after `Suspend` -> `Resume`). `Sandbox.UID` survives `Suspend` -> `Resume` even when the Pod UID changes. Revoke the prior turn's capability hash immediately after each turn finishes.

### 7.3 Multi-Replica DB State Machine (`039_thread_warm_sandboxes.sql`)

Add to `threads`:
- `warm_sandbox_name text NOT NULL DEFAULT ''`
- `warm_state text NOT NULL DEFAULT 'none' CHECK (warm_state IN ('none', 'waking', 'running_turn', 'idle_warm', 'suspending', 'sleeping'))`
- `idle_expires_at timestamptz`

Concurrency invariants:
- `ClaimNextExecution`: Locks `threads` (`FOR UPDATE`) when `e.thread_id IS NOT NULL`, requires `warm_state IN ('none', 'idle_warm', 'sleeping')`, and transitions to `waking`.
- `TaskDispatcher`: Transitions `waking -> running_turn` once the pod is ready, and `CompleteExecution` transitions `running_turn -> idle_warm` with `idle_expires_at = NOW() + idleTTL`.
- `Idle-TTL` Sweeper: Claims expired `idle_warm` rows (`FOR UPDATE SKIP LOCKED`), transitions `idle_warm -> suspending`, patches `Spec.Suspend = true`, and sets `warm_state = 'sleeping'`. Also recovers stuck `suspending` rows (`updated_at < NOW() - 30s`) and cleans up orphaned thread `Sandbox`es.
- `ReapOrphanExecutions`: Resets `waking`/`running_turn` back to `idle_warm` (if `warm_sandbox_name != ''`) or `none`.
- `DeleteThread`: Rejects with `409 Conflict` if `warm_state IN ('waking', 'running_turn', 'suspending')` or any task is `pending`/`running`; deletes the K8s `Sandbox` CR (triggering inline PVC GC).

### 7.4 `SandboxPool` / `SandboxLease` for One-Off Scratch Tasks

- Add `AllowAPIBroker bool` (`json:"allowAPIBroker,omitempty"`) to `SandboxTemplateSpec` (`api/v1alpha1/sandboxpool_types.go`) and propagate it in `buildStandbySandbox` (`internal/controller/sandboxpool_controller.go`).
- `TaskDispatcher` claims a `SandboxLease` only when `thread_id == ""`, `workspace_name == ""`, `len(task.TestOracle) == 0`, `!plan.IsCustomHarness`, and a namespace `SandboxPool` matches `Template.Image == plan.Image && Template.AllowAPIBroker`.
- On lease bind: patch `sandboxes.buddy.io/creation-id` onto the claimed `Sandbox`, activate the broker capability against `sbx.UID`, deliver `TaskSpec.ProviderEnv`, and set `lease.Spec.Released = true` on completion.

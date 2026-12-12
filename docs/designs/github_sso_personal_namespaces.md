# GitHub Sign-In and Personal Namespace Provisioning

## Overview

Buddy currently authenticates users with administrator-issued bearer tokens. User creation also assumes an operator has already enabled a Kubernetes namespace. This design adds GitHub sign-in, browser-approved CLI authentication, and automatic personal namespace provisioning while preserving token-based login.

Each new account receives a personal namespace. The API reserves the account and publishes a namespaced `Tenant` object. The existing controller manager provisions the namespace and reports readiness through the status subresource.

## Goals

- Allow open GitHub registration when enabled by the installation.
- Resolve provider identities by immutable GitHub account ID. Do not link accounts by email, login, or display name.
- Reuse one Buddy account and namespace across repeated sign-ins, retries, and CLI device approvals.
- Let administrators create ordinary users with a generated personal namespace.
- Keep administrator-issued API tokens and existing token-based UI and CLI login available.
- Issue browser sessions using the current session lifetime and browser-approved Buddy CLI credentials with a 90-day default expiry.
- Bound registration and provisioning with shared, installation-configured capacity limits.

## Non-Goals

- Google sign-in, teams, shared namespaces, invitations, or administrator approval of public registrations.
- Creating sandboxes, workspaces, or PVCs during account registration.
- Using GitHub access tokens to authorize Buddy API requests.
- Automatic account linking based on profile attributes.
- Automatic namespace deletion or user data reassignment.
- Importing existing namespaces into newly provisioned accounts.
- Universal tenant capacity values or a guarantee of physical workload placement.
- Automatic CLI credential refresh.

## Critical User Journeys

### GitHub sign-in

- **Given:** GitHub sign-in and public registration are enabled and required policy and capacity settings are present.
- **When:** A user completes GitHub authorization.
- **Then:** An existing provider mapping returns its Buddy account. A new identity reserves one account and namespace, then receives a browser session only after the namespace is ready.

### Link an existing account

- **Given:** A user is signed in to Buddy with an existing credential.
- **When:** They explicitly link GitHub and complete provider authorization.
- **Then:** The provider subject is attached to that Buddy user if it is not linked elsewhere. The existing user ID, namespace, role, resources, and credentials remain unchanged.

### CLI sign-in

- **Given:** The user can approve a request in a browser.
- **When:** They run `buddy-sbx login <endpoint>` without a token and approve the displayed device code.
- **Then:** The CLI receives one Buddy bearer credential, stores it in the existing protected configuration, verifies it with `/auth/whoami`, and reports its expiration. Existing `--token`, `--token-file`, and `--local` flows remain available.

### Administrator user creation

- **Given:** An administrator is authenticated and the installation has capacity.
- **When:** They run `buddy-sbx create user <display-name>` without `--namespace`.
- **Then:** Buddy creates the reservation and provisions a personal namespace. The command waits for readiness within a bounded timeout and reports the user, namespace, and status. If it remains pending, inspect it with `buddy-sbx get provisioning <operation-id>` while the controller retries automatically. Token issuance remains a separate command.

The command rejects `--namespace` with a message explaining that new users receive a generated personal namespace. Existing assignments are unchanged. `buddy-api namespace enable` does not transfer ownership of a namespace and cannot be used to assign an enabled but unassigned namespace to a new account.

### Capacity exhausted

- **Given:** The configured tenant or concurrent provisioning limit is reached.
- **When:** A signup or administrator request attempts to reserve capacity.
- **Then:** The API returns a retryable `429` with `Retry-After`. It creates no tenant reservation, identity mapping, namespace assignment, capacity charge, or credential. The user starts a new login after capacity becomes available.

## Technical Design

### Identity and durable provisioning

GitHub is the first external identity provider. Buddy uses the immutable numeric GitHub account ID as the provider subject and requests no repository scope. Provider email and login are profile information, not identity keys.

PostgreSQL owns account identity, capacity and activation. Registration locks the shared capacity row and reserves a generated namespace, user ID, policy snapshot and operation ID in one transaction. Pending and active users consume tenant slots. Concurrent requests for the same GitHub subject join one operation. The CLI supplies an idempotency key for each creation request.

### Tenant reconciliation

The API publishes the reservation as a `Tenant` in `buddy-sandboxes-system`. The name is the assigned namespace. An immutable spec carries the user ID, operation ID, policy version, policy digest and a database-issued proof. The API retries delivery under a renewable database lease and records the UID returned by Kubernetes. A namespaced object-count quota independently limits the number of Tenants.

The controller verifies the proof and matches the policy digest against installation settings. It creates a namespace, default-deny NetworkPolicy, ResourceQuota, LimitRange and a RoleBinding for the API. Sandbox policies authorize individual network paths. The namespace has no owner reference to the Tenant. Removing a Tenant does not delete the namespace, workspaces or volumes.

The API activates a user only after the current Tenant generation reports a fresh Ready condition. It pins both Kubernetes UIDs. A conflict, policy drift, missing namespace or stale verification prevents access. Fix drift on the original resources. A replacement namespace with the same name cannot inherit the account.

The controller shares the manager ServiceAccount. Admission policies limit namespace names and RoleBinding subjects. Only the API publishes reservations, and only the manager updates Tenant status. The manager has no database credentials. The migration owner manages the proof key independently of the API login.

See [personal namespace installation](../../config/tenancy/README.md) for installation requirements and configuration.

### Persistent state and database access

PostgreSQL stores external identity mappings, provisioning operations, tenant and concurrent-provisioning slots, OAuth transactions, browser handoffs, login attempts, CLI device authorizations, and Buddy credentials. Provisioning states are `pending`, `retry_backoff`, `ready`, `conflict`, `repair_required`, or `cancelled`; an external identity moves from `pending` to `active` only with user activation. The external identity key is unique by issuer and immutable subject; its pending state names exactly one operation and reserved Buddy user. Each operation stores its source, actor, request idempotency key and payload hash, reserved namespace, policy version, current stage, retry state, lease owner/expiry/generation, and bounded failure code. OAuth state and device-code values are stored as hashes. The GitHub PKCE verifier must be available during the callback, so it is encrypted at rest and deleted after the transaction is consumed or expires. Handoff and login-attempt secrets are stored as hashes and consumed once. Device records store the user-code hash, device-secret hash, client label, authenticated approver, decision, poll interval, expiry, and redemption state.

The token table adds kind `cli` and device/client label metadata. A CLI credential expires 90 days after issuance and has no refresh credential. Existing `api` and `session` rows retain their expiry and validation behavior. Owner token listings include kind, client label, creation time, last use, expiry, revoked state, and current-token marker.

The namespace registry gains an explicit readiness state. Existing enabled namespace rows migrate as ready, preserving current users. New managed namespaces enter the registry as ready only in the activation transaction. During repair, the registry row becomes unready and authentication rejects its user; API caches list only ready namespaces. After policy repair, a readiness transaction marks the same row ready again.

Existing namespaces retain their original assignments and do not require periodic Tenant verification.

### Browser GitHub authentication

The UI remains a backend-for-frontend (BFF). It generates random browser state and a handoff verifier, then stores both in short-lived Secure, HttpOnly, SameSite=Lax state. It sends the state and the verifier's S256 challenge to the API. The API stores only a hash of the state, generates and persists the GitHub PKCE verifier, and records the handoff challenge, intent, fixed UI callback, and expiry. Linking transactions also store the authenticated Buddy principal from the bearer credential used to initiate linking.

The API callback consumes GitHub state once, exchanges the authorization code server-side, fetches the authenticated user's immutable numeric ID, and discards the provider token. The API uses fixed GitHub authorization, token, and user endpoints, validates TLS certificates with a minimum of TLS 1.2, and applies bounded connect/response timeouts of 10 seconds and an overall callback budget of 30 seconds. It routes token and user requests through Buddy's existing egress gateway using an in-memory signed token with an expiry no longer than two minutes, restricted to `github.com` and `api.github.com`; direct public egress from the API pod remains blocked. Provider redirects are disabled. Any explicitly supported redirect must be rechecked against the fixed host and endpoint allowlist. Response bodies have strict size limits. A timeout or provider rate limit fails the current transaction with a safe retry result; it does not retry a one-time code exchange automatically. The API redirects only to the configured UI callback with a one-time handoff code and original state. The BFF checks its saved state and exchanges the code with the verifier through its server channel. The API returns an existing Buddy session only for an active user. If a new account is still provisioning, it returns a narrowly scoped login-attempt capability, not an API session; the BFF stores it server-side, polls, and completes the attempt after activation.

The BFF stores the Buddy session in its existing encrypted HttpOnly cookie. It does not expose a Buddy bearer or GitHub token to browser JavaScript. Existing token-to-session login remains available. Callback origins and return destinations are fixed installation configuration; arbitrary `return_to`, user IDs, or origins do not select an account or redirect.

A login-attempt capability has at least 256 bits of randomness, is stored as a hash, and is bound to one login-attempt ID and provisioning operation. It has a short absolute lifetime and no role, namespace, user-management, sandbox, credential, refresh, or WebSocket authority. A dedicated middleware, separate from ordinary Buddy token authentication, serves only the exact login-attempt status and one-time completion routes; it verifies the requested ID matches the stored capability. It is not an `identity.Principal`, cannot call `/auth/whoami`, and cannot reach generic bearer or namespace-scoped routes. The BFF stores it in its protected server-side session state, never in browser JavaScript or the callback URL. Database uncertainty rejects status and completion and cannot result in session issuance.

### CLI device authorization

The CLI requests a device authorization and receives a high-entropy device secret, a checksummed user code, a fixed verification URL, polling interval, and expiry. It displays the URL and code for the user to open in a browser. The URL may contain the user code, never the device secret. The API derives the verification URL from the installation's `BUDDY_CLI_VERIFICATION_URI` setting and rejects device authorization when it is unset. Installations behind trusted proxies configure their proxy CIDRs with `BUDDY_TRUSTED_PROXY_CIDRS`; forwarded client addresses are used only when the direct peer matches that allowlist.

The browser requires an authenticated Buddy user and an explicit approval action. Before approval, it shows the configured gateway endpoint, the signed-in Buddy account, the requesting CLI client and device label, request time, and that approval grants a Buddy bearer credential for up to 90 days. The device label is supplied by the CLI and is displayed as unverified text; it cannot change the request's permissions. The approval decision is bound to that persisted device request; existing browser login state does not approve automatically. A new GitHub user can complete GitHub login first; device approval remains pending until namespace provisioning is ready.

The API stores only a hash of the device secret. User codes have a checksum, a 10-minute expiry, strict attempt limits, generic invalid-code responses, and global and per-source throttling. The approval page reveals no account or request details until authentication and successful code lookup. Before approval it displays the gateway origin, exact code, authenticated Buddy account and namespace, CLI label, credential kind, 90-day expiry, and the effective ordinary API and sandbox permissions. It states that approval grants no GitHub or repository credential. A user gesture on the Approve button is required; entering the code or having an existing browser session does not approve the request. The API binds approval to the authenticated principal and persisted device record; the browser cannot submit a user ID, role, namespace, scope, expiry, or token kind. Conditional state transitions ensure only one approval, denial, and redemption wins. Early polling returns `slow_down`; other states include pending, denied, and expired. Redemption rechecks account and namespace readiness. On approval and readiness, the API creates one opaque `cli` credential and returns it once. The CLI saves it only after successful verification and uses atomic configuration replacement while preserving the existing file permissions. If a one-time response is lost, the user starts a new login; Buddy does not persist a replayable plaintext token.

### Credentials and revocation

Browser GitHub login creates the existing `session` token kind with its current 12-hour idle lifetime and seven-day absolute lifetime. CLI approval creates a separate `cli` token kind with a 90-day default expiry, device label, owner-visible metadata, and owner revocation. The database kind constraint is extended additively. Existing `api` tokens retain current issuance and authentication behavior, and old CLI/SDK clients continue to send opaque bearer credentials.

Owners can list credential kind, label, creation time, last use, expiry, revoked state, and current credential. A browser session may revoke credentials of kind `cli` or `session` owned by the same Buddy user; it cannot revoke administrator-issued `api` credentials. Admin token management remains unchanged. Disabled users invalidate every token kind.

The purpose-bound WebSocket ticket path accepts `session` and `cli` credentials, retains its short 30-second lifetime, and checks owner, expiry, revocation, account status, namespace, purpose, and target at issuance and redemption. Login-attempt capabilities cannot issue tickets. Every upgraded WebSocket or terminal connection is associated with its authenticating token ID. Active token validity is rechecked in batches at intervals no greater than 15 seconds on every API replica. Expiry, revocation, or user disablement cancels matching stream contexts and closes connections within 30 seconds while the identity database is available. On a database error or timeout, the gateway fails closed: new ticket issuance/redemption is rejected and active streams with indeterminate validity are closed on the failed check. Database notifications may accelerate closure but are not the only enforcement mechanism. Raw token values are never stored in stream registries or logs.

### Capacity and watch cost

The tenant limit is an installation-supported aggregate demand budget, not a promise that physical resources are reserved. ResourceQuota and LimitRange limit consumption but do not reserve schedulable capacity. Operators select tenant, concurrency, signup rate, resource, and storage limits from measured workload and cluster capacity.

Until the API replaces its per-namespace Sandbox informer design, the tenant cap must also account for empty namespaces, active sandboxes, API replica count, list/watch latency, and API-server throttling. Only activated namespaces enter the API namespace registry and informer cache. A shared namespace-indexed informer may reduce watch growth later, but does not remove tenant or resource budgets. Signup remains disabled if required policy or capacity settings are absent.

Enabling GitHub sign-in requires a GitHub OAuth client ID and secret, an externally reachable HTTPS API callback, a fixed UI BFF callback, the signed egress-gateway service and key, supported cluster admission enforcement, baseline namespace policies, and measured capacity limits. Registration is disabled by default and remains unavailable when any required value or security control is missing.

## API Contract

Public OAuth, handoff, device initiation, and device polling routes are registered outside the API's generic bearer-authentication middleware. They use endpoint-specific transaction proofs and global rate limits. Login-attempt status and completion use a separate middleware that accepts only the scoped capability and exact routes. Link, approve, deny, admin provisioning, and credential management remain behind normal Buddy authentication. OAuth, handoff, device authorization, and login-attempt state is persisted in PostgreSQL. Secret values are returned once and are not included in later status responses.

| Method and path | Access | Behavior |
| --- | --- | --- |
| `POST /api/v1/auth/github/transactions` | Public for `intent=login`; Buddy bearer required for `intent=link` | Accepts `{intent,state,handoffChallenge}` and returns `{transactionId,authorizationUrl,expiresAt}`. Callback and return destinations come from API configuration. |
| `GET /api/v1/auth/github/callback` | Provider callback and persisted transaction | Consumes code/state and redirects only to the configured UI callback with a one-time handoff code and original state. |
| `POST /api/v1/auth/handoffs/exchange` | BFF proof `{code,verifier}` | Returns a Buddy session for an active account or a scoped attempt token and operation ID while provisioning. Consumes the handoff once. |
| `GET /api/v1/auth/login-attempts/{id}` | Scoped attempt bearer | Returns preparation state and bounded reason/support code only. |
| `POST /api/v1/auth/login-attempts/{id}/complete` | Scoped attempt bearer | Consumes a ready attempt once and issues a Buddy session. |
| `POST /api/v1/auth/device/authorizations` | Public, rate limited | Accepts `{clientLabel}` and returns device code, user code, configured verification URL, poll interval, and expiry. The client label is treated as unverified display text. |
| `POST /api/v1/auth/device/token` | Public, device secret in request body | Returns pending, slow-down, denied, expired, or one Buddy `cli` bearer after approval and readiness. |
| `POST /api/v1/auth/device/authorizations/inspect` | Buddy browser session | Accepts `{userCode}` and returns the unverified client label, request time, authenticated Buddy account and role, credential kind, expiry, effective permissions, and confirmation that no provider credential is granted. |
| `POST /api/v1/auth/device/authorizations/approve` | Buddy browser session | Accepts `{userCode}` and explicitly approves the request for the authenticated principal. |
| `POST /api/v1/auth/device/authorizations/deny` | Buddy browser session | Accepts `{userCode}` and denies the request for the authenticated principal. |
| `GET /api/v1/auth/tokens`, `DELETE /api/v1/auth/tokens/{tokenID}` | Existing bearer auth | Lists owned credential metadata and revokes only owner-authorized kinds. |
| `POST /api/v1/admin/users` | Admin Buddy token | Accepts `{displayName}` and an `Idempotency-Key`; returns `202` with an operation ID and status. New users always receive generated personal namespaces. |
| `GET /api/v1/admin/provisioning/{operationID}` | Admin Buddy token | Returns operation state, safe failure code, retryability, and timestamps. |

Device authorization initiation and polling use PostgreSQL-backed limits of 120 requests per source and 600 admitted requests per minute across the installation. Per-source rejection does not consume the installation bucket. Other anonymous routes also require installation-wide limits before public registration is enabled. Admission denial returns `429` with `capacity_exhausted`, `Retry-After`, and a nonsecret support ID; it creates no personal-user reservation or identity mapping. The same idempotency key may be retried after this denial and is persisted only by a successful admission transaction. OAuth transaction, provider subject uniqueness, and device request IDs provide idempotency for their respective entry points; device approval and redemption use atomic conditional transitions. Status responses do not expose Kubernetes details, provider tokens, email claims, or raw identity lookup results. Invalid codes and unknown users use generic responses to avoid account enumeration.

## Security Boundaries

- GitHub proves identity; Buddy decides authorization and namespace access.
- Provider identity uses immutable subject, not email or login. Linking requires an authenticated Buddy account and a one-time link transaction.
- OAuth state, PKCE, handoff, login-attempt, device, and approval secrets are independently generated, short-lived, and consumed atomically. Persist hashes for secrets used as bearer proofs.
- A login-attempt token is not a Buddy principal or session. It is bound to one operation and authorizes only that attempt's status and completion routes. It never passes through generic bearer middleware, `/auth/whoami`, or namespace-scoped API routes.
- The controller verifies reservation proofs and installation policy before creating resources. Admission policies constrain its writes independently.
- The API ServiceAccount has no namespace or RoleBinding write privileges. Image pre-pull workloads run in a separate namespace.
- Accounts, sessions, CLI credentials, namespace registry entries, and informer visibility require successful policy readiness.
- Callback and UI return destinations are configured by the installation. The API ignores arbitrary redirects and caller-supplied account IDs.
- GitHub tokens, Buddy bearer values, OAuth codes, and device secrets are excluded from logs, audit fields, URLs where avoidable, and metrics.
- Existing admin tokens are not replaced or invalidated by GitHub sign-in.

## Failure Behavior and Operations

| Failure | Behavior |
| --- | --- |
| API or controller restart | Resume from the persisted transaction, reservation, or lease. Duplicate requests return the same operation. |
| Foreign namespace or object collision | Record a permanent ownership conflict and leave the object unchanged. |
| Temporary Kubernetes failure | Retry with bounded backoff. Do not issue credentials. |
| Capacity exhausted | Reject admission with `429` and `Retry-After`; create no personal-user reservation or identity mapping. The caller starts a new request later. |
| Policy missing or changed | Keep the account pending or mark it repair-required. Reconcile only controller-owned objects. |
| Namespace deleted after activation | Mark repair-required; do not silently create a replacement or reassign user data. |
| OAuth state, handoff, or device replay | Reject the request. A lost one-time credential response requires a new login. |
| Token revoked, expired, or user disabled during a stream | Reject new requests and close active streams within 30 seconds. |

Database and Kubernetes writes are not atomic together. Deterministic assignments, ownership metadata, leases, conditional transitions, and readiness-gated activation make retries safe without deleting tenant data on failure.

## Alternatives Considered

### Provision namespaces in the public API

Direct namespace creation would require the public API to hold cluster-wide write permissions.

### Run a dedicated namespace controller

A dedicated ServiceAccount would narrow the permissions of individual reconcilers. The current design shares the existing manager and constrains its tenant writes through native admission policies.

### Link accounts by email or login

Email addresses and provider login names are not a safe account ownership proof. Linking requires the user to authenticate to the existing Buddy account and explicitly authorize GitHub.

### Treat quotas as reserved capacity

Kubernetes quotas limit tenant use but do not guarantee placement. Capacity settings describe supported aggregate demand; they do not promise physical CPU, memory, or storage reservation.

## Related Designs

- [User Identity and Brokered Provider Credentials](user_identity_and_provider_credentials.md)
- [Administrator CLI and Tenant Operations](admin_cli_and_tenant_operations.md)
- [Buddy API Gateway and Developer CLI](gateway_and_cli.md)
- [Kubernetes Validating Admission Policy](https://kubernetes.io/docs/reference/access-authn-authz/validating-admission-policy/)

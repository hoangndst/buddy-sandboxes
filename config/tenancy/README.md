# Personal namespaces

The local installation uses the existing controller manager and API. It requires Kubernetes 1.30 or newer with ValidatingAdmissionPolicy, an enforcing NetworkPolicy provider, and a dedicated PostgreSQL database with pgcrypto. Install the base gateway and run its migrations before enabling personal namespaces.

## Configure capacity

Set the Tenant object quota in [resources.yaml](resources.yaml) and the matching API limit in [kustomization.yaml](kustomization.yaml). The local example admits 20 personal tenants and two concurrent registrations. Set concurrency and per-namespace quotas according to cluster and storage capacity. The API snapshots its policy from the gateway Deployment. The same policy must exist under the same version in the controller ConfigMap. Retain old versions while any Tenant uses them.

## Install

1. Install the CRDs with `make install`. Apply the admission policies directly with `kubectl apply -f config/tenancy/admission.yaml` before granting the manager tenant permissions. Apply `config/tenancy/resources.yaml`.
2. Run [database.sql](database.sql) as the migration owner in the Buddy database. It creates the restricted `buddy_runtime` group, a private signing key and a function for signing reserved Tenant identities. Create a separate login in the group and store its PostgreSQL connection URL in the `url` key of Secret `buddy-api-runtime` in `buddy-sandboxes-system`. Keep the existing `buddy-api-database` Secret for the migration Job.
3. Transfer the hex-encoded signing key to the controller Secret without printing it. For the local PostgreSQL StatefulSet, run the following command in a shell with pipefail enabled.

   ```sh
   kubectl exec -n buddy-sandboxes-system buddy-postgres-0 -- \
     psql -XAt -U buddy -d buddy -c "SELECT encode(secret,'hex') FROM tenant_private.signing_key" |
     tr -d '\n' |
     kubectl create secret generic buddy-tenant-proof -n buddy-sandboxes-system --from-file=key=/dev/stdin
   ```

4. Deploy the controller image and restart the manager if it was already running. Verify the tenant controller starts. Apply `kubectl apply -k config/tenancy` and wait for the API rollout. The API and controller check the installed admission policy definitions. Apply the original policy file directly to preserve CEL expression text.

## Create and inspect an account

```sh
buddy-sbx create user "Alex"
kubectl get tenants -n buddy-sandboxes-system
```

If provisioning remains pending, run `buddy-sbx get provisioning <operation-id>` and inspect the Tenant's Ready condition. The manager checks managed resources every 30 seconds. The API stops accepting credentials for managed namespaces when verification is more than 90 seconds old. Restore the original policies and namespace identity to recover access. Deleting a Tenant does not delete its namespace or release its database reservation.

## GitHub and CLI sign-in

GitHub sign-in is disabled by default. Use a dedicated GitHub OAuth App with no repository permissions. Register the exact API callback URL ending in `/api/v1/auth/github/callback`. Store the client ID and secret under `client-id` and `client-secret` in Secret `buddy-api-github-oauth`. Set `BUDDY_GITHUB_API_CALLBACK_URL` and `BUDDY_GITHUB_UI_CALLBACK_URL` to the fixed HTTPS endpoints for the API and browser application. Enable `BUDDY_GITHUB_SIGNIN_ENABLED` only when the browser application handles the one-time handoff. Set `BUDDY_CLI_VERIFICATION_URI` to the browser's device approval page to enable CLI browser sign-in. Administrator-issued tokens remain valid according to their existing expiration and revocation settings.

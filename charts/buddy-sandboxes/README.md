# buddy-sandboxes Helm Chart

Installs the `buddy-sandboxes` Kubernetes operator, egress proxy, connector gateway, and control-plane API.

## Prerequisites

- Kubernetes >= 1.28
- Pre-created Secrets in the target release namespace:
  - `egressHmac.existingSecret`: contains `hmac-secret` (32+ bytes) and optional `previous-hmac-secrets`.
  - `encryptionKeys.existingSecret`: contains `keys.json`.
  - `database.existingSecret`: contains `url` (Postgres connection string). When `database.postgres.enabled=true` for local quickstarts, also set `database.postgres.existingSecret` containing `password`.

## Install

```bash
helm install buddy-sandboxes oci://ghcr.io/hoangndst/charts/buddy-sandboxes \
  --namespace buddy-sandboxes-system --create-namespace \
  --set secrets.egressHmac.existingSecret=buddy-egress-hmac \
  --set secrets.encryptionKeys.existingSecret=buddy-encryption-keys \
  --set database.existingSecret=buddy-database
```

## Upgrade CRDs

Helm places CRDs in `crds/` so `helm uninstall` cannot delete live `Sandbox` or `Workspace` resources. Apply updated CRDs explicitly on schema-changing upgrades:

```bash
kubectl apply --server-side -f crds.yaml
helm upgrade buddy-sandboxes oci://ghcr.io/hoangndst/charts/buddy-sandboxes \
  --namespace buddy-sandboxes-system -f values.yaml
```

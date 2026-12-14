# Choreo AI Management Platform on Kubernetes

This chart runs the Choreo AI Management Platform on Kubernetes: Agent Manager (the API and the console, one `amp` image) and the bundled AI Gateway. It is the Kubernetes counterpart of the Docker Compose stack in [`deployments/compose`](../../compose/README.md), and each release publishes it once per product, named after the product. For Choreo AI Gateway that is `choreo-ai-gateway`.

This version runs one replica of Agent Manager on SQLite, with its data on a PersistentVolumeClaim. Several replicas on PostgreSQL come in a later release.

## Install

```bash
helm install amp oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <version> -n amp --create-namespace
```

Name the release `amp` and give it a namespace of its own. The bundled gateway's chart can't read the release name, so the resources it refers to have fixed names: the `amp` Service and the `amp-gateway-*` Secrets. That allows one install per namespace.

Read the admin password, port-forward the API, and sign in at http://localhost:8080 as `admin`:

```bash
kubectl -n amp get secret amp-admin -o jsonpath='{.data.password}' | base64 -d; echo
kubectl -n amp port-forward svc/amp 8080:8080 9243:9243
```

Port 9243 is the internal server that gateways connect to. The console's gateway setup instructions use it.

From a checkout, build the gateway chart dependency first:

```bash
helm dependency build deployments/helm/amp
helm install amp deployments/helm/amp -n amp --create-namespace --set image.repository=<registry>/amp-api --set image.tag=<tag>
```

## What it runs

| Resource | What it is |
|---|---|
| Job `amp-init` (a pre-install and pre-upgrade hook) | Writes the Secrets below if they are missing. It runs `amp init` for the gateway's registration token and the generated client secrets, uses openssl (`initJob.toolsImage`, the gateway controller's image by default) for the gateway's encryption key, listener certificate and the admin password, and creates the Secrets with kubectl. A Secret that already exists is kept. |
| Deployment `amp`, Service `amp`, PVC `amp-data` | Agent Manager: the API and the console on port 8080 and the internal server on 9243 (TLS, with a certificate it generates). On its first start it migrates the database and generates its encryption key and signing keys on the volume. |
| ConfigMap `amp-config` | `amp.yaml`, Agent Manager's settings, rendered from the values below. A change restarts the pod. |
| The `gateway` dependency | The api-platform gateway chart (`oci://ghcr.io/wso2/api-platform/helm-charts/gateway`): its controller connects to `amp:9243` with the registration token, and its runtime serves agents' traffic. Agent Manager registers it as the default gateway on startup. |

Secrets:

| Secret | Keys | Read by |
|---|---|---|
| `amp-admin` | `username`, `password` | Agent Manager, and you to sign in |
| `amp-secrets` | `amp-api-client-secret`, `amp-console-client-secret`, `amp-system-client-secret` | Agent Manager |
| `amp-gateway-token` | `token` | Agent Manager, which registers the default gateway with it, and the gateway controller |
| `amp-gateway-encryption-key` | `default-aesgcm256-v1.bin` | the gateway controller |
| `amp-gateway-listener-tls` | `tls.crt`, `tls.key` | the gateway's HTTPS listener |

The Job creates these Secrets and Helm doesn't own them, so `helm upgrade` never replaces them and the gateway's registration token never rotates. They stay after `helm uninstall`, and so does the `amp-data` volume, so a reinstall in the same namespace keeps the data, the password and the token. A Secret you delete is generated again on the next `helm upgrade`. A new `amp-admin` doesn't change the admin account, which was written to the data volume on the first start. A new `amp-gateway-token` reaches Agent Manager and the gateway only when they restart, Agent Manager first, since Agent Manager registers the token as it starts:

```bash
kubectl -n amp rollout restart deployment/amp && kubectl -n amp rollout status deployment/amp
kubectl -n amp rollout restart deployment/amp-gateway-controller
```

To start afresh, delete them all:

```bash
kubectl -n amp delete secret amp-admin amp-secrets amp-gateway-token amp-gateway-encryption-key amp-gateway-listener-tls amp-gateway-admin-credentials
kubectl -n amp delete pvc amp-data
```

## Sign-in and ThunderID

Operators sign in with file sign-in (`auth.mode: file`): Agent Manager keeps the accounts and issues the tokens. The Compose stack also runs ThunderID, but this chart doesn't. File sign-in never contacts an identity provider, so Agent Manager starts and works without one. What needs one (users, groups, roles and agent identities in the console) answers that an identity provider is required. To use your own OpenID Connect provider, set `auth.mode: idp` and its settings under `config.idp` (the configuration reference lists them); this release's tests cover file sign-in only. Bundling ThunderID's own chart is planned for a later release.

## Values

| Value | Default | What it sets |
|---|---|---|
| `product` | `ai-gateway` | The product this chart is a distribution of. The release sets it. |
| `image.repository`, `image.tag`, `image.pullPolicy` | the release's `amp-api` image | The `amp` image, used by Agent Manager and by the init Job's `amp init` step. |
| `imagePullSecrets` | `[]` | Pull secrets for every workload of this chart. Set the gateway's own under `gateway.gateway`. |
| `modules.ai-gateway.enabled` | `true` | The AI Gateway module. |
| `modules.observability.enabled`, `.otlpUrl`, `.queryUrl` | `false` | Traces: see below. |
| `modules.ai-hub.enabled` | `false` | The API portals MCP proxies are published to, and the subscriptions they send by webhook (subscription plans are core resources, there either way). It runs no workload of its own. |
| `auth.mode` | `file` | `file`, or `idp` with `config.idp`. |
| `auth.adminUsername`, `auth.adminPassword` | `admin`, generated | The console admin. An empty password generates one on install, kept in `amp-admin`. |
| `auth.defaultUsersSecret` | `""` | More console users, read on the first start: the name of a Secret of yours whose key `users` holds `name:password[:admin]` entries, comma-separated. It reaches Agent Manager as `AMP_DEFAULT_USERS`. |
| `auth.defaultUsers` | `""` | The same list as a value, which the chart puts in the `amp-default-users` Secret rather than in `amp.yaml`. It is kept in the release's values, so prefer `auth.defaultUsersSecret`. |
| `publicUrl` | `http://localhost:8080` | Where browsers reach the API and the console. |
| `internalUrl` | `https://localhost:9243` | Where self-hosted gateways and API portals reach the internal server, for the console's setup instructions. |
| `service.type`, `service.port`, `service.internalPort` | `ClusterIP`, `8080`, `9243` | The `amp` Service. With the bundled gateway, a changed port goes with `gateway.gateway.controller.controlPlane.host` (`amp:<internalPort>`) and the `agent-manager-service` key manager's JWKS URI (`http://amp:<port>/auth/external/jwks.json`); the chart refuses a mismatch. |
| `ingress.enabled`, `.className`, `.annotations`, `.host`, `.tls` | off | An Ingress for the API and the console. Set `publicUrl` to match. |
| `persistence.size`, `.storageClass`, `.accessMode`, `.existingClaim` | `1Gi` | The data volume: the database, keys and certificates. |
| `resources`, `podSecurityContext`, `securityContext`, `nodeSelector`, `tolerations`, `affinity`, `podAnnotations` | | Agent Manager's pod. It runs as uid 1000 with a read-only root filesystem. |
| `log.level` | `INFO` | Agent Manager's log level. |
| `console.docsUrl` | the docs for this release | Where the console's documentation links point. |
| `config` | `{}` | More `amp.yaml` settings, merged over the ones the chart writes. |
| `extraEnv` | `[]` | More environment variables for Agent Manager, for example secrets from a Secret: an environment variable overrides the `amp.yaml` setting of the same name. |
| `initJob.image`, `initJob.resources` | `alpine/k8s` | The init Job's kubectl step. |
| `initJob.toolsImage` | the gateway controller's image | The init Job's openssl step: any image with `/bin/sh` and `openssl`. |
| `aiGateway.defaultGateway.name` | `default` | The name the bundled gateway is registered under. |
| `aiGateway.defaultGateway.vhost` | `http://amp-gateway-gateway-runtime:8080` | Where agents call the gateway. The default suits agents in the cluster. For others, set the host they reach it on, and `gateway.gateway.config.policy_configurations.mcpauth_v1.gatewayhost` to its host part. |
| `gateway.enabled` | `true` | The bundled gateway. |
| `gateway.gateway.*` | see `values.yaml` | The gateway chart's own values. |

## Bring your own gateway

Self-hosted gateways connect to the internal server (`internalUrl`) with a token you get when you add the gateway in the console. Once yours are connected, `--set gateway.enabled=false` leaves the bundled one out. The AI Gateway module stays on, and no default gateway is registered.

To expose the bundled gateway outside the cluster, set `gateway.gateway.gatewayRuntime.service.type` (for example to `LoadBalancer`), or put an Ingress in front of the `amp-gateway-gateway-runtime` Service. Then set `aiGateway.defaultGateway.vhost` to that address before the first install.

The default gateway is registered once, on the first start, so set `aiGateway.defaultGateway.vhost` before the first install. Changing it later doesn't update the registered gateway: Agent Manager logs a warning and keeps the registered one, and the bundled gateway is managed, so the console and the API can neither edit its endpoint nor delete it. A different vhost later takes a fresh install: delete the `amp-data` volume and the Secrets as described above, then install again.

The init Job generates a self-signed listener certificate for the vhost's host and keeps it. For a public HTTPS hostname, replace the `amp-gateway-listener-tls` Secret with your own certificate and key, then restart the gateway:

```bash
kubectl -n amp create secret tls amp-gateway-listener-tls --cert=gw.crt --key=gw.key --dry-run=client -o yaml | kubectl -n amp apply -f -
kubectl -n amp rollout restart deployment/amp-gateway-controller deployment/amp-gateway-gateway-runtime
```

## Switch on observability or the AI Hub

```bash
helm upgrade amp <chart> -n amp --reuse-values --set modules.ai-hub.enabled=true
```

The observability module tells agents where to send spans and the console where to read traces. Its data plane (the OTel collector, `observability-query` and ClickHouse) runs outside this chart, for example as [`deployments/compose/observability`](../../compose/observability/docker-compose.yml) on a host of its own. Give the module both of its URLs:

```bash
helm upgrade amp <chart> -n amp --reuse-values \
  --set modules.observability.enabled=true \
  --set modules.observability.otlpUrl=https://otlp.example.com \
  --set modules.observability.queryUrl=https://traces.example.com
```

`observability-query` needs a workload credential. Mint it in the running pod with `kubectl -n amp exec deploy/amp -- amp module credential observability observability-query` and give it to the data plane.

## Testing

`.github/scripts/helm-smoke.sh deployments/helm/amp` installs the chart on a k3d cluster, runs the Compose stack's smoke checks (`deployments/compose/scripts/smoke.sh amp`) against it, upgrades it with the same values, runs them again, and checks that the upgrade left the init Job's Secrets as they were. The Helm smoke workflow runs it on pull requests that touch the chart, and the release runs it on the packaged chart before it pushes the chart or drafts the GitHub release.

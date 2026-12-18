# Choreo AI Management Platform on Kubernetes

This chart runs the Choreo AI Management Platform on Kubernetes: Agent Manager (the API and the console, one `amp` image) and the bundled AI Gateway. It is the Kubernetes counterpart of the Docker Compose stack in [`deployments/compose`](../../compose/README.md), and each release publishes it once per product, named after the product. For Choreo AI Gateway that is `choreo-ai-gateway`.

This version runs one replica of Agent Manager on SQLite, with its data on a PersistentVolumeClaim. Several replicas on PostgreSQL come in a later release.

## Install

```bash
helm install amp oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <version> -n amp --create-namespace
```

Every name follows the release: release `amp` runs the Service `amp`, the Secrets `amp-*` and the gateway `amp-gateway-*`, so several installs can share a namespace. The commands here assume release `amp` in namespace `amp`.

Read the admin password, port-forward the API, and sign in at http://localhost:8080 as `admin`:

```bash
kubectl -n amp get secret amp-admin -o jsonpath='{.data.password}' | base64 -d; echo
kubectl -n amp port-forward svc/amp 8080:8080 9243:9243
```

Port 9243 is the internal server that gateways connect to. The console's gateway setup instructions use it.

From a checkout, build the gateway dependency (the chart in [`deployments/helm/gateway`](../gateway/README.md), which ships only inside this one) first:

```bash
helm dependency build deployments/helm/amp
helm install amp deployments/helm/amp -n amp --create-namespace --set image.repository=<registry>/amp-api --set image.tag=<tag>
```

## What it runs

| Resource | What it is |
|---|---|
| Job `amp-init` (a pre-install and pre-upgrade hook) | Writes Agent Manager's Secrets and the bundled gateway's registration token if they are missing. It runs `amp init` for the token and the generated client secrets, and creates the Secrets with kubectl. A Secret that already exists is kept. |
| Deployment `amp`, Service `amp`, PVC `amp-data` | Agent Manager: the API and the console on port 8080 and the internal server on 9243 (TLS, with a certificate it generates or `internalTls`'s). On its first start it migrates the database and generates its encryption key and signing keys on the volume. |
| ConfigMap `amp-config` | `amp.yaml`, Agent Manager's settings, rendered from the values below. A change restarts the pod. |
| The `gateway` dependency | The AI Gateway chart ([`deployments/helm/gateway`](../gateway/README.md)), at the same version: its controller connects to `amp:9243` with the registration token, and its runtime serves agents' traffic. Its own hook writes its encryption key and listener certificate. Agent Manager registers it as the default gateway on startup. |

Secrets:

| Secret | Keys | Written by | Read by |
|---|---|---|---|
| `amp-admin` | `username`, `password` | the init Job | Agent Manager, and you to sign in |
| `amp-secrets` | `amp-api-client-secret`, `amp-console-client-secret`, `amp-system-client-secret` | the init Job | Agent Manager |
| `amp-gateway-token` | `token` | the init Job | Agent Manager, which registers the default gateway with it, and the gateway controller |
| `amp-gateway-encryption-key` | `default-aesgcm256-v1.bin` | the gateway chart's hook | the gateway controller |
| `amp-gateway-listener-tls` | `tls.crt`, `tls.key` | the gateway chart's hook | the gateway's HTTPS listener |
| `amp-gateway-admin-credentials` | `username`, `password` | the gateway chart | the gateway's management API |

The hooks create these Secrets and Helm doesn't own them, so `helm upgrade` never replaces them and the gateway's registration token never rotates. They stay after `helm uninstall`, and so does the `amp-data` volume, so a reinstall with the same release name keeps the data, the password and the token. A Secret you delete is generated again on the next `helm upgrade`, except `amp-gateway-admin-credentials`: the gateway chart refuses to replace that one on upgrade, so a lost admin credential is never rotated silently. A new `amp-admin` doesn't change the admin account, which was written to the data volume on the first start. A new `amp-gateway-token` reaches Agent Manager and the gateway only when they restart, Agent Manager first, since Agent Manager registers the token as it starts:

```bash
kubectl -n amp rollout restart deployment/amp && kubectl -n amp rollout status deployment/amp
kubectl -n amp rollout restart deployment/amp-gateway-controller
```

To start afresh, uninstall the release, delete them all, then install again:

```bash
helm uninstall amp -n amp
kubectl -n amp delete secret amp-admin amp-secrets amp-gateway-token amp-gateway-encryption-key amp-gateway-listener-tls amp-gateway-admin-credentials
kubectl -n amp delete pvc amp-data
```

## Sign-in and ThunderID

Operators sign in with file sign-in (`auth.mode: file`): Agent Manager keeps the accounts and issues the tokens. Neither this chart nor the Compose stack runs an identity provider. File sign-in never contacts an identity provider, so Agent Manager starts and works without one. What needs one (users, groups, roles and profiles in the console) answers that an identity provider is required. To use your own OpenID Connect provider, set `auth.mode: idp` and its settings under `config.idp` (the configuration reference lists them); this release's tests cover file sign-in only. Bundling ThunderID's own chart is planned for a later release.

## Values

| Value | Default | What it sets |
|---|---|---|
| `product` | `ai-gateway` | The product this chart is a distribution of. The release sets it. |
| `image.repository`, `image.tag`, `image.pullPolicy` | the release's `amp-api` image | The `amp` image, used by Agent Manager and by the init Job's `amp init` step. |
| `imagePullSecrets` | `[]` | Pull secrets for every workload of this chart. Set the gateway's own as `gateway.imagePullSecrets`. |
| `modules.ai-gateway.enabled` | `true` | The AI Gateway module. |
| `modules.observability.enabled`, `.otlpEndpoint`, `.controllerUrl`, `.gatewayOtlpEndpoint` | `false` | Traces: see below. |
| `modules.ai-hub.enabled` | `false` | The API portals MCP proxies are published to, and the subscriptions they send by webhook (subscription plans are core resources, there either way). It runs no workload of its own. |
| `modules.shadow-ai-discovery.enabled`, `.scannerImage` | `false`, the release's scanner image | Finds AI agents the organization runs outside Agent Manager: see below. |
| `auth.mode` | `file` | `file`, or `idp` with `config.idp`. |
| `auth.adminUsername`, `auth.adminPassword` | `admin`, generated | The console admin. An empty password generates one on install, kept in `amp-admin`. |
| `auth.defaultUsersSecret` | `""` | More console users, read on the first start: the name of a Secret of yours whose key `users` holds `name:password[:admin]` entries, comma-separated. It reaches Agent Manager as `AMP_DEFAULT_USERS`. |
| `auth.defaultUsers` | `""` | The same list as a value, which the chart puts in the `<release>-default-users` Secret rather than in `amp.yaml`. It is kept in the release's values, so prefer `auth.defaultUsersSecret`. |
| `publicUrl` | `http://localhost:8080` | Where browsers reach the API and the console. |
| `internalUrl` | `https://localhost:9243` | Where self-hosted gateways and API portals reach the internal server, for the console's setup instructions. |
| `service.type`, `service.port`, `service.internalPort` | `ClusterIP`, `8080`, `9243` | The `amp` Service. With the bundled gateway, a changed port goes with `gateway.controlPlane.url` (`https://<release>:<internalPort>`) and `gateway.amp.jwksUrl` (`http://<release>:<port>/auth/external/jwks.json`). |
| `internalTls.existingSecret` | `""` | A `kubernetes.io/tls` Secret with the internal server's certificate, instead of a self-signed one: see "Gateways outside the cluster". |
| `ingress.enabled`, `.className`, `.annotations`, `.host`, `.tls` | off | An Ingress for the API and the console. Set `publicUrl` to match. |
| `ingress.internal.enabled`, `.className`, `.annotations`, `.host`, `.tls` | off | An Ingress for the internal server, at `internalUrl`'s host. Its backend speaks TLS: set the annotations that pass TLS through or re-encrypt. |
| `persistence.size`, `.storageClass`, `.accessMode`, `.existingClaim` | `1Gi` | The data volume: the database, keys and certificates. |
| `resources`, `podSecurityContext`, `securityContext`, `nodeSelector`, `tolerations`, `affinity`, `podAnnotations` | | Agent Manager's pod. It runs as uid 1000 with a read-only root filesystem. |
| `log.level` | `INFO` | Agent Manager's log level. |
| `console.docsUrl` | the docs for this release | Where the console's documentation links point. |
| `config` | `{}` | More `amp.yaml` settings, merged over the ones the chart writes. |
| `extraEnv` | `[]` | More environment variables for Agent Manager, for example secrets from a Secret: an environment variable overrides the `amp.yaml` setting of the same name. |
| `initJob.image`, `initJob.resources` | `alpine/k8s` | The init Job's kubectl step. |
| `aiGateway.defaultGateway.name` | `default` | The name the bundled gateway is registered under. |
| `aiGateway.defaultGateway.vhost` | the gateway runtime's Service, `http://<release>-gateway-runtime:8080` | Where agents call the gateway. The default suits agents in the cluster. For others, set the address they reach it on, and `gateway.listener.host` to its host: the chart refuses one without the other. |
| `mode` | `full` | `full`: Agent Manager with the bundled gateway. `gateway`: only a gateway of your own, for an Agent Manager elsewhere (see below); every setting but `gateway.*` is then unused, and `ingress.enabled` is refused. |
| `gateway.enabled` | `true` | The bundled gateway. |
| `gateway.*` | see `values.yaml` | The gateway chart's values ([its README](../gateway/README.md)). In mode `full` this chart sets `controlPlane.url`, `controlPlane.token.existingSecret`, `controlPlane.insecureSkipVerify`, `amp.jwksUrl` and `listener.host` from the release; in mode `gateway` you set them. |

## Bring your own gateway

Add a gateway in the console, which shows its registration token, then install this same chart in mode `gateway`, in another namespace or another cluster, at the same version as Agent Manager:

```bash
kubectl create namespace gateways
kubectl -n gateways create secret generic edge-token --from-literal=token=<token>
helm install edge oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <version> -n gateways \
  --set mode=gateway \
  --set gateway.controlPlane.url=https://amp.amp.svc:9243 \
  --set gateway.controlPlane.token.existingSecret=edge-token \
  --set gateway.controlPlane.caSecret=amp-ca \
  --set gateway.amp.jwksUrl=http://amp.amp.svc:8080/auth/external/jwks.json \
  --set gateway.listener.host=edge-gateway-runtime.gateways.svc
```

In mode `gateway` the chart installs only the gateway, and refuses a release that still points at an Agent Manager of its own: it needs `gateway.controlPlane.url`, `gateway.controlPlane.token` and `gateway.amp.jwksUrl`. The gateway verifies Agent Manager's certificate. The [gateway chart's README](../gateway/README.md) lists the `gateway.*` settings. Once yours are connected, `--set gateway.enabled=false` leaves the bundled one out. The AI Gateway module stays on, and no default gateway is registered.

### Gateways outside the cluster

A gateway verifies Agent Manager's internal server certificate. The one Agent Manager generates is self-signed for `localhost`, so give it a certificate for the host gateways connect to:

- `internalTls.existingSecret`: a `kubernetes.io/tls` Secret whose certificate names that host (for example `amp.amp.svc` in the cluster, or `amp-internal.example.com`). Agent Manager serves it on port 9243. Give gateways the CA that signed it in `controlPlane.caSecret` (a Secret with the key `ca.crt`), or none for a publicly trusted certificate. The bundled gateway verifies it too when `gateway.controlPlane.caSecret` names that CA in this namespace.
- `ingress.internal`: an Ingress at `internalUrl`'s host, with your controller's TLS certificate, that passes TLS through to port 9243 or re-encrypts to it. Or expose the internal port with `service.type: LoadBalancer`.

Set `internalUrl` to the address gateways use, with its port (`https://amp-internal.example.com:443` behind an Ingress): the console shows it in its setup steps.

The bundled gateway skips verifying Agent Manager's certificate unless `gateway.controlPlane.caSecret` names a CA, even when `internalTls` gives a publicly trusted certificate; that hop stays inside the namespace.

### Exposing the bundled gateway

To expose the bundled gateway outside the cluster, set `gateway.runtime.service.type` (for example to `LoadBalancer`), or put an Ingress in front of the `amp-gateway-runtime` Service. Then set `aiGateway.defaultGateway.vhost` to that address, and `gateway.listener.host` to its host, before the first install.

The default gateway is registered once, on the first start, so set `aiGateway.defaultGateway.vhost` before the first install. Changing it later doesn't update the registered gateway: Agent Manager logs a warning and keeps the registered one, and the bundled gateway is managed, so the console and the API can neither edit its endpoint nor delete it. A different vhost later takes a fresh install: delete the `amp-data` volume and the Secrets as described above, then install again.

The gateway chart's hook generates a self-signed listener certificate for `gateway.listener.host` and keeps it. For a public HTTPS hostname, give it your own certificate as `gateway.listener.tls.existingSecret`, or replace the `amp-gateway-listener-tls` Secret and restart the gateway:

```bash
kubectl -n amp create secret tls amp-gateway-listener-tls --cert=gw.crt --key=gw.key --dry-run=client -o yaml | kubectl -n amp apply -f -
kubectl -n amp rollout restart deployment/amp-gateway-controller deployment/amp-gateway-runtime
```

## Switch on observability or the AI Hub

```bash
helm upgrade amp <chart> -n amp --reuse-values --set modules.ai-hub.enabled=true
```

The observability module tells agents where to send spans and the console where to read traces. Its data plane (the OTel collector, `observability-controller` and ClickHouse) runs outside this chart, for example as [`deployments/compose/observability`](../../compose/observability/docker-compose.yml) on a host of its own. `observability-controller` keeps a database of its own there, a SQLite file in its volume or your PostgreSQL, which this chart doesn't create. The evaluation runners that score monitor runs run there too, beside `observability-controller`: its runner port (8081) is in no Service or Ingress of this chart. On Kubernetes [the data plane's chart](../amp-observability/README.md#the-evaluation-runner) runs them. Give the module both of its URLs:

```bash
helm upgrade amp <chart> -n amp --reuse-values \
  --set modules.observability.enabled=true \
  --set modules.observability.otlpEndpoint=https://otlp.example.com \
  --set modules.observability.controllerUrl=https://traces.example.com
```

`modules.observability.gatewayOtlpEndpoint`, optional, is the collector's OTLP/gRPC port 4319 as AI gateways reach it, such as `https://gateway-otlp.example.com:4319`: `GET /api/v1/observability/setup` shows it, and Agent Manager sends it, with a gateway key, to each gateway whose controller accepts it. With [the data plane's chart](../amp-observability/README.md#exposing-the-data-plane), gateways in the cluster reach `http://amp-observability-collector.observability.svc:4319`.

`observability-controller` needs a workload credential. Mint it in the running pod with `kubectl -n amp exec deploy/amp -- amp module credential observability observability-controller` and give it to the data plane.

## Switch on Shadow AI Discovery

Shadow AI Discovery finds AI agents your organization runs outside Agent Manager. Its source code scan is a `docker run` command that the console builds and an admin runs on their own machine. The scan saves a results file, and the admin uploads it in the console. `scannerImage` is the image that command runs. A released chart sets it to the scanner image released with it, `ghcr.io/wso2/acp-agent-discovery-scanner`. To run your own build of [`shadow-agent-runner`](../../../shadow-agent-runner), push it where your admins can pull it and set `scannerImage`. Unset, the console refuses to build the command.

```bash
helm upgrade amp <chart> -n amp --reuse-values \
  --set modules.shadow-ai-discovery.enabled=true \
  --set modules.shadow-ai-discovery.scannerImage=registry.example.com/acp-agent-discovery-scanner:1.0.0
```

## Testing

`.github/scripts/helm-smoke.sh deployments/helm/amp` installs the chart on a k3d cluster, runs the Compose stack's smoke checks (`deployments/compose/scripts/smoke.sh amp`) against it, upgrades it with the same values, runs them again, and checks that the upgrade left the init Job's and the gateway hook's Secrets as they were. `.github/scripts/test-amp-chart.sh` renders the chart and checks what it renders. The Helm smoke workflow runs it on pull requests that touch the chart, and the release runs it on the packaged chart before it pushes the chart or drafts the GitHub release.

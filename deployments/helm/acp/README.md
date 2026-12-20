# Choreo AI and Agent Management on Kubernetes

This chart runs Choreo AI and Agent Management on Kubernetes: the ACP service (the API and the console, one `acp` image) and the bundled AI Gateway. It is the Kubernetes counterpart of the Docker Compose stack in [`deployments/compose`](../../compose/README.md), and each release publishes it once per product, named after the product. For Choreo AI Gateway that is `choreo-ai-gateway`.

This version runs one replica of ACP on SQLite, with its data on a PersistentVolumeClaim. Several replicas on PostgreSQL come in a later release.

## Install

```bash
helm install acp oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <version> -n acp --create-namespace
```

Every name follows the release: release `acp` runs the Service `acp`, the Secrets `acp-*` and the gateway `acp-aigw-*`, so several installs can share a namespace. The commands here assume release `acp` in namespace `acp`.

Read the admin password, port-forward the API, and sign in at http://localhost:8080 as `admin`:

```bash
kubectl -n acp get secret acp-admin -o jsonpath='{.data.password}' | base64 -d; echo
kubectl -n acp port-forward svc/acp 8080:8080 9243:9243
```

Port 9243 is the internal server that gateways connect to. The console's gateway setup instructions use it.

From a checkout, fetch the gateway dependency (the published `gateway` chart, which ships inside this one) first:

```bash
helm dependency update deployments/helm/acp
helm install acp deployments/helm/acp -n acp --create-namespace --set image.repository=<registry>/acp --set image.tag=<tag>
```

## What it runs

| Resource | What it is |
|---|---|
| Job `acp-init` (a pre-install and pre-upgrade hook) | Writes ACP's Secrets and the bundled gateway's registration token if they are missing. It runs `acp init` for the token and the generated client secrets, and creates the Secrets with kubectl. A Secret that already exists is kept. |
| Deployment `acp`, Service `acp`, PVC `acp-data` | ACP: the API and the console on port 8080 and the internal server on 9243 (TLS, with a certificate it generates or `internalTls`'s). On its first start it migrates the database and generates its encryption key and signing keys on the volume. |
| ConfigMap `acp-config` | `config.yaml`, ACP's settings, rendered from the values below. A change restarts the pod. |
| The `aigw` dependency | The `gateway` chart api-platform publishes (`oci://ghcr.io/wso2/api-platform/helm-charts`), at the version `Chart.yaml` pins, with its images at the tag `deployments/gateway-version` pins, as it is: its controller connects to `acp:9243` with the registration token, and its runtime serves agents' traffic. Its settings are `aigw.gateway.*` (see "The gateway's settings"). ACP registers it as the default gateway on startup. |
| Job `acp-gateway-secrets` (a pre-install and pre-upgrade hook) | Writes the gateway's encryption key and listener certificate if they are missing, and the registration token when you give one (`aigw.registrationToken`). It runs openssl in the gateway's controller image, pulled the way the gateway pulls it: with `aigw.wso2.subscription.imagePullSecret` from the WSO2 registry, and with `aigw.imagePullSecrets`. |

Secrets:

| Secret | Keys | Written by | Read by |
|---|---|---|---|
| `acp-admin` | `username`, `password` | the init Job | ACP, and you to sign in |
| `acp-secrets` | `acp-api-client-secret`, `acp-console-client-secret`, `acp-system-client-secret` | the init Job | ACP |
| `acp-gateway-token` | `token` | the init Job | ACP, which registers the default gateway with it, and the gateway controller |
| `acp-gateway-encryption-key` | `default-aesgcm256-v1.bin` | the gateway Secrets hook | the gateway controller |
| `acp-gateway-listener-tls` | `tls.crt`, `tls.key` | the gateway Secrets hook | the gateway's HTTPS listener |
| `acp-aigw-admin-credentials` | `username`, `password` | the gateway chart | the gateway's management API |

The hooks create these Secrets and Helm doesn't own them, so `helm upgrade` never replaces them and the gateway's registration token never rotates. They stay after `helm uninstall`, and so does the `acp-data` volume, so a reinstall with the same release name keeps the data, the password and the token. A Secret you delete is generated again on the next `helm upgrade`, except `acp-aigw-admin-credentials`: the gateway chart refuses to replace that one on upgrade, so a lost admin credential is never rotated silently. A new `acp-admin` doesn't change the admin account, which was written to the data volume on the first start. A new `acp-gateway-token` reaches ACP and the gateway only when they restart, ACP first, since ACP registers the token as it starts:

```bash
kubectl -n acp rollout restart deployment/acp && kubectl -n acp rollout status deployment/acp
kubectl -n acp rollout restart deployment/acp-aigw-controller
```

To start afresh, uninstall the release, delete them all, then install again:

```bash
helm uninstall acp -n acp
kubectl -n acp delete secret acp-admin acp-secrets acp-gateway-token acp-gateway-encryption-key acp-gateway-listener-tls acp-aigw-admin-credentials
kubectl -n acp delete pvc acp-data
```

## Sign-in and ThunderID

Operators sign in with file sign-in (`auth.mode: file`): ACP keeps the accounts and issues the tokens. Neither this chart nor the Compose stack runs an identity provider. File sign-in never contacts an identity provider, so ACP starts and works without one. What needs one (users, groups, roles and profiles in the console) answers that an identity provider is required. To use your own OpenID Connect provider, set `auth.mode: idp` and its settings under `config.idp` (the configuration reference lists them); this release's tests cover file sign-in only. Bundling ThunderID's own chart is planned for a later release.

## Values

| Value | Default | What it sets |
|---|---|---|
| `product` | `ai-gateway` | The product this chart is a distribution of. The release sets it. |
| `image.repository`, `image.tag`, `image.pullPolicy` | the release's `acp` image | The `acp` image, used by ACP and by the init Job's `acp init` step. |
| `imagePullSecrets` | `[]` | Pull secrets for every workload of this chart. Set the gateway's own (names of Secrets) as `aigw.imagePullSecrets`. |
| `modules.ai-gateway.enabled` | `true` | The AI Gateway module. |
| `modules.observability.enabled`, `.otlpEndpoint`, `.controllerUrl`, `.gatewayOtlpEndpoint` | `false` | Traces: see below. |
| `modules.ai-hub.enabled` | `false` | The API portals MCP proxies are published to, and the subscriptions they send by webhook (subscription plans are core resources, there either way). It runs no workload of its own. |
| `modules.shadow-ai-discovery.enabled`, `.scannerImage` | `false`, the release's scanner image | Finds AI agents the organization runs outside ACP: see below. |
| `auth.mode` | `file` | `file`, or `idp` with `config.idp`. |
| `auth.adminUsername`, `auth.adminPassword` | `admin`, generated | The console admin. An empty password generates one on install, kept in `acp-admin`. |
| `auth.defaultUsersSecret` | `""` | More console users, read on the first start: the name of a Secret of yours whose key `users` holds `name:password[:admin]` entries, comma-separated. It reaches ACP as `ACP_DEFAULT_USERS`. |
| `auth.defaultUsers` | `""` | The same list as a value, which the chart puts in the `<release>-default-users` Secret rather than in `config.yaml`. It is kept in the release's values, so prefer `auth.defaultUsersSecret`. |
| `publicUrl` | `http://localhost:8080` | Where browsers reach the API and the console. |
| `internalUrl` | `https://localhost:9243` | Where self-hosted gateways and API portals reach the internal server, for the console's setup instructions. |
| `service.type`, `service.port`, `service.internalPort` | `ClusterIP`, `8080`, `9243` | The `acp` Service. With the bundled gateway, a changed port goes with `aigw.gateway.controller.controlPlane.host` (`<release>:<internalPort>`) and the key set URL in `aigw.gateway.config.policy_configurations.jwtauth_v1.keymanagers` (`http://<release>:<port>/auth/external/jwks.json`); the chart refuses a mismatch. |
| `internalTls.existingSecret` | `""` | A `kubernetes.io/tls` Secret with the internal server's certificate, instead of a self-signed one: see "Gateways outside the cluster". |
| `ingress.enabled`, `.className`, `.annotations`, `.host`, `.tls` | off | An Ingress for the API and the console. Set `publicUrl` to match. |
| `ingress.internal.enabled`, `.className`, `.annotations`, `.host`, `.tls` | off | An Ingress for the internal server, at `internalUrl`'s host. Its backend speaks TLS: set the annotations that pass TLS through or re-encrypt. |
| `persistence.size`, `.storageClass`, `.accessMode`, `.existingClaim` | `1Gi` | The data volume: the database, keys and certificates. |
| `resources`, `podSecurityContext`, `securityContext`, `nodeSelector`, `tolerations`, `affinity`, `podAnnotations` | | ACP's pod. It runs as uid 1000 with a read-only root filesystem. |
| `log.level` | `INFO` | ACP's log level. |
| `console.docsUrl` | the docs for this release | Where the console's documentation links point. |
| `config` | `{}` | More `config.yaml` settings, merged over the ones the chart writes. |
| `extraEnv` | `[]` | More environment variables for ACP, for example secrets from a Secret: an environment variable overrides the `config.yaml` setting of the same name. |
| `initJob.image`, `initJob.resources` | `alpine/k8s` | The init Job's kubectl step. |
| `aiGateway.defaultGateway.name` | `default` | The name the bundled gateway is registered under. |
| `aiGateway.defaultGateway.vhost` | the gateway runtime's Service, `http://<release>-aigw-gateway-runtime:8080` | Where agents call the gateway. The default suits agents in the cluster. For others, set the address they reach it on, and `aigw.gateway.config.policy_configurations.mcpauth_v1.gatewayhost` to its host: the chart refuses one without the other. |
| `mode` | `full` | `full`: ACP with the bundled gateway. `gateway`: only a gateway of your own, for an ACP elsewhere (see below); every setting but `aigw.*` is then unused, and `ingress.enabled` is refused. |
| `aigw.enabled` | `true` | The bundled gateway. |
| `aigw.nameOverride` | `aigw` | The gateway's base name: its objects are `<release>-aigw-controller`, `<release>-aigw-gateway-runtime` and so on. A release name must not contain it. |
| `aigw.registrationToken` | `""` | Mode `gateway`: the token the console shows, written into the Secret `aigw.gateway.controller.controlPlane.token.secretName` names. Or give that Secret yourself. |
| `aigw.secretsJob.image`, `.resources` | `alpine/k8s` | The gateway Secrets hook's kubectl step. |
| `aigw.gateway.*` | see `values.yaml` | The published chart's values, as its own README lists them. The defaults here fit release `acp` (see "The gateway's settings"). |

## The gateway's settings

The gateway is the published chart, unmodified, so its settings are its own, under `aigw.gateway.*`; the values the published chart documents all work. A setting added in a later chart release needs the version in `Chart.yaml` raised and `make helm-deps` run: `deployments/gateway-version` moves only the image tags. `values.yaml` sets what ACP needs: the controller's connection to ACP, its Secrets, the key set ACP signs tokens with (`config.policy_configurations.jwtauth_v1.keymanagers`), cost tracking and budgets on, and the controller's `Recreate` update strategy (one SQLite volume).

Three things to know:

- **Release name.** The defaults are for release `acp`; the gateway chart renders no template, so they are plain names. Another release name needs six settings to match, in a values file: `aigw.gateway.config.policy_configurations.mcpauth_v1.gatewayhost` (`<release>-aigw-gateway-runtime`); ACP's entry in `aigw.gateway.config.policy_configurations.jwtauth_v1.keymanagers`; and, under `aigw.gateway.controller`, `controlPlane.host` (`<release>:9243`), `controlPlane.token.secretName` (`<release>-gateway-token`), `tls.secret.name` (`<release>-gateway-listener-tls`) and `encryptionKeys.secretName` (`<release>-gateway-encryption-key`), so that two releases in a namespace never share a Secret. A list replaces the default, so give ACP's whole entry, not `--set ...keymanagers[0].jwks.remote.uri`, which drops its issuer and name: `{issuer: acp, name: acp, jwks: {remote: {uri: http://<release>:8080/auth/external/jwks.json, skipTlsVerify: false}}}`. The install stops and names them. In mode `gateway` the host and the token are yours to set anyway. The release name must not contain `aigw`, and is at most 42 characters.
- **A changed registration token** (mode `gateway`, `aigw.registrationToken`) reaches the controller when it restarts: `kubectl -n <namespace> rollout restart deployment/<release>-aigw-controller`.
- **ThunderID.** Add its key manager to `jwtauth_v1.keymanagers`, beside ACP's. A list replaces the default, so repeat ACP's entry and add `{issuer: <ThunderID issuer>, name: ThunderKeyManager, jwks: {remote: {uri: <its key set URL>, skipTlsVerify: false}}}`.

## Bring your own gateway

Add a gateway in the console, which shows its registration token, then install this same chart in mode `gateway`, in another namespace or another cluster, at the same version as ACP:

```bash
kubectl create namespace gateways
kubectl -n gateways create secret generic edge-token --from-literal=token=<token>
helm install edge oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway --version <version> -n gateways -f gateway-values.yaml
```

`gateway-values.yaml`, for ACP in namespace `acp` and a gateway that verifies ACP's certificate with the CA in the Secret `acp-ca` (key `ca.crt`, in `gateways`); `ci/gateway-values.yaml` is the same file for release `gw`:

```yaml
mode: gateway
aigw:
  gateway:
    controller:
      controlPlane:
        host: acp.acp.svc:9243
        token:
          secretName: edge-token
      tls: {secret: {name: edge-gateway-listener-tls}}
      encryptionKeys: {secretName: edge-gateway-encryption-key}
      deployment: &ca
        extraEnv: [{name: SSL_CERT_DIR, value: "/etc/ssl/certs:/etc/gateway/controlplane-ca"}]
        extraVolumes: [{name: controlplane-ca, secret: {secretName: acp-ca, items: [{key: ca.crt, path: ca.crt}]}}]
        extraVolumeMounts: [{name: controlplane-ca, mountPath: /etc/gateway/controlplane-ca, readOnly: true}]
    gatewayRuntime:
      deployment: *ca
    config:
      controller:
        controlplane:
          insecure_skip_verify: false
      policy_configurations:
        jwtauth_v1:
          keymanagers:
            - {issuer: acp, name: acp, jwks: {remote: {uri: "http://acp.acp.svc:8080/auth/external/jwks.json", skipTlsVerify: false}}}
        mcpauth_v1:
          gatewayhost: edge-aigw-gateway-runtime.gateways.svc
```

In mode `gateway` the chart installs only the gateway, and refuses a release that still points at an ACP of its own: it needs `controlPlane.host`, its own token Secret, `controlPlane.token.secretName`, which you create or `aigw.registrationToken` fills, the key set URL and the listener host above, `insecure_skip_verify: false`, and, for a release not named `acp`, its own `tls.secret.name` and `encryptionKeys.secretName` (named for the release, as above). The CA is for the controller (its connection to ACP) and the runtime (the key set it fetches); leave it out for a publicly trusted certificate. Once yours are connected, `--set aigw.enabled=false` leaves the bundled one out. The AI Gateway module stays on, and no default gateway is registered.

### Gateways outside the cluster

A gateway verifies ACP's internal server certificate. The one ACP generates is self-signed for `localhost`, so give it a certificate for the host gateways connect to:

- `internalTls.existingSecret`: a `kubernetes.io/tls` Secret whose certificate names that host (for example `acp.acp.svc` in the cluster, or `acp-internal.example.com`). ACP serves it on port 9243. Give gateways the CA that signed it (a Secret with the key `ca.crt`, mounted as above), or none for a publicly trusted certificate. The bundled gateway verifies it too with `-f ci/internal-ca-values.yaml` (the same wiring for the Secret `acp-ca`) or the same settings in your values.
- `ingress.internal`: an Ingress at `internalUrl`'s host, with your controller's TLS certificate, that passes TLS through to port 9243 or re-encrypts to it. Or expose the internal port with `service.type: LoadBalancer`.

Set `internalUrl` to the address gateways use, with its port (`https://acp-internal.example.com:443` behind an Ingress): the console shows it in its setup steps.

The bundled gateway skips verifying ACP's certificate (`aigw.gateway.config.controller.controlplane.insecure_skip_verify: true`) unless you set it to `false` and give it the CA as above, even when `internalTls` gives a publicly trusted certificate; that hop stays inside the namespace. A `controlPlane.host` other than this release's Service is refused until it is set to `false`.

### Exposing the bundled gateway

To expose the bundled gateway outside the cluster, set `aigw.gateway.gatewayRuntime.service.type` (for example to `LoadBalancer`), or put an Ingress in front of the `acp-aigw-gateway-runtime` Service. Then set `aiGateway.defaultGateway.vhost` to that address, and `aigw.gateway.config.policy_configurations.mcpauth_v1.gatewayhost` to its host, before the first install.

The default gateway is registered once, on the first start, so set `aiGateway.defaultGateway.vhost` before the first install. Changing it later doesn't update the registered gateway: ACP logs a warning and keeps the registered one, and the bundled gateway is managed, so the console and the API can neither edit its endpoint nor delete it. A different vhost later takes a fresh install: delete the `acp-data` volume and the Secrets as described above, then install again.

The gateway Secrets hook generates a self-signed listener certificate for `mcpauth_v1.gatewayhost` and keeps it. For a public HTTPS hostname, name your own `kubernetes.io/tls` Secret in `aigw.gateway.controller.tls.secret.name` (the hook then writes none), or replace the `acp-gateway-listener-tls` Secret and restart the gateway:

```bash
kubectl -n acp create secret tls acp-gateway-listener-tls --cert=gw.crt --key=gw.key --dry-run=client -o yaml | kubectl -n acp apply -f -
kubectl -n acp rollout restart deployment/acp-aigw-controller deployment/acp-aigw-gateway-runtime
```

## Switch on observability or the AI Hub

```bash
helm upgrade acp <chart> -n acp --reuse-values --set modules.ai-hub.enabled=true
```

The observability module tells agents where to send spans and the console where to read traces. Its data plane (the OTel collector, `observability-controller` and ClickHouse) runs outside this chart, for example as [`deployments/compose/observability`](../../compose/observability/docker-compose.yml) on a host of its own. `observability-controller` keeps a database of its own there, a SQLite file in its volume or your PostgreSQL, which this chart doesn't create. The evaluation runners that score monitor runs run there too, beside `observability-controller`: its runner port (8081) is in no Service or Ingress of this chart. On Kubernetes [the data plane's chart](../observability-controller/README.md#the-evaluation-runner) runs them. Give the module both of its URLs:

```bash
helm upgrade acp <chart> -n acp --reuse-values \
  --set modules.observability.enabled=true \
  --set modules.observability.otlpEndpoint=https://otlp.example.com \
  --set modules.observability.controllerUrl=https://traces.example.com
```

`modules.observability.gatewayOtlpEndpoint`, optional, is the collector's OTLP/gRPC port 4319 as AI gateways reach it, such as `https://gateway-otlp.example.com:4319`: `GET /api/v2/observability/setup` shows it, and ACP sends it, with a gateway key, to each gateway whose controller accepts it. With [the data plane's chart](../observability-controller/README.md#exposing-the-data-plane), gateways in the cluster reach `http://observability-controller-collector.observability.svc:4319`.

`observability-controller` needs a workload credential. Mint it in the running pod with `kubectl -n acp exec deploy/acp -- acp module credential observability observability-controller` and give it to the data plane.

## Switch on Shadow AI Discovery

Shadow AI Discovery finds AI agents your organization runs outside ACP. Its source code scan is a `docker run` command that the console builds and an admin runs on their own machine. The scan saves a results file, and the admin uploads it in the console. `scannerImage` is the image that command runs. A released chart sets it to the scanner image released with it, `ghcr.io/wso2/agent-manager/agent-discovery-scanner`. To run your own build of [`agent-discovery-scanner`](../../../agent-discovery-scanner), push it where your admins can pull it and set `scannerImage`. Unset, the console refuses to build the command.

```bash
helm upgrade acp <chart> -n acp --reuse-values \
  --set modules.shadow-ai-discovery.enabled=true \
  --set modules.shadow-ai-discovery.scannerImage=registry.example.com/agent-discovery-scanner:1.0.0
```

## Testing

`.github/scripts/helm-smoke.sh deployments/helm/acp` installs the chart on a k3d cluster, runs the Compose stack's smoke checks (`deployments/compose/scripts/smoke.sh acp`) against it, upgrades it with the same values, runs them again, and checks that the upgrade left the init Job's and the gateway hook's Secrets as they were. `.github/scripts/test-acp-chart.sh` renders the chart and checks what it renders. The Helm smoke workflow runs it on pull requests that touch the chart, and the release runs it on the packaged chart before it pushes the chart or drafts the GitHub release.

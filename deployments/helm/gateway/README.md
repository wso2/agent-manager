<!--
Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).

Choreo Labs LLC licenses this file to you under the Apache License,
Version 2.0 (the "License"); you may not use this file except
in compliance with the License.
You may obtain a copy of the License at

http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing,
software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
KIND, either express or implied.  See the License for the
specific language governing permissions and limitations
under the License.
-->

> Derived from the gateway Helm chart in [wso2/api-platform](https://github.com/wso2/api-platform) (`kubernetes/helm/gateway-helm-chart`, chart `2026.11.29-r1`, commit `792993c94bf5`) and changed; see [NOTICE](../../../NOTICE).

# API Platform Gateway Helm Chart

This chart packages the API Platform Gateway deployment (controller and gateway runtime) that is provided as raw manifests in `internal/controller/resources/api-platform-gateway-k8s-manifests.yaml`.

## Prerequisites

- Kubernetes 1.24+
- Helm 3.12+
- cert-manager (for TLS certificate management)
- `openssl` (to generate the required AES-256 at-rest encryption key)

## Installing cert-manager

The gateway requires cert-manager for TLS certificate management. Install it before deploying the gateway:

```bash
helm upgrade --install \
  cert-manager oci://quay.io/jetstack/charts/cert-manager \
  --version v1.19.1 \
  --namespace cert-manager \
  --create-namespace \
  --set crds.enabled=true \
  --debug --wait --timeout 10m
```

Verify the installation:
```bash
kubectl get pods -n cert-manager
```

## Installing the Chart

### Step 1: Create the encryption key Secret

Generate a 32-byte AES-256 key and store it in a Secret **in the namespace you install into**:

```bash
openssl rand 32 > default-aesgcm256-v1.bin
kubectl create secret generic gateway-encryption-keys \
  --from-file=default-aesgcm256-v1.bin=default-aesgcm256-v1.bin
rm default-aesgcm256-v1.bin   # don't leave the plaintext key on disk
# add -n <namespace> to both this command and `helm install` for a non-default namespace
```

### Step 2: Install the chart
For developers using SNAPSHOT images:
```bash
helm install ap-gateway . -f values-local.yaml
```

Install with default values:
```bash
helm install ap-gateway . \
  --set gateway.controller.encryptionKeys.enabled=true \
  --set gateway.controller.encryptionKeys.secretName=gateway-encryption-keys
```

Install with custom control plane configuration:
```bash
helm install ap-gateway . \
  --set gateway.controller.encryptionKeys.enabled=true \
  --set gateway.controller.encryptionKeys.secretName=gateway-encryption-keys \
  --set gateway.controller.controlPlane.host="host.docker.internal:8443" \
  --set gateway.controller.controlPlane.token.value="your-token-here"
```

Install in a specific namespace:
```bash
kubectl create namespace api-gateway
openssl rand 32 > default-aesgcm256-v1.bin
kubectl create secret generic gateway-encryption-keys -n api-gateway \
  --from-file=default-aesgcm256-v1.bin=default-aesgcm256-v1.bin
rm default-aesgcm256-v1.bin   # don't leave the plaintext key on disk
helm install ap-gateway . --namespace api-gateway \
  --set gateway.controller.encryptionKeys.enabled=true \
  --set gateway.controller.encryptionKeys.secretName=gateway-encryption-keys \
  --set gateway.controller.controlPlane.host="platform.example.com"
```

Install with custom values file:
The file must set `gateway.controller.encryptionKeys.enabled=true` and `secretName`:
```bash
helm install ap-gateway . -f custom-values.yaml
```

Unless you configure admin users, the install generates the management API admin credential and
the NOTES print how to read it. See [The management API admin credential](#the-management-api-admin-credential).

## Uninstalling the Chart

```bash
helm uninstall ap-gateway
```

Or with namespace:
```bash
helm uninstall ap-gateway --namespace api-gateway
```

## Upgrading the Chart

```bash
helm upgrade ap-gateway .
```

Upgrade with new values:
```bash
helm upgrade ap-gateway . -f custom-values.yaml
```

Upgrading a release installed by an earlier chart version that ran the old default `admin`/`admin`
user keeps it. See
[The management API admin credential](#the-management-api-admin-credential).

## Verifying the Installation

Check the status of the release:
```bash
helm status ap-gateway
```

List all resources:
```bash
kubectl get all -l app.kubernetes.io/instance=ap-gateway
```

Check pod logs:
```bash
# Controller logs
kubectl logs -l app.kubernetes.io/component=controller

# Gateway Runtime logs (Router + Policy Engine)
kubectl logs -l app.kubernetes.io/component=gateway-runtime
```

### Troubleshooting

- **`helm install` fails with `gateway.controller.encryptionKeys must be enabled ...`** — the
  chart is fail-closed on at-rest encryption. Complete
  [Step 1](#step-1-create-the-encryption-key-secret) (create the key Secret) and pass the
  `encryptionKeys` flags in [Step 2](#step-2-install-the-chart).
- **Controller pod is `CrashLoopBackOff` / never becomes Ready** — usually a missing or
  wrong-namespace encryption key Secret. Confirm it exists in the release namespace and that
  `default-aesgcm256-v1.bin` appears under `Data` with `32 bytes`:
  ```bash
  kubectl describe secret gateway-encryption-keys -n <namespace>
  ```
  If that entry is missing or misnamed (it must be `default-aesgcm256-v1.bin`), recreate the
  Secret. Also check the controller logs for the encryption-key error.

## Chart layout

```
helm-chart/
├── templates/
│   ├── gateway/
│   │   ├── controller/       # Deployment, Service, ConfigMap, PVC, Route
│   │   └── gateway-runtime/  # Deployment, Service
│   ├── serviceaccount.yaml
│   └── _helpers.tpl
├── values.yaml
└── README.md
```

Each major workload (controller, gateway-runtime) lives in its own nested template folder so their manifests remain isolated and easier to reason about.

## Configuration

All configurable values are documented in `values.yaml`. Component blocks are fully namespaced so overrides are intuitive:

- `gateway.controller.image` / `gateway.gatewayRuntime.image` – container image metadata and pull policies.
- `gateway.<component>.deployment.*` – pod-level knobs (replicas, probes incl. `startupProbe`, scheduling via `nodeSelector`/`tolerations`/`affinity`/`topologySpreadConstraints`, update `strategy`, `terminationGracePeriodSeconds`, `hostAliases`, `dnsPolicy`/`dnsConfig`, `automountServiceAccountToken`, env overrides, extra volumes) and enable/disable switches.
- `gateway.<component>.service.*` – service type/ports plus optional annotations and labels, and network tuning (`clusterIP`, `externalTrafficPolicy`, `loadBalancerClass`, `loadBalancerSourceRanges`, `ipFamilyPolicy`/`ipFamilies`, static `nodePorts.*`).
- `gateway.<component>.service.expose.*` – per-port toggles for publishing admin/debug ports on the Service. **All default to `false`** so admin surfaces stay pod-internal (reach them with `kubectl port-forward`). Available toggles: `controller.service.expose.admin` (controller admin, 9092), `gatewayRuntime.service.expose.routerAdmin` (Router/Envoy admin, 9901 — includes mutating endpoints, leave off unless trusted), `gatewayRuntime.service.expose.policyEngineAdmin` (policy-engine admin, 9002). Probes are unaffected; they target container ports directly. Note: the controller admin port is no longer exposed by default — set `expose.admin=true` to restore prior behavior. The runtime port key was renamed `envoyAdmin` → `routerAdmin`.
- The sensitive `/config_dump` route on the controller and policy-engine admin servers is **off by default** (returns 404), independent of the `expose.*` Service toggles above — set `gateway.config.controller.admin_server.config_dump.enabled=true` / `gateway.config.policy_engine.admin.config_dump.enabled=true` to turn it on. `/health` and other admin routes are unaffected, so liveness/readiness probes keep working either way. Envoy's admin interface (port 9901) is likewise off by default at the process level — nothing is even listening on it unless `gateway.gatewayRuntime.deployment.env.routerAdminEnabled=true`, and even then it binds loopback-only inside the pod. Enabling it also restores the graceful-drain-on-SIGTERM behavior. The Kubernetes probes do not depend on it.
- Probes are on by default and tuned so a dependency outage takes pods out of service without restarting them. Readiness: period 5 s × failureThreshold 3 (~15 s). Liveness: period 10 s × failureThreshold 12 (~2 min). The controller probes its management API: `/api/management/v1/health` for liveness and startup, `/api/management/v1/ready` for readiness. They answer 503 while the database is down or while the controller stops. The chart sets each probe's port and scheme from `gateway.config.controller.server.tls.enabled` (`rest` over HTTP, or `rest-tls` over HTTPS); a probe that sets its own `port` is rendered as given. The management listener opens only once startup has finished, so the probes see a refused connection until then; the startup probe allows 6 minutes, above `gateway.config.controller.health.database.startup_wait` (5m). These paths need a controller image that serves them; with an older image, probe `/api/admin/v1/health` on `port: admin` instead. The runtime probes the gateway health routes on the traffic listener (`/_gateway-health/healthy` for liveness, `/_gateway-health/ready` for readiness), answered by the policy engine; liveness depends on no dependency check, so once a runtime has its configuration a controller outage takes it out of the Service without restarting it. Its startup probe uses `/healthy` and allows 5 minutes; the traffic listener arrives with the first configuration from the controller, so a runtime that never receives one is restarted when the startup probe gives up. Set any `startupProbe` to `null` to disable it.
- `gateway.config.controller.health` / `gateway.config.policy_engine.health` – health check settings. `cache_ttl` sits at the top of each; for the controller it is how often the checks run in the background: a probe is answered from the latest result and never waits on the database, and a result older than `2 x cache_ttl + check_timeout` is reported as stalled (503); each check has its own sub-map: `gateway.config.controller.health.database` (`check_timeout`, `startup_wait`, `failure_window`, `failure_ratio`, `min_attempts`, `idle_period`, `pool_saturation`, `pool_wait_limit`), `gateway.config.policy_engine.health.xds_connection.grace` (how long the controller link may be down before readiness fails) and `gateway.config.policy_engine.health.python_executor.check_timeout`. An unknown key in these maps is rejected at startup. Health events go to stdout: one line when a check starts failing and one when it recovers.
- `gateway.config.controller.health.allowed_clients` / `gateway.config.router.health.allowed_clients` – the IPs or CIDRs allowed to call the controller's admin health and ready endpoints and the runtime's gateway health routes; when the list is set, other clients get 403. The default is `["*"]`, which allows every client, so kubelet probes pass even with an older config that has no setting. An empty list also allows every client. Only the connection's peer address counts, never forwarding headers. If you narrow it, keep the cluster's pod and node ranges (kubelet probes come from node addresses), and add external load balancers, or clients whose address is preserved (`externalTrafficPolicy: Local`), that call the runtime's readiness route.
- `gateway.controller.persistence` / `gateway.configMap` – PVC sizing/claims (plus PVC `labels`/`annotations`, e.g. `helm.sh/resource-policy: keep`) and component configuration payloads.
- `commonLabels` / `commonAnnotations` – applied to every resource the chart renders; per-resource labels/annotations win on key conflicts, except `app.kubernetes.io/component`, which the chart always sets on component resources (the gateway operator finds Services and Deployments by it).
- `gateway.controller.controlPlane` – control-plane connectivity. The host is non-secret and rendered directly into `config.toml`; the token comes from a Secret, as an env var (default) or a mounted file (`token.source`, see below). The controller log level is `gateway.config.controller.logging.level`.
- `gateway.controller.tls.*` – TLS certificate configuration for HTTPS listener using cert-manager or existing secrets.
- `gateway.controller.upstreamCerts.*` – Custom CA certificates for upstream backend TLS verification.
- `gateway.config.policy_engine.*` – policy engine configuration including xDS client settings and admin API.
- `gateway.config.api_key` / `gateway.config.subscriptions` – API-key policy tuning (length/algorithm/issuer) and opt-in application-subscription validation.
- `gateway.config.controller.audit` – audit records of management API changes (off by default) and their `stdout`/`file`/`http` outputs. The `file` output gets its own emptyDir (`gateway.controller.auditLogVolume`) and its `path` must sit under that mount; an `http` auth credential must be an `{{ env "NAME" "" }}` token with an empty default, or the render fails; inject the variable through `gateway.controller.deployment.extraEnv`. The gateway runtime reads the same config, and a `{{ file }}` token or a token it cannot resolve fails it.
- `gateway.<component>.deployment.podSecurityContext` / `securityContext` – pod and container security contexts, rendered as given (empty by default).
- `openshift.*` – OpenShift support, rendered only when `openshift.enabled=true`: an optional Route to the management API (`openshift.routes.managementApi`, off by default, edge termination). That Route fails at install time while `gateway.config.controller.auth` still has the chart's default `admin` password, or no authentication (no basic auth users and IDP off). The chart does not create Routes for API traffic, because the hostnames the gateway runtime serves come from the virtual hosts configured in `gateway.config.router.vhosts` and in each API definition. Create a Route to the `<release>-gateway-runtime` Service for each hostname you use.

Refer to the inline comments inside `values.yaml` for a complete matrix of options and the expected data types for each block.

### How configuration is delivered

The chart renders a full `config.toml` into a ConfigMap and mounts it into both the controller
and the policy engine. Non-secret settings are written directly from `gateway.config.*`. There
is **no `APIP_GW_*` environment-variable override** — environment variables reach the config only
through explicit `{{ env "NAME" "default" }}` interpolation tokens that the gateway resolves at
container startup. The chart uses this only for the runtime secrets that must not appear in the
ConfigMap:

- **Control-plane token** — set `gateway.controller.controlPlane.token.{value,secretName,key}`.
  It is injected into the container as `APIP_GW_CONTROLLER_CONTROLPLANE_TOKEN` and read back by an
  interpolation token in `config.toml`. The control-plane host is non-secret and rendered directly
  from `gateway.controller.controlPlane.host`.
- **Database password** — create the Secret and point a `passwordSecretRef` at it:
  ```bash
  kubectl create secret generic gateway-db --from-literal=password='<db-password>'
  # then: gateway.controller.postgres.passwordSecretRef.name=gateway-db   (postgres)
  #   or: gateway.controller.sqlserver.passwordSecretRef.name=gateway-db  (sqlserver)
  ```
  It is injected as `APIP_GW_CONTROLLER_STORAGE_POSTGRES_PASSWORD` /
  `APIP_GW_CONTROLLER_STORAGE_DATABASE_PASSWORD` and read back by an interpolation token in
  `config.toml`.

A plain `APIP_GW_*` env var with no matching token in `config.toml` is ignored.

#### Reading these secrets from mounted files instead of env vars

Each of the three secrets above has a `source` setting. `env` (the default) delivers it as the env
var described above. `file` mounts the Secret key read-only at `<mountPath>/<key>` and the
controller reads it through a `{{ file "<mountPath>/<key>" }}` token, so the value never enters the
pod environment (where, for example, an API definition's `{{ env "NAME" }}` template could read it).

The `{{ file }}` tokens are not written into `config.toml`, because the policy engine loads that
file too and would fail on a path that only the controller mounts. They go into a second key of the
same ConfigMap, `controller-secrets.toml`. Only the controller mounts it and loads it with a second
`-config` flag, merged over `config.toml`. With a full `dsn` in `file` mode, the `dsn` line moves
there as well.

| Secret | Settings | Default `mountPath` |
|---|---|---|
| Control-plane token | `gateway.controller.controlPlane.token.{source,secretName,key,mountPath}` | `/secrets/gateway-controller/controlplane` |
| PostgreSQL password | `gateway.controller.postgres.passwordSecretRef.{source,name,key,mountPath}` | `/secrets/gateway-controller/postgres` |
| SQL Server password | `gateway.controller.sqlserver.passwordSecretRef.{source,name,key,mountPath}` | `/secrets/gateway-controller/sqlserver` |
| Redis password (when `gateway.config.redis.enabled`) | `gateway.controller.redis.passwordSecretRef.{source,name,key,mountPath}` | `/secrets/gateway-controller/redis` |

The gateway runtime connects to the same Redis, so it gets the Redis password too: as the same env
var, or, with `source=file`, mounted at `/secrets/gateway-runtime/redis/<key>`. In that case
`config.toml` carries the runtime's `{{ file }}` token and `controller-secrets.toml` replaces it
for the controller.

For TLS to Redis, set `gateway.config.redis.tls.enabled`. A CA file (`ca_file`, for a Redis with a
private CA) or a client certificate (`cert_file` and `key_file`) is read by both the controller
and the runtime: mount it at the same path in both, with
`gateway.controller.deployment.extraVolumes`/`extraVolumeMounts` and
`gateway.gatewayRuntime.deployment.extraVolumes`/`extraVolumeMounts`.

All gateways of one organization must use the same Redis: a budget's limit is enforced on the
totals in Redis, so separate Redis servers would each allow the whole limit.

```bash
helm install gateway . \
  --set gateway.controller.encryptionKeys.enabled=true \
  --set gateway.controller.encryptionKeys.secretName=gateway-encryption-keys \
  --set gateway.controller.controlPlane.token.source=file \
  --set gateway.controller.controlPlane.token.secretName=gateway-cp-token \
  --set gateway.config.controller.storage.type=postgres \
  --set gateway.config.controller.storage.postgres.host=postgres.db.svc \
  --set gateway.config.controller.storage.postgres.database=gateway \
  --set gateway.config.controller.storage.postgres.user=gateway \
  --set gateway.controller.postgres.passwordSecretRef.source=file \
  --set gateway.controller.postgres.passwordSecretRef.name=gateway-db
```

A database password is only mounted when its database is in use: the PostgreSQL settings take
effect with `storage.type=postgres`, the SQL Server settings with `storage.type=sqlserver`.

- `file` requires the Secret name (`token.secretName` / `passwordSecretRef.name`), except for
  Redis: leaving `gateway.controller.redis.passwordSecretRef.name` empty renders no password,
  which suits an unauthenticated Redis. A literal `token.value` cannot be mounted, so it is
  rejected with `source=file`.
- `mountPath` must be inside a directory the controller's `{{ file }}` token may read:
  `/secrets/gateway-controller` or `/etc/gateway-controller`, or a directory listed in
  `APIP_CONFIG_FILE_SOURCE_ALLOWLIST` (set it through `gateway.controller.deployment.extraEnv`).
  Anywhere else, the controller refuses to start. `APIP_CONFIG_FILE_SOURCE_ALLOWLIST` replaces the
  default directories rather than adding to them, so list every directory the controller still
  reads from, e.g. `/secrets/gateway-controller,/etc/gateway-controller,/vault/secrets`.
- Each mounted secret needs its own `mountPath`, distinct from the encryption-key mount, from
  the certificate mounts the chart makes (`/app/listener-certs`, `/app/rest-api-certs` and
  `/app/certificates`, while each is enabled), and from any
  `gateway.controller.deployment.extraVolumeMounts` path; the chart fails to render otherwise.
- With a full `dsn`, reference the mounted file in it, e.g.
  `postgres://user:{{ file "/secrets/gateway-controller/postgres/password" }}@host:5432/db`.
  The chart fails to render if the DSN does not reference that exact path. The file's contents are
  inserted into the URL as they are, so a password containing URL-reserved characters (`@`, `:`,
  `/`, `?`, `#`, `%`) must be stored URL-encoded in the Secret, or use the individual connection
  fields (`host`, `user`, ...) instead of a DSN. The same applies to the `{{ env }}` token.
- Like the env var, the file is read once at startup: restart the controller after rotating the
  Secret. The gateway runtime reads the Redis password at startup too, so after rotating that
  Secret restart both the controller and the runtime Deployments.

#### The management API admin credential

The chart ships no default credential. When `gateway.config.controller.auth.basic` is enabled
and its `users` list is empty (the default), the chart provides one admin user from
`gateway.controller.adminCredentials`. The user reads its password from a Secret mounted as a
file, so the password is not in the ConfigMap, the pod environment or the Helm values:

| Situation | Admin credential |
|---|---|
| `adminCredentials.existingSecret` set | User `adminCredentials.username` (default `admin`), password from that Secret's `existingSecretKey` (default `password`). |
| Fresh install | A random 32-character password generated into the Secret `<release>-gateway-admin-credentials` (keys `username`, `password`). The NOTES print the commands that read it. |
| Upgrade of a release that generated its credential | The same Secret and password, reused. If the Secret was deleted, the upgrade fails instead of generating a different credential. |
| Upgrade of a release made by an earlier chart version that ran its default `admin`/`admin` user | That user, unchanged, with a warning in the NOTES. Set `existingSecret` or `users` to replace it. |
| Upgrade of a release made by an earlier chart version with other users, or basic auth off | A generated credential, as on a fresh install: `admin`/`admin` was not in use, so it is not introduced. |
| `users` set in values | Exactly those users; nothing is generated. |

Read a generated credential with:

```bash
kubectl get secret <release>-gateway-admin-credentials -o jsonpath='{.data.username}' | base64 -d; echo
kubectl get secret <release>-gateway-admin-credentials -o jsonpath='{.data.password}' | base64 -d; echo
```

- The chart records which case applied in the annotation
  `gateway.api-platform.wso2.com/admin-credentials` on the `<release>-gateway-config` ConfigMap and
  reads it back on the next upgrade. Do not remove it.
- The generated Secret has `helm.sh/resource-policy: keep`, so `helm uninstall` leaves it and a
  reinstall with the same release name reuses it. Delete it yourself to get a new credential on the
  next install.
- The chart reads the existing Secret with `lookup`, which needs cluster access. A render without
  it (`helm template`, Argo CD, `--dry-run=client`) generates a new password every time, replacing
  the previous one; the rendered Secret and the NOTES carry a warning. With such tools, create the
  Secret yourself and set `adminCredentials.existingSecret`.
- The generated password appears base64-encoded in the release manifest (`helm get manifest`,
  `helm install --debug`), which is stored in a Secret in the same namespace.
- Changing the password in the Secret rolls the controller on the next `helm upgrade` (the pod
  carries a checksum of it). Until then the controller keeps the password it read at startup.
- `adminCredentials.generate: false` turns generation off. Basic auth then needs `users`,
  `existingSecret`, or IDP auth enabled; otherwise the chart fails to render, because a
  basic-auth block with no users would let every request through. The gateway operator sets it,
  and always passes the admin user itself.

#### Admin users with a password from a Secret

A basic-auth user in `gateway.config.controller.auth.basic.users` can take its password from a
Kubernetes Secret through `passwordSecretRef` instead of `password`, so the password never appears
in the ConfigMap or the Helm release. It takes the same `source` switch as the secrets above:

```yaml
gateway:
  config:
    controller:
      auth:
        basic:
          enabled: true
          users:
            - username: gw-admin
              passwordSecretRef:
                name: gateway-admin   # required
                key: password         # default "password"
                source: file          # env (default) | file
              roles: ["admin"]
```

| `source` | How the controller receives the password |
|---|---|
| `env` | Env var `APIP_GW_CONTROLLER_AUTH_BASIC_USER_<index>_PASSWORD` from the Secret, read by a `{{ env }}` token in `config.toml` |
| `file` | The key mounted read-only at `<mountPath>/<key>` (default `mountPath`: `/secrets/gateway-controller/basic-auth/user-<index>`), read by a `{{ file }}` token |

- A user sets `password` or `passwordSecretRef`, never both; the chart fails to render otherwise.
- `key` follows the Kubernetes Secret key rules (letters, digits, `-`, `_`, `.`; at most 253
  characters; not starting with `..`). With `source: file` it also cannot contain `..`, because the
  controller rejects a `{{ file }}` path containing `..`.
- When any user uses `source: file`, the whole `[controller.auth.basic]` block, every user included,
  is rendered into `controller-secrets.toml` instead of `config.toml`. The second `-config` file
  replaces arrays rather than merging them, so the users list has to stay together.
- Set `password_hashed: true` if the Secret holds a bcrypt hash. Leave it `false` when the gateway
  operator manages the gateway (`APIGateway.spec.adminCredentials`): the operator needs the plain
  password to call the management API.
- The `mountPath` rules above apply, and the Secret is mounted only while basic auth is enabled.
  While it is disabled, a user with only a `passwordSecretRef` is rendered with an empty password,
  which the controller ignores, and the Secret need not exist.
- A username cannot contain `:` (HTTP Basic authentication splits on the first `:`) or control
  characters; the chart fails to render otherwise.
- With `source: file`, trailing spaces, tabs and newlines are trimmed from the file, so a Secret
  created with `kubectl create secret generic --from-file` works as is. With `source: env`, the
  value is used exactly as stored.
- The chart declares this support in its `Chart.yaml` annotation
  `gateway.api-platform.wso2.com/features: basicAuthPasswordSecretRef`. The gateway operator,
  released separately, reads it to decide how to deliver the admin password: through
  `passwordSecretRef` (a mounted file) when the chart declares it, or as an environment variable
  through the controller's `extraEnv` with an older chart. Keep the feature in that list in every
  later chart version.
- The password is read once at startup, so the controller must restart after the Secret is rotated:
  - With a plain Helm install, restart it yourself (`kubectl rollout restart deployment
    <release>-gateway-controller`); Helm does not watch Secrets.
  - For an `APIGateway` managed by the gateway operator, the operator rolls the controller pod when
    any Secret referenced by `spec.adminCredentials` or by a `passwordSecretRef` in the
    `spec.configRef` values changes.
  - For a Kubernetes Gateway API `Gateway` managed by the operator, the operator does not roll the
    pod: restart the controller yourself. Until then the operator, which signs in with the current
    Secret value, gets 401 from the management API.

### Raw config passthrough (`gateway.config_toml`)

For configuration the chart doesn't model as structured `gateway.config.*` values, use
`gateway.config_toml` — a raw TOML string rendered into the generated `config.toml`. It is
injected at the **top of the file, above every `[table]` section**, so it can carry two shapes:

- **Bare root keys** — e.g. policy "system parameters" that policies read as `${config.<key>}`
  (the Azure Content Safety, AWS Bedrock Guardrail, embedding-provider, Redis, and similar
  policies). TOML requires bare keys to precede all `[table]` headers, which is why the block
  leads the file.
- **Whole `[table]` sections** — a custom section the chart doesn't render. Tables are
  order-independent, so these work from the top too.

Do **not** redefine a table the chart already emits (`[controller.server]`, `[router]`, etc.) —
TOML rejects a duplicate table.

`config.toml` is rendered into a **ConfigMap, not a Secret**, so it must not hold plaintext
secrets. For any secret value, supply a `{{ env "NAME" }}` or `{{ file "/path" }}` interpolation
token (resolved by the gateway at startup, same mechanism as the control-plane token and DB
password above) instead of a literal — each token reads from a different source, so back it with
the matching mechanism:

- `{{ env "NAME" }}` reads an environment variable — inject it via
  `gateway.gatewayRuntime.deployment.extraEnv`.
- `{{ file "/path" }}` reads a mounted file — mount the Secret via
  `gateway.gatewayRuntime.deployment.extraVolumes` / `extraVolumeMounts` under one of the allowed
  source dirs (`/etc/gateway-runtime`, `/secrets/gateway-runtime`) and point the token at that
  mount path.

Example — the Azure Content Safety content-moderation policy (endpoint is non-secret, the
subscription key is a secret):

```yaml
gateway:
  config_toml: |
    azurecontentsafety_endpoint = "https://your-resource.cognitiveservices.azure.com"
    azurecontentsafety_key = '{{ env "APIP_GW_AZURE_CONTENT_SAFETY_KEY" }}'
  gatewayRuntime:
    deployment:
      extraEnv:
        - name: APIP_GW_AZURE_CONTENT_SAFETY_KEY
          valueFrom:
            secretKeyRef:
              name: azure-content-safety   # kubectl create secret generic azure-content-safety --from-literal=subscription-key='<key>'
              key: subscription-key
```

### Storage backends and scaling

`gateway.config.controller.storage.type` selects the controller's database:

| Type | Config block | Replicas |
| --- | --- | --- |
| `sqlite` (default) | `storage.sqlite` | Single replica only — the DB is a file on a PersistentVolume |
| `postgres` | `storage.postgres` | Multi-replica |
| `sqlserver` | `storage.database` | Multi-replica |

Notes:

- `gateway.controller.hpa.enabled=true` requires `postgres` or `sqlserver`; the chart fails to
  render with `sqlite`, which cannot serve multiple replicas.
- The PersistentVolumeClaim backs the SQLite file only. With `postgres`/`sqlserver` no claim is
  created or mounted regardless of `gateway.controller.persistence.enabled`, so replicas are not
  pinned to a single node by a `ReadWriteOnce` volume. If you are switching an existing release
  from `sqlite` to an external database and want to retain the old claim, annotate it with
  `helm.sh/resource-policy: keep` before upgrading.
- SQL Server connection encryption is on by default
  (`storage.database.options.encrypt="true"`, `trust_server_certificate="false"`), matching the
  gateway-controller binary. Relax these only for a local/dev SQL Server without a trusted
  certificate.
- Prefer the individual `host`/`port`/`database`/`user` fields over `dsn`: a DSN is rendered
  verbatim into the ConfigMap, so an embedded password would be stored in plaintext instead of
  being injected from the Secret above.

## At-rest Encryption (Required)

At-rest encryption of stored secrets is **mandatory and fail-closed**: the gateway-controller
will not start without its AES-256 key, and the chart **refuses to render** unless
`gateway.controller.encryptionKeys.enabled=true` with a `secretName`. There is no
development/demo bypass, and nothing is auto-generated — you provision the key.

Create the Secret and enable it as shown in
[Step 1](#step-1-create-the-encryption-key-secret) and
[Step 2](#step-2-install-the-chart) of *Installing the Chart*.

Details:
- The Secret must live in the **same namespace** as the release.
- The Secret's key entry must be named `default-aesgcm256-v1.bin` — it must match the filename in
  `gateway.config.controller.encryption.providers[].keys[].file` (default
  `/app/data/aesgcm-keys/default-aesgcm256-v1.bin`; the mount directory is
  `gateway.controller.encryptionKeys.mountPath`).
- Rotating the key makes previously-encrypted data unreadable.

## TLS Certificate Configuration

The gateway controller supports HTTPS with automatic certificate management via cert-manager or manual certificate provisioning.

### Using cert-manager (Recommended)

If you followed the installation steps above, cert-manager is already installed in your cluster. The chart will automatically:
1. Create a self-signed Issuer for development
2. Generate a TLS certificate automatically

```bash
# Simple installation with automatic TLS
helm install ap-gateway . \
  --set gateway.controller.tls.enabled=true
```

For production, configure a proper issuer (Let's Encrypt, corporate CA):

```yaml
gateway:
  controller:
    tls:
      enabled: true
      certificateProvider: cert-manager
      certManager:
        createIssuer: false  # Don't create default self-signed issuer
        issuerRef:
          name: letsencrypt-prod
          kind: Issuer  # or ClusterIssuer
        commonName: api.example.com
        dnsNames:
          - api.example.com
          - "*.api.example.com"
```

### Using Existing Secret

```bash
# Create a secret with your TLS certificate
kubectl create secret tls gateway-tls \
  --cert=path/to/tls.crt \
  --key=path/to/tls.key

# Install with existing secret
helm install ap-gateway . \
  --set gateway.controller.tls.enabled=true \
  --set gateway.controller.tls.certificateProvider=secret \
  --set gateway.controller.tls.secret.name=gateway-tls
```

### HTTPS for the Controller REST API

The gateway controller's management REST API serves plain HTTP on 9090 by default. Set
`gateway.config.controller.server.tls.enabled=true` to serve it over HTTPS on 9093 instead.
When TLS is on, the controller does **not** start the plaintext listener, and the
controller Service publishes `rest-tls` (`gateway.controller.service.ports.restTls`) in
place of `rest`.

The certificate comes from `gateway.controller.restApiTls` and is mounted at
`/app/rest-api-certs` (the default `cert_path`/`key_path`):

```bash
# cert-manager, chart's self-signed Issuer; certificate covers the controller Service DNS names
helm install ap-gateway . \
  --set gateway.config.controller.server.tls.enabled=true

# Existing secret
kubectl create secret tls controller-rest-api-tls --cert=path/to/tls.crt --key=path/to/tls.key
helm install ap-gateway . \
  --set gateway.config.controller.server.tls.enabled=true \
  --set gateway.controller.restApiTls.certificateProvider=secret \
  --set gateway.controller.restApiTls.secret.name=controller-rest-api-tls
```

For production with cert-manager, set `gateway.controller.restApiTls.certManager.issuerRef`
to your own Issuer/ClusterIssuer. Protocol versions, cipher suites and key-exchange groups
are under `gateway.config.controller.server.tls`. With `openshift.routes.managementApi`
enabled, set its `tls.termination` to `passthrough` or `reencrypt`; `edge` is rejected while
the API serves HTTPS. With `passthrough`, the default certificate also covers the Route
`hostname`. `reencrypt` needs a certificate the router can verify: a real issuer (plus
`destinationCACertificate` if the router does not already trust it) or a Secret signed by the
OpenShift service CA. The chart's self-signed Issuer is rejected unless
`destinationCACertificate` is set.

The controller loads the certificate at startup, so restart the controller after the
certificate is renewed.

### Custom Upstream Certificates

For backends with self-signed or custom CA certificates:

```bash
# Create a secret or configmap with CA certificates
kubectl create secret generic upstream-ca-certs \
  --from-file=ca1.crt=path/to/ca1.crt \
  --from-file=ca2.crt=path/to/ca2.crt

# Install with upstream certs
helm install ap-gateway . \
  --set gateway.controller.upstreamCerts.enabled=true \
  --set gateway.controller.upstreamCerts.secretName=upstream-ca-certs
```

Refer to the inline comments inside `values.yaml` for a complete matrix of options and the expected data types for each block.

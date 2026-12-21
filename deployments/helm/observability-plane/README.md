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

# Observability data plane on Kubernetes

This chart runs the observability module's data plane on Kubernetes, on its own: in another namespace or another cluster than ACP. It is the Kubernetes form of [`deployments/compose/observability`](../../compose/observability/docker-compose.yml), which runs the same data plane on a host of its own. [Traces](../../../docs/platform/observability.md) explains what each part does.

It runs:

- the **OTel collector**, which takes agents' spans over OTLP/HTTP, checks their span keys and writes the spans to the trace store;
- **observability-controller**, which serves traces to signed-in users, signs agents' span keys and serves their public keys to the collector;
- **ClickHouse**, the trace store: a bundled one for trials, or your own;
- **evaluation runners**, which score monitor runs, once you turn them on ([The evaluation runner](#the-evaluation-runner));
- an **init Job**, which writes each part's settings and passwords into a Secret of its own, and a **schema Job**, which applies the trace store's schema.

ACP runs from the product chart ([`deployments/helm/acp`](../acp/README.md)), with its observability module on. The data plane opens the only connection between the two: observability-controller connects to ACP's internal server with a workload credential. ACP never calls the data plane.

Every name follows the release: a release `observability-plane` creates `observability-plane-controller`, `observability-plane-collector`, `observability-plane-clickhouse` and the Secrets `observability-plane-*`. Another release name, `obs`, gives `obs-observability-plane-*`; `fullnameOverride` replaces the whole prefix.

## Installing

The commands below put ACP's release `acp` in namespace `acp` and the data plane in namespace `observability`, in the same cluster. For another cluster, use the addresses you exposed instead of the Service names.

1. Give ACP's internal server a certificate that names the host observability-controller connects to, `acp.acp.svc` here. Without one it serves a certificate it made itself, for `localhost` only. Put the certificate in a `kubernetes.io/tls` Secret in ACP's namespace, for `internalTls.existingSecret` below, and the CA that signed it in a Secret with the key `ca.crt` in the data plane's namespace. [Gateways outside the cluster](../acp/README.md#gateways-outside-the-cluster) in the product chart's README covers the certificate and the bundled gateway's trust in it.

   ```bash
   kubectl -n acp create secret tls acp-int --cert=tls.crt --key=tls.key
   kubectl create namespace observability
   kubectl -n observability create secret generic acp-ca --from-file=ca.crt=ca.crt
   ```

2. Turn the observability module on in ACP, with the addresses agents and browsers will reach the collector and observability-controller at ([Exposing the data plane](#exposing-the-data-plane)):

   ```bash
   helm upgrade acp <chart> -n acp --reuse-values \
     --set internalTls.existingSecret=acp-int \
     --set modules.observability.enabled=true \
     --set modules.observability.otlpEndpoint=https://otlp.example.com \
     --set modules.observability.controllerUrl=https://traces.example.com
   ```

   `controllerUrl` must be https unless its host is `localhost`, since browsers send the user's sign-in token to it. With plain http to another host, ACP does not start.

3. Make observability-controller's workload credential once, in the running ACP pod, and put it in a Secret in the data plane's namespace. ACP keeps only its hash. The command writes the credential to a file in the pod (`--out`), since its own output also carries an audit record, and the file is removed once read:

   ```bash
   kubectl -n acp exec deploy/acp -- sh -c 'f=/tmp/credential; acp module credential observability observability-controller --out "$f" >/dev/null && cat "$f"; s=$?; rm -f "$f"; exit $s' > credential
   kubectl -n observability create secret generic observability-controller-credential --from-file=credential=credential
   rm credential
   ```

   The module must be on for this to work.

   For [an organization's own plane](../../../docs/platform/observability.md#an-organizations-own-plane), the credential comes from the console instead: an admin of the organization opens **Infrastructure**, then **Observability plane**, chooses **Connect your own** and then **Create credential**. Put that credential in the same Secret. The plane's addresses are given in the console there, not in the product chart's values.

4. Install the chart:

   ```bash
   helm install observability-plane oci://ghcr.io/wso2/agent-manager/helm-charts/choreo-ai-gateway-observability-plane --version <version> \
     -n observability \
     --set agentManager.internalUrl=https://acp.acp.svc:9243 \
     --set agentManager.caSecret=acp-ca \
     --set agentManager.credential.existingSecret=observability-controller-credential \
     --set config.controller.keys_url=https://acp.example.com/auth/external/jwks.json \
     --set config.controller.allowed_origins=https://acp.example.com \
     --set clickhouse.bundled=true \
     --wait
   ```

   `<version>` is the ACP release. `controller.keys_url` is ACP's public keys at its public host, which check signed-in users' tokens. Use https: whoever answers there decides which tokens are accepted. With both in one cluster, `http://acp.acp.svc:8080/auth/external/jwks.json` also reaches them, without TLS. `controller.allowed_origins` is the console's origin, which may read traces from a browser. `clickhouse.bundled=true` runs the bundled ClickHouse, for a trial. For your own ClickHouse, leave it and `--wait` out and name yours instead ([Your own ClickHouse](#your-own-clickhouse)).

5. Check that observability-controller connected:

   ```bash
   kubectl -n acp exec deploy/acp -- acp module health observability
   ```

   It shows `ok` once observability-controller is connected, and `degraded` while none is.

With ACP in another cluster, `config.controller.core_host` stands for both settings above: with `acp.example.com` the keys are at `https://acp.example.com/auth/external/jwks.json` and the console's origin is `https://acp.example.com`. `agentManager.internalUrl` still names the internal server, `https://acp-internal.example.com:443` for example.

## Settings

| Value | Default | Meaning |
|---|---|---|
| `agentManager.internalUrl` | | ACP's internal server as observability-controller reaches it, `https://<host>:<port>`. Required. |
| `agentManager.caSecret` | | A Secret (key `ca.crt`) with the CA that signed the internal server's certificate. Empty: the system's CAs. |
| `agentManager.insecureSkipVerify` | `false` | Skip checking the internal server's certificate, only for a trial against the one ACP made itself. Not with `caSecret`. |
| `agentManager.credential.existingSecret` | | The Secret holding observability-controller's workload credential. Required. |
| `agentManager.credential.key` | `credential` | Its key. |
| `config` | | The data plane's settings, nested under their sections as in [`observability.yaml`](../../compose/observability.yaml) (`--set config.controller.keys_url=...`): `controller.keys_url`, `controller.allowed_origins`, `controller.core_host`, `clickhouse.url`, `clickhouse.database`, `clickhouse.ttl_days`, the identity provider's keys, the MCP server's `controller.public_url` and `controller.mcp_authorization_server`, and `controller.judge_hosts` ([Data-plane settings](../../../docs/platform/observability.md#data-plane-settings)). No password goes here. The chart sets the keys only it knows, and refuses them here. |
| `runner.enabled` | `false` | Run evaluation runners ([The evaluation runner](#the-evaluation-runner)). |
| `runner.image` | `evaluation-runner:dev`, the release's in a released chart | The runner's image. |
| `runner.replicas` | `1` | Copies of the runner. Each scores one batch at a time. |
| `runner.extraEnv` | | More of [the runner's settings](../../../evaluation-job/README.md#settings), as env entries. |
| `runner.resources` | 1 CPU, `1Gi` | The runner's requests and limits. Keep a memory limit: without one the runner turns custom code off. |
| `clickhouse.bundled` | `false` | `false`: your own ClickHouse, at `config`'s `clickhouse.url`, with `clickhouse.existingSecret`. `true`: the bundled ClickHouse, for trials. |
| `clickhouse.existingSecret` | | Your own ClickHouse's five passwords ([Your own ClickHouse](#your-own-clickhouse)). |
| `clickhouse.persistence.size`, `.storageClass` | `10Gi` | The bundled ClickHouse's volume. |
| `migrate.timeoutSeconds` | `900` | How long the schema Job tries to reach the store. |
| `controller.replicas`, `collector.replicas` | `1` | Copies of each. Every copy of observability-controller signs with the same key. More than one observability-controller needs `controller.database.url`, and the chart refuses it with `runner.enabled` ([The evaluation runner](#the-evaluation-runner)). |
| `controller.database.url`, `.user`, `.existingSecret` | | observability-controller's own database as your PostgreSQL: `postgres://host[:port]/name?sslmode=verify-full` with no login, its login, and a Secret with that login's password under the key `password`. Unset: SQLite on the volume below. |
| `controller.persistence.size`, `.storageClass` | `1Gi` | observability-controller's SQLite volume, without `controller.database.url`. One copy holds it at a time, so an upgrade stops the old copy before it starts the new one. |
| `controller.service`, `collector.service` | `ClusterIP` | The Service's type, port and annotations. `collector.service.gatewayPort` (`4319`) is the collector's port for AI gateways. |
| `controller.ingress`, `collector.ingress` | off | An Ingress with `className`, `annotations`, `host` and `tls`. |
| `image` | `observability-controller` | The image of observability-controller, the schema Job and the init Job's `init` container. A release pins it to its own published image. |
| `collector.image`, `clickhouse.image`, `initJob.image` | | The collector's, ClickHouse's and kubectl's images. |
| `nodeSelector`, `tolerations`, `affinity`, `podAnnotations` | | For every pod. |

## Trusting ACP

observability-controller opens one WebSocket to ACP's internal server, `agentManager.internalUrl`, and checks its certificate:

- A publicly trusted certificate needs nothing more.
- For a private CA, put the CA certificate in a Secret with the key `ca.crt`, in the release namespace, and set `agentManager.caSecret`. The chart adds it to the system's CAs in observability-controller (`SSL_CERT_DIR`). observability-controller reads the CA when it starts, so after changing the Secret, restart it: `kubectl -n observability rollout restart deployment/observability-plane-controller`.
- `agentManager.insecureSkipVerify: true` skips the check. observability-controller logs a warning when it starts.

Until it connects, observability-controller signs no span key, so agents get none, and `acp module health observability` shows `degraded`.

## Exposing the data plane

Agents send spans to the collector's Service, `<fullname>-collector`, on port 4318. Browsers and amctl read traces from observability-controller's Service, `<fullname>-controller`, on port 8080; the same port, and so `controller.ingress`, carries the MCP server at `/mcp` ([From an MCP client](../../../docs/platform/observability.md#from-an-mcp-client)). To reach them from outside the cluster, set `collector.ingress` and `controller.ingress` (or a Service of type `LoadBalancer`), with TLS, and give their addresses to ACP's module as `otlpEndpoint` and `controllerUrl`. [Before exposing the data plane beyond localhost](../../../docs/platform/observability.md#before-exposing-the-data-plane-beyond-localhost) lists what to check.

AI gateways send their spans over OTLP/gRPC to the collector's Service on port 4319 (`collector.service.gatewayPort`), with a gateway key that observability-controller signs and keeps in its own database, so every copy serves and cancels the same keys. Give that address, as gateways reach it, to ACP's module as `gatewayOtlpEndpoint`: `http://observability-plane-collector.observability.svc:4319` for gateways in the cluster. For a gateway outside it, use a Service of type `LoadBalancer` or a proxy that passes gRPC, with TLS: each export carries the gateway key ([Gateway spans](../../../docs/platform/observability.md#gateway-spans)).

## Your own ClickHouse

The bundled ClickHouse's logins accept only loopback and private addresses (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`). On a cluster whose pods have other addresses, such as `100.64.0.0/10`, use your own ClickHouse and change the `HOST` list in its setup SQL.

This is the default: name your ClickHouse in `config`, with an https URL, and its logins' Secret:

```yaml
clickhouse:
  bundled: false
  existingSecret: clickhouse-logins
config:
  clickhouse:
    url: https://clickhouse.example.com:8443
```

The data plane uses five logins: `acp_migrator` (the schema), `acp_reader`, `acp_cleaner` and `acp_scorer` (observability-controller) and `acp_writer` (the collector). Choose their passwords and put them in a Secret in the release namespace:

```bash
kubectl -n observability create secret generic clickhouse-logins \
  --from-literal=migrator-password=<password> --from-literal=reader-password=<password> \
  --from-literal=cleaner-password=<password> --from-literal=scorer-password=<password> \
  --from-literal=writer-password=<password>
```

Install the chart without `--wait`: observability-controller starts only once the schema is in place, and the schema Job needs the logins. Then print the setup SQL the init Job wrote (password hashes only), apply it once as your ClickHouse's admin, and wait for the pods. The schema Job tries again until the logins work, for `migrate.timeoutSeconds`; after that, `helm upgrade` runs it again.

```bash
kubectl -n observability get secret observability-plane-store-files -o jsonpath='{.data.setup\.sql}' | base64 -d > observability-setup.sql
clickhouse-client --host clickhouse.example.com --secure --user <admin> --ask-password --multiquery < observability-setup.sql
kubectl -n observability wait --for=condition=available deployment -l app.kubernetes.io/instance=observability-plane --timeout=10m
```

The notes in [Your own ClickHouse](../../../docs/platform/observability.md#your-own-clickhouse) on rerunning the SQL and on the logins' `HOST` apply. To change a password, update the Secret, run `helm upgrade`, apply the SQL again and restart observability-controller and the collector.

## The evaluation runner

Evaluation runners score monitor runs: each asks observability-controller for a batch of traces, scores it and sends the scores back ([`evaluation-job`](../../../evaluation-job/README.md)). The chart runs none until you turn them on, because a runner runs evaluators' code and takes 1 GB of memory. Without a runner, a monitor run waits, then fails after 30 minutes.

1. Turn the runners on. A released chart names the release's runner image:

   ```bash
   helm upgrade observability-plane <chart> -n observability --reuse-values \
     --set runner.enabled=true
   ```

   `acp module health observability` then says a runner asked for work.

   From a checkout, build the image first, from the repository's root, push it where the cluster pulls from, and name it:

   ```bash
   make -C evaluation-job docker-build TAG=<tag>
   docker tag evaluation-runner:<tag> <registry>/evaluation-runner:<tag>
   docker push <registry>/evaluation-runner:<tag>
   helm upgrade observability-plane <chart> -n observability --reuse-values \
     --set runner.enabled=true \
     --set runner.image.repository=<registry>/evaluation-runner \
     --set runner.image.tag=<tag>
   ```

2. For LLM judges, `controller.judge_hosts` lists the hosts a judge connection may name, as `host:port`. The chart lists `api.openai.com:443` and `api.anthropic.com:443`. To call another provider, or the AI Gateway from the address the console shows for an LLM proxy, set the whole list: a value replaces the chart's. An entry may also be `*.example.com:443`, any subdomain on that port, or `*` alone, every host, only on a plane that serves one organization ([Judge hosts](../../../docs/platform/observability.md#how-a-run-is-scored)). Empty, every LLM judge fails, and built-in and custom code evaluators still run. The product chart's bundled gateway answers at `http://<release>-gateway-runtime:8080` by default, a name only ACP's own namespace resolves. For a data plane in another namespace, give the gateway its full name in the product chart, then name it here:

   ```bash
   helm upgrade acp <chart> -n acp --reuse-values \
     --set aiGateway.defaultGateway.vhost=http://acp-aigw-gateway-runtime.acp.svc:8080 \
     --set aigw.gateway.config.policy_configurations.mcpauth_v1.gatewayhost=acp-aigw-gateway-runtime.acp.svc
   helm upgrade observability-plane <chart> -n observability --reuse-values \
     --set config.controller.judge_hosts='acp-aigw-gateway-runtime.acp.svc:8080\,api.openai.com:443\,api.anthropic.com:443'
   ```

What the chart runs, and where it differs from Compose:

- **One observability-controller.** The chart refuses `runner.enabled` with `controller.replicas` above 1. A batch is held in the memory of the copy that handed it out, and the runner port's Service reaches every copy, so with several a runner's renew or result reaches another copy, which answers 409, and the batch is scored again.
- **The runner port.** Runners reach observability-controller's runner port (8081) through a Service of its own, `<fullname>-controller-runner`, which is always `ClusterIP` and in no Ingress. Each call carries the runner token, from the Secret `<fullname>-runner-files`, which only runner pods mount.
- **The container** is the one Compose runs: root with only the SETUID, SETGID and KILL capabilities, no privilege escalation, a read-only root, and `/tmp` and `/sandbox` in memory. An init container gives `/sandbox` to the sandbox user first, with CHOWN only. A namespace whose Pod Security level is `restricted` refuses these pods; `baseline` admits them.
- **Custom code** runs only when the runner's container has a process limit of its own. Compose sets one (`pids_limit`); a pod can't. Where the container runtime sets none, the runner turns custom code off, and built-in evaluators and LLM judges still run. The runner's health says which:

  ```bash
  kubectl -n observability exec deploy/observability-plane-runner -- python -c \
    "import urllib.request; print(urllib.request.urlopen('http://127.0.0.1:8080/healthz').read().decode())"
  ```

- Compose's `ipc: none` has no form in a pod: the pod has an IPC namespace of its own, which nothing else joins.

**Who should reach what.** The chart writes no NetworkPolicy, like the product chart. If your cluster enforces them, allow into observability-controller port 8080 from anywhere and port 8081 from the runner pods only; into the bundled ClickHouse from observability-controller, the collector and the schema Job only; and nothing into the runners. Allow the runners out only to observability-controller's port 8081, DNS and the AI Gateway.

## The data plane's Secrets

The init Job runs before every install, upgrade and rollback. It runs `observability-controller init` with the settings from `config` and writes, in the release namespace:

- `<fullname>-controller-files`, `-migrate-files`, `-collector-files` and `-store-files`: each reader's settings and its own passwords, and the store's user file and setup SQL. Only the pod that reads a Secret mounts it. With the bundled ClickHouse the passwords are made on the first install and kept: the Job reads them back from these Secrets each time. With your own, they come from `clickhouse.existingSecret`. `-query-files` also holds the runner token, made on the first install and kept the same way in both cases.
- `<fullname>-runner-files`: the runners' copy of the runner token, which only runner pods mount.
- `<fullname>-signing-key`, the private key observability-controller signs agents' span keys with, and the key it encrypts the stored judge keys with, both made once and never replaced. Back it up, but not to the same place as observability-controller's database: a new signing key makes every span key signed before it fail, and whoever holds the encryption key and the database can read the judge keys.

The Job's ServiceAccount may read and update only the five Secrets of files, read `clickhouse.existingSecret`, and create Secrets. It can't read or change the signing and encryption keys: it creates their Secret, and keeps the one there if it already exists. It runs `observability-plane` for `init` and `docker.io/alpine/k8s` for kubectl; for a private registry, set `initJob.image` as well as the other images.

The Secrets do not belong to the release: `helm uninstall` leaves them, the bundled ClickHouse's volume and observability-controller's, so a reinstall keeps the passwords, the keys, the traces and the runs. To start fresh, delete them after the uninstall:

```bash
kubectl -n observability delete secret -l app.kubernetes.io/name=observability-plane,app.kubernetes.io/instance=observability-plane
kubectl -n observability delete pvc -l app.kubernetes.io/name=observability-plane,app.kubernetes.io/instance=observability-plane
```

## Upgrading

`helm upgrade` runs the init Job again, then a new schema Job, `<fullname>-migrate-<revision>`, which applies the schema of the chart's image. A change to `config` restarts the pods that read it. `helm rollback` runs the init Job too, so the Secrets get back the earlier revision's settings.

## A new credential

The credential does not expire. Make a new one when ACP's database is reset, or to replace it: make it as in [Installing](#installing), with `kubectl apply` to update the Secret, and restart observability-controller:

```bash
kubectl -n acp exec deploy/acp -- sh -c 'f=/tmp/credential; acp module credential observability observability-controller --out "$f" >/dev/null && cat "$f"; s=$?; rm -f "$f"; exit $s' > credential
kubectl -n observability create secret generic observability-controller-credential --from-file=credential=credential --dry-run=client -o yaml | kubectl -n observability apply -f -
rm credential
kubectl -n observability rollout restart deployment/observability-plane-controller
```

## Testing

`.github/scripts/test-observability-chart.sh` renders the chart and checks names, Secrets, mounts, settings, the evaluation runner and the values it refuses. `.github/scripts/helm-smoke-observability.sh` installs the product chart with the module on and this chart in another namespace on k3d, and runs `deployments/compose/scripts/smoke-observability.sh --kubernetes`: a span sent through the collector with an agent key, read back through observability-controller. It then upgrades this chart, checks that the schema Job ran again and the Secrets stayed as they were, and smokes again. The Helm smoke workflow runs both on pull requests that touch the charts, with a runner image built from the checkout and the runner on (`ci/runner-values.yaml`): after the install and the upgrade a runner must have asked observability-controller for work.

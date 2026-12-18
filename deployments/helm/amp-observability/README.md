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

This chart runs the observability module's data plane on Kubernetes, on its own: in another namespace or another cluster than Agent Manager. It is the Kubernetes form of [`deployments/compose/observability`](../../compose/observability/docker-compose.yml), which runs the same data plane on a host of its own. [Traces](../../../docs/platform/observability.md) explains what each part does.

It runs:

- the **OTel collector**, which takes agents' spans over OTLP/HTTP, checks their span keys and writes the spans to the trace store;
- **observability-query**, which serves traces to signed-in users, signs agents' span keys and serves their public keys to the collector;
- **ClickHouse**, the trace store: a bundled one for trials, or your own;
- an **init Job**, which writes each part's settings and passwords into a Secret of its own, and a **schema Job**, which applies the trace store's schema.

Agent Manager runs from the product chart ([`deployments/helm/amp`](../amp/README.md)), with its observability module on. The data plane opens the only connection between the two: observability-query connects to Agent Manager's internal server with a workload credential. Agent Manager never calls the data plane.

Every name follows the release: a release `amp-observability` creates `amp-observability-query`, `amp-observability-collector`, `amp-observability-clickhouse` and the Secrets `amp-observability-*`. Another release name, `obs`, gives `obs-amp-observability-*`; `fullnameOverride` replaces the whole prefix.

## Installing

The commands below put Agent Manager's release `amp` in namespace `amp` and the data plane in namespace `observability`, in the same cluster. For another cluster, use the addresses you exposed instead of the Service names.

1. Give Agent Manager's internal server a certificate that names the host observability-query connects to, `amp.amp.svc` here. Without one it serves a certificate it made itself, for `localhost` only. Put the certificate in a `kubernetes.io/tls` Secret in Agent Manager's namespace, for `internalTls.existingSecret` below, and the CA that signed it in a Secret with the key `ca.crt` in the data plane's namespace. [Gateways outside the cluster](../amp/README.md#gateways-outside-the-cluster) in the product chart's README covers the certificate and the bundled gateway's trust in it.

   ```bash
   kubectl -n amp create secret tls amp-int --cert=tls.crt --key=tls.key
   kubectl create namespace observability
   kubectl -n observability create secret generic amp-ca --from-file=ca.crt=ca.crt
   ```

2. Turn the observability module on in Agent Manager, with the addresses agents and browsers will reach the collector and observability-query at ([Exposing the data plane](#exposing-the-data-plane)):

   ```bash
   helm upgrade amp <chart> -n amp --reuse-values \
     --set internalTls.existingSecret=amp-int \
     --set modules.observability.enabled=true \
     --set modules.observability.otlpEndpoint=https://otlp.example.com \
     --set modules.observability.queryUrl=https://traces.example.com
   ```

   `queryUrl` must be https unless its host is `localhost`, since browsers send the user's sign-in token to it. With plain http to another host, Agent Manager does not start.

3. Make observability-query's workload credential once, in the running Agent Manager pod, and put it in a Secret in the data plane's namespace. Agent Manager keeps only its hash. The command writes the credential to a file in the pod (`--out`), since its own output also carries an audit record, and the file is removed once read:

   ```bash
   kubectl -n amp exec deploy/amp -- sh -c 'f=/tmp/credential; amp module credential observability observability-query --out "$f" >/dev/null && cat "$f"; s=$?; rm -f "$f"; exit $s' > credential
   kubectl -n observability create secret generic observability-query-credential --from-file=credential=credential
   rm credential
   ```

   The module must be on for this to work.

4. Install the chart:

   ```bash
   helm install amp-observability oci://ghcr.io/wso2/agent-manager/helm-charts/amp-observability --version <version> \
     -n observability \
     --set agentManager.internalUrl=https://amp.amp.svc:9243 \
     --set agentManager.caSecret=amp-ca \
     --set agentManager.credential.existingSecret=observability-query-credential \
     --set config.query.keys_url=https://amp.example.com/auth/external/jwks.json \
     --set config.query.allowed_origins=https://amp.example.com \
     --wait
   ```

   `<version>` is the Agent Manager release. `query.keys_url` is Agent Manager's public keys at its public host, which check signed-in users' tokens. Use https: whoever answers there decides which tokens are accepted. With both in one cluster, `http://amp.amp.svc:8080/auth/external/jwks.json` also reaches them, without TLS. `query.allowed_origins` is the console's origin, which may read traces from a browser. With your own ClickHouse, leave out `--wait` ([Your own ClickHouse](#your-own-clickhouse)).

5. Check that observability-query connected:

   ```bash
   kubectl -n amp exec deploy/amp -- amp module health observability
   ```

   It shows `ok` once observability-query is connected, and `degraded` while none is.

With Agent Manager in another cluster, `config.query.core_host` stands for both settings above: with `amp.example.com` the keys are at `https://amp.example.com/auth/external/jwks.json` and the console's origin is `https://amp.example.com`. `agentManager.internalUrl` still names the internal server, `https://amp-internal.example.com:443` for example.

## Settings

| Value | Default | Meaning |
|---|---|---|
| `agentManager.internalUrl` | | Agent Manager's internal server as observability-query reaches it, `https://<host>:<port>`. Required. |
| `agentManager.caSecret` | | A Secret (key `ca.crt`) with the CA that signed the internal server's certificate. Empty: the system's CAs. |
| `agentManager.insecureSkipVerify` | `false` | Skip checking the internal server's certificate, only for a trial against the one Agent Manager made itself. Not with `caSecret`. |
| `agentManager.credential.existingSecret` | | The Secret holding observability-query's workload credential. Required. |
| `agentManager.credential.key` | `credential` | Its key. |
| `config` | | The data plane's settings, nested under their sections as in [`observability.yaml`](../../compose/observability.yaml) (`--set config.query.keys_url=...`): `query.keys_url`, `query.allowed_origins`, `query.core_host`, `clickhouse.url`, `clickhouse.database`, `clickhouse.ttl_days` and the identity provider's keys ([Data-plane settings](../../../docs/platform/observability.md#data-plane-settings)). No password goes here. The chart sets the keys only it knows, and refuses them here. |
| `clickhouse.bundled` | `true` | Run the bundled ClickHouse. `false`: your own, at `config`'s `clickhouse.url`. |
| `clickhouse.existingSecret` | | Your own ClickHouse's five passwords ([Your own ClickHouse](#your-own-clickhouse)). |
| `clickhouse.persistence.size`, `.storageClass` | `10Gi` | The bundled ClickHouse's volume. |
| `migrate.timeoutSeconds` | `900` | How long the schema Job tries to reach the store. |
| `query.replicas`, `collector.replicas` | `1` | Copies of each. Every copy of observability-query signs with the same key. More than one observability-query needs `query.database.url`. |
| `query.database.url`, `.user`, `.existingSecret` | | observability-query's own database as your PostgreSQL: `postgres://host[:port]/name?sslmode=verify-full` with no login, its login, and a Secret with that login's password under the key `password`. Unset: SQLite on the volume below. |
| `query.persistence.size`, `.storageClass` | `1Gi` | observability-query's SQLite volume, without `query.database.url`. One copy holds it at a time, so an upgrade stops the old copy before it starts the new one. |
| `query.service`, `collector.service` | `ClusterIP` | The Service's type, port and annotations. `collector.service.gatewayPort` (`4319`) is the collector's port for AI gateways. |
| `query.ingress`, `collector.ingress` | off | An Ingress with `className`, `annotations`, `host` and `tls`. |
| `image` | `amp-observability` | The image of observability-query, the schema Job and the init Job's `init` container. A release pins it to its own published image. |
| `collector.image`, `clickhouse.image`, `initJob.image` | | The collector's, ClickHouse's and kubectl's images. |
| `nodeSelector`, `tolerations`, `affinity`, `podAnnotations` | | For every pod. |

## Trusting Agent Manager

observability-query opens one WebSocket to Agent Manager's internal server, `agentManager.internalUrl`, and checks its certificate:

- A publicly trusted certificate needs nothing more.
- For a private CA, put the CA certificate in a Secret with the key `ca.crt`, in the release namespace, and set `agentManager.caSecret`. The chart adds it to the system's CAs in observability-query (`SSL_CERT_DIR`). observability-query reads the CA when it starts, so after changing the Secret, restart it: `kubectl -n observability rollout restart deployment/amp-observability-query`.
- `agentManager.insecureSkipVerify: true` skips the check. observability-query logs a warning when it starts.

Until it connects, observability-query signs no span key, so agents get none, and `amp module health observability` shows `degraded`.

## Exposing the data plane

Agents send spans to the collector's Service, `<fullname>-collector`, on port 4318. Browsers and amctl read traces from observability-query's Service, `<fullname>-query`, on port 8080. To reach them from outside the cluster, set `collector.ingress` and `query.ingress` (or a Service of type `LoadBalancer`), with TLS, and give their addresses to Agent Manager's module as `otlpEndpoint` and `queryUrl`. [Before exposing the data plane beyond localhost](../../../docs/platform/observability.md#before-exposing-the-data-plane-beyond-localhost) lists what to check.

AI gateways send their spans over OTLP/gRPC to the collector's Service on port 4319 (`collector.service.gatewayPort`), with a gateway key that observability-query signs and keeps in its own database, so every copy serves and cancels the same keys. Give that address, as gateways reach it, to Agent Manager's module as `gatewayOtlpEndpoint`: `http://amp-observability-collector.observability.svc:4319` for gateways in the cluster. For a gateway outside it, use a Service of type `LoadBalancer` or a proxy that passes gRPC, with TLS: each export carries the gateway key ([Gateway spans](../../../docs/platform/observability.md#gateway-spans)).

## Your own ClickHouse

The bundled ClickHouse's logins accept only loopback and private addresses (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`). On a cluster whose pods have other addresses, such as `100.64.0.0/10`, use your own ClickHouse and change the `HOST` list in its setup SQL.

Set `clickhouse.bundled: false` and name your ClickHouse in `config`, with an https URL:

```yaml
clickhouse:
  bundled: false
  existingSecret: clickhouse-logins
config:
  clickhouse:
    url: https://clickhouse.example.com:8443
```

The data plane uses five logins: `amp_migrator` (the schema), `amp_reader`, `amp_cleaner` and `amp_scorer` (observability-query) and `amp_writer` (the collector). Choose their passwords and put them in a Secret in the release namespace:

```bash
kubectl -n observability create secret generic clickhouse-logins \
  --from-literal=migrator-password=<password> --from-literal=reader-password=<password> \
  --from-literal=cleaner-password=<password> --from-literal=scorer-password=<password> \
  --from-literal=writer-password=<password>
```

Install the chart without `--wait`: observability-query starts only once the schema is in place, and the schema Job needs the logins. Then print the setup SQL the init Job wrote (password hashes only), apply it once as your ClickHouse's admin, and wait for the pods. The schema Job tries again until the logins work, for `migrate.timeoutSeconds`; after that, `helm upgrade` runs it again.

```bash
kubectl -n observability get secret amp-observability-store-files -o jsonpath='{.data.setup\.sql}' | base64 -d > observability-setup.sql
clickhouse-client --host clickhouse.example.com --secure --user <admin> --ask-password --multiquery < observability-setup.sql
kubectl -n observability wait --for=condition=available deployment -l app.kubernetes.io/instance=amp-observability --timeout=10m
```

The notes in [Your own ClickHouse](../../../docs/platform/observability.md#your-own-clickhouse) on rerunning the SQL and on the logins' `HOST` apply. To change a password, update the Secret, run `helm upgrade`, apply the SQL again and restart observability-query and the collector.

## The data plane's Secrets

The init Job runs before every install, upgrade and rollback. It runs `amp-observability init` with the settings from `config` and writes, in the release namespace:

- `<fullname>-query-files`, `-migrate-files`, `-collector-files` and `-store-files`: each reader's settings and its own passwords, and the store's user file and setup SQL. Only the pod that reads a Secret mounts it. With the bundled ClickHouse the passwords are made on the first install and kept: the Job reads them back from these Secrets each time. With your own, they come from `clickhouse.existingSecret`. `-query-files` also holds the runner token, made on the first install and kept the same way in both cases.
- `<fullname>-signing-key`, the private key observability-query signs agents' span keys with, and the key it encrypts the stored judge keys with, both made once and never replaced. Back it up, but not to the same place as observability-query's database: a new signing key makes every span key signed before it fail, and whoever holds the encryption key and the database can read the judge keys.

The Job's ServiceAccount may read and update only the four Secrets of files, read `clickhouse.existingSecret`, and create Secrets. It can't read or change the signing and encryption keys: it creates their Secret, and keeps the one there if it already exists. It runs `amp-observability` for `init` and `docker.io/alpine/k8s` for kubectl; for a private registry, set `initJob.image` as well as the other images.

The Secrets do not belong to the release: `helm uninstall` leaves them, the bundled ClickHouse's volume and observability-query's, so a reinstall keeps the passwords, the keys, the traces and the runs. To start fresh, delete them after the uninstall:

```bash
kubectl -n observability delete secret -l app.kubernetes.io/name=amp-observability,app.kubernetes.io/instance=amp-observability
kubectl -n observability delete pvc -l app.kubernetes.io/name=amp-observability,app.kubernetes.io/instance=amp-observability
```

## Upgrading

`helm upgrade` runs the init Job again, then a new schema Job, `<fullname>-migrate-<revision>`, which applies the schema of the chart's image. A change to `config` restarts the pods that read it. `helm rollback` runs the init Job too, so the Secrets get back the earlier revision's settings.

## A new credential

The credential does not expire. Make a new one when Agent Manager's database is reset, or to replace it: make it as in [Installing](#installing), with `kubectl apply` to update the Secret, and restart observability-query:

```bash
kubectl -n amp exec deploy/amp -- sh -c 'f=/tmp/credential; amp module credential observability observability-query --out "$f" >/dev/null && cat "$f"; s=$?; rm -f "$f"; exit $s' > credential
kubectl -n observability create secret generic observability-query-credential --from-file=credential=credential --dry-run=client -o yaml | kubectl -n observability apply -f -
rm credential
kubectl -n observability rollout restart deployment/amp-observability-query
```

## Testing

`.github/scripts/test-observability-chart.sh` renders the chart and checks names, Secrets, mounts, settings and the values it refuses. `.github/scripts/helm-smoke-observability.sh` installs the product chart with the module on and this chart in another namespace on k3d, and runs `deployments/compose/scripts/smoke-observability.sh --kubernetes`: a span sent through the collector with an agent key, read back through observability-query. It then upgrades this chart, checks that the schema Job ran again and the Secrets stayed as they were, and smokes again. The Helm smoke workflow runs both on pull requests that touch the charts.

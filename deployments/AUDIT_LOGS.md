# AMP audit logs: operator notes

Agent Manager keeps an organization-level audit trail from two sources:

- **API gateway traffic records.** One JSON line per request, written to stdout by each gateway's runtime (`gateway-runtime` container, namespace `<org>-<env>`). Each line covers LLM, MCP, A2A, agent-endpoint and telemetry calls: who called, under which credential or delegation, which policy denied it, models and token counts, and MCP methods and tools. No headers or bodies are recorded.
- **Control-plane audit records.** Agent Manager writes these to stdout with `log_type=audit` (`agent-manager-service` container, namespace `wso2-amp`). See [`agent-manager-service/docs/audit-logging.md`](../agent-manager-service/docs/audit-logging.md).

Both are shipped by the OpenChoreo logs module's Fluent Bit into dedicated `amp-audit-YYYY-MM-DD` indices in its OpenSearch. You read them back through `GET /api/v1/orgs/{orgName}/audit/events` or on the console's org-level **Audit Logs** page. No new data store is deployed.

## How it works

```
gateway-runtime stdout ─┐                       ┌─> container-logs-*  (unchanged)
                        ├─> Fluent Bit (DaemonSet)
AMS stdout (audit) ─────┘   amp-fluent-bit       └─> amp-audit-*  ──> AMS audit query API ──> console
```

| Piece | Chart / script | What it does |
|---|---|---|
| `amp-fluent-bit` ConfigMap | `wso2-amp-observability-extension` (`audit.*`) | The logs module's own Fluent Bit configuration, kept verbatim, with additions. Gateway and audit lines are copied to an `audit.*` tag and the original still goes to `container-logs-*`. Grep filters keep only lines from the gateway runtime (container name and `openchoreo.dev/system-component` label) and from Agent Manager (container name and namespace). The Kubernetes metadata is reduced to the namespace, pod and container names (node, pod IP, image, labels and annotations of the platform pods are not stored), the lines are parsed as JSON, stamped with `audit_source` (`gateway` or `control-plane`), and written to `amp-audit-*` through a filesystem buffer with unlimited retries. |
| Setup Job (`*-audit-setup`) | same chart, post-install/post-upgrade hook | Creates the `amp-audit` index template (keyword mappings and `flat_object` for free-form fields), the `amp-audit-retention` ISM policy, and a read-only `amp_audit_reader` role and user. It is idempotent. By default it never fails the release: a missing OpenSearch, admin Secret or reader Secret, or a failed call, is a `WARNING` in its log and exit 0 (`audit.setupJob.failOnError=true` makes it fatal). |
| Gateway traffic logging | `wso2-amp-api-platform-gateway-extension` (`audit.trafficLogging.*`) | Appends `[collector]` (all capture off) and `[traffic_logging]` (stdout, `gateway_id`, `organization`, `environment`, `audit_claims`, `token_fingerprint_key`) to the gateway's `config.toml`. |
| Audit query API | `wso2-agent-manager` (`agentManagerService.config.auditQuery.*`) | `GET /orgs/{orgName}/audit/events`, permission `audit:read`. It is off by default. |
| Console page | `wso2-agent-manager` (`console.config.featureFlags.enableAuditLogs`) | Shows the Audit Logs page. It is off by default. |
| Installer | `quick-start/install.sh` | Every piece above is off by default in its chart. The installer turns them all on (`audit.enabled`, `audit.trafficLogging.enabled`, `auditQuery.enabled`, `enableAuditLogs`) only when log collection is installed. |

### Organization scoping

The organization always comes from the caller's token. It is never taken from the path or the query.

- Control-plane records are matched on `event.ouId`.
- Gateway records are matched on `gateway.organization`, which the gateway extension sets from `agentManager.orgName`.

Some records carry no organization: AMS `system:startup`, and internal-surface calls whose gateway could not be authenticated. These are platform-level records and are not returned to any organization. An authenticated gateway's internal calls (key-sync reads, the traffic-log relay) carry the gateway's organization and appear in its trail. Records of platform-admin routes (those without `{orgName}`, such as the cross-org gateway failure summary) are stamped with the acting admin's own organization from the token, so they appear in the platform-admin organization's trail, to its `audit:read` holders, and not in the trail of the tenant whose data was read.

`AUDIT_GATEWAY_NAMESPACE_FALLBACK=true` makes the API also accept gateway records that have no `gateway.organization` (written by a gateway configured before this feature) when they come from a namespace starting with `<org>-`. The fallback is off by default. A prefix cannot tell org `acme` from org `acme-labs`, so enable it only when no org handle is a hyphenated extension of another.

### Agent attribution

AMS maps the identifiers in each record to an agent, using its own database (cached for 60 seconds per org):

- **LLM proxy calls:** `api.name` or `api.id` gives the agent's model configuration and so the agent.
- **MCP calls:** `auth.subject` or `act.sub` is the agent's AgentID, and `auth.clientId` is its OAuth client. With delegation, `onBehalfOf.subject` is the user and `onBehalfOf.chain` lists the acting agents, outermost first.
- **Telemetry export:** `auth.subject` is the agent name. AMS attributes the record only when that name is unique in the org.
- **Agent endpoints and A2A:** `api.id` is the agent's API artifact. The agent recorded is the one being called.
- **API-key calls:** the actor is reported as `ANONYMOUS`, with `authMethod` and `tokenId` set. If `AUDIT_TOKEN_FINGERPRINT_KEY` is configured, the key fingerprint is joined to the stored key and its agent.

## Configuration

**Observability extension (`audit.*`):**

| Value | Default | Notes |
|---|---|---|
| `audit.enabled` | `false` | Renders the ConfigMap, setup Job, reader Secret and NetworkPolicy. Needs the logs module's OpenSearch. |
| `audit.fluentBit.openSearchHost` / `openSearchPort` / `openSearchVHost` | `gateway-default.openchoreo-observability-plane.svc.cluster.local` / `11443` / `opensearch.observability.openchoreo.localhost` | Must match the logs module's `fluent-bit.openSearch*` values (`deployments/values/observability-logs-opensearch.yaml`). Releases that ship straight to the in-namespace service use `opensearch` / `9200` / `opensearch`. |
| `audit.fluentBit.storageTotalLimitSize` | `2G` | Disk buffer for undelivered audit records, per node. Beyond it, the oldest chunks are dropped. |
| `audit.sources.controlPlane.namespace` | `wso2-amp` | Namespace Agent Manager runs in. |
| `audit.retention.days` | `186` | Must be at least 186 (six calendar months). Lower values are refused. |
| `audit.retention.readOnlyAfter` | `""` | Optional read-only phase. It is off by default because, after a long store outage, Fluent Bit writes its backlog to older daily indices. |
| `audit.reader.create` / `existingSecret` | `true` / `""` | Read-only OpenSearch identity. When `existingSecret` is empty, the chart generates `amp-audit-opensearch-reader` and keeps it across upgrades. |
| `audit.networkPolicy.allowAgentManager` | `true` | Admits the Agent Manager API pods to OpenSearch on port 9200. |
| `audit.setupJob.failOnError` / `waitSeconds` / `activeDeadlineSeconds` / `backoffLimit` | `false` / `120` / `600` / `1` | With `failOnError=false` the setup Job logs a warning and exits 0 when it cannot set the indices up, so the extension (trace observability) installs and upgrades without OpenSearch. Check `kubectl logs job/<release>-audit-setup` after an install. |

**Gateway extension (`audit.trafficLogging.*`):**

- `enabled` (default `false`), `auditClaims` (default `["act"]`) and `maskedHeaders`. Off by default: the records go to stdout, so they also reach `container-logs-*` with that index's retention and readership, and they carry subjects, client IPs and delegation claims. A gateway added later with `deployments/scripts/add-environment.sh` turns it on when the install has audit logs (the shared `amp-audit-token-fingerprint` Secret is in Agent Manager's namespace), and copies that key beside the gateway so its API-key calls are attributed. Set `AUDIT_TRAFFIC_LOGGING=true` or `false` to decide it yourself.
- **Gateway image.** The `gateway_id`, `organization`, `environment`, `audit_claims` and `token_fingerprint_key` keys and the `eventId`/`gateway`/`auth` record blocks come from the audit-fields gateway change, which is not in the stock `2026.09.24` image. On a gateway without it, records carry no `gateway.organization`, so the audit API never returns them (only `AUDIT_GATEWAY_NAMESPACE_FALLBACK` would), while the lines still reach `container-logs-*`. Enable traffic logging only on gateways built with that change.
- `fingerprintKeySecret.name`: when empty, a 48-character key is generated per gateway and kept.

With `enabled=false`, the rendered chart is byte-identical to the previous release. If your own `config_toml` defines `[collector]` or `[traffic_logging]`, the render fails. In that case, remove those tables or disable this setting.

**Agent Manager (`agentManagerService.config.auditQuery.*`, environment variable in brackets):**

| Value | Env var | Default |
|---|---|---|
| `enabled` | `AUDIT_QUERY_ENABLED` | `false` |
| `openSearchUrl` | `AUDIT_OPENSEARCH_URL` | `https://opensearch.openchoreo-observability-plane.svc.cluster.local:9200` |
| `ca.secretName` / `ca.configMapName`, `ca.key` | `AUDIT_OPENSEARCH_CA_FILE` | not set. A PEM CA bundle in this namespace, mounted read-only at `/etc/amp-audit-opensearch-ca/` and trusted alongside the system roots. Verification stays on. |
| `insecureSkipVerify` | `AUDIT_OPENSEARCH_INSECURE_SKIP_VERIFY` | `false`. Development only: the reader credentials are then sent unverified, and AMS logs a warning at startup. The quick-start installer sets it to `true` for the bundled, self-signed OpenSearch. Cannot be combined with `ca`. |
| `indexPattern` | `AUDIT_INDEX_PATTERN` | `amp-audit-*` |
| `timeoutSeconds` | `AUDIT_OPENSEARCH_TIMEOUT_SECONDS` | `15`. The search body carries a server-side `timeout` one second shorter, so OpenSearch stops a search the client gave up on; a timed-out search answers 502. |
| `rateLimitPerMinute` | `AUDIT_QUERY_RATE_LIMIT_PER_MINUTE` | `60` searches per organization per minute (burst of a quarter of that, at least 5); `0` turns it off. Over the limit the API answers 429 with `Retry-After`. |
| `gatewayNamespaceFallback` | `AUDIT_GATEWAY_NAMESPACE_FALLBACK` | `false` |
| `existingSecret` (keys `username`, `password`) | `AUDIT_OPENSEARCH_USERNAME` / `_PASSWORD` | `amp-audit-opensearch-reader` |
| `fingerprintKeySecret.name` / `.key` | `AUDIT_TOKEN_FINGERPRINT_KEY` | not set |

To join API-key calls back to their keys, give every gateway and Agent Manager the same fingerprint key. Set `audit.trafficLogging.fingerprintKeySecret.name` on each gateway release, and `agentManagerService.config.auditQuery.fingerprintKeySecret` on Agent Manager, each pointing at a copy of one Secret. The quick-start installer does this for the default environment: it creates `amp-audit-token-fingerprint` (one random key, kept across re-runs) in `wso2-amp` and in the default gateway's namespace, and points both charts at it. A gateway added later with its own key still records fingerprints, but they are not joined to keys until it uses the same Secret.

## Event time

The API filters and sorts on `@timestamp`. The setup Job installs an `amp-audit-event-time` ingest pipeline, the default pipeline of every `amp-audit-*` index, that sets `@timestamp` to when the event happened (the gateway's `timestamp`, the control plane's `event.occurredAt`) and keeps the Fluent Bit collection time as `collectedAt`. The time range and the order therefore match the time each row shows, also after a store outage or a Fluent Bit backlog. A record whose own time is missing or unparseable keeps the collection time. Records indexed before the pipeline existed keep the collection time as `@timestamp`, normally seconds after the event.

## GitOps and `helm template`

Two Secrets are generated on first install and kept with `lookup`: the observability extension's reader Secret (`amp-audit-opensearch-reader`) and each gateway's traffic-log fingerprint key. `lookup` returns nothing under `helm template`, `--dry-run` and Argo CD, so every sync there would generate new values: the reader password would no longer match Agent Manager's copy (the API answers 502), and fingerprints would stop being comparable over time. GitOps installs must create these Secrets themselves and name them: `audit.reader.existingSecret` on the observability extension, and `audit.trafficLogging.fingerprintKeySecret.name` on each gateway.

## Retention

The `amp-audit-retention` ISM policy deletes each daily index 186 days after creation, or after the configured number of days. The policy attaches to new `amp-audit-*` indices through its ISM template. The setup Job also attaches it to existing indices and moves them to the current policy version. Container logs keep the logs module's own 30-day policy.

## Security considerations

- The audit query API requires `audit:read` and is scoped to the caller's organization. Only the Agent Manager Admin role holds it by default; Developer, AI Lead and Platform Engineer, who hold `observability:log-read` for runtime logs, do not. To let someone else review the trail, create a custom role with `amp:audit:read`. Reading the trail is itself recorded as `audit:read`, because the route is listed in `sensitiveReadPaths`. The record carries the filters used (time range, category, agent, project, environment, outcome, actor, search text up to 256 characters, limit, and whether a cursor was sent) and the number of records returned, plus the HTTP status of the response. Each read is one record, including rejected ones. It never carries the cursor value.
- Each event's `outcome` is `SUCCESS`, `DENIED`, `FAILED` or `STARTED`. `STARTED` marks a control-plane intent record written before a privileged operation; the operation's result is a separate record whose `details.attemptEventId` points back to it. `outcome=SUCCESS` matches only completed successes. An A2A message that answered 200 for a task that ended failed or rejected is `FAILED`; reading such a task later is not.
- AMS reads OpenSearch with a dedicated identity that can only read and search `amp-audit-*`, and verifies the store's TLS certificate (system roots plus `auditQuery.ca`). Skipping verification is a development-only opt-in; with it, anyone who can redirect in-cluster traffic to the OpenSearch service name could capture the reader credentials or serve forged records. Fluent Bit and the setup Job use the logs module's admin credentials, as the module already does.
- Only records from the expected containers are copied into the audit indices: the gateway runtime container with its system-component label, and the Agent Manager container in its namespace. The `audit_source` field is set by Fluent Bit, never taken from the line itself. Anyone who can create pods with those names and labels in the cluster is trusted to the same degree as the platform components.
- Traffic records carry no headers or bodies. Token claims are limited to `auditClaims`. API keys appear only as an HMAC fingerprint (`hmac-sha256:…`) when a fingerprint key is configured, and are omitted otherwise.
- The audit indices are not write-once: anyone with OpenSearch admin access can change or delete them. If you need tamper evidence or separation of duties, forward the records to a store the platform administrators do not control.
- Each event's `raw` is an allow-list of the record's own fields (the gateway line, or the control-plane line with its `event`), `@timestamp`, `audit_source` and `kubernetes.{namespace_name,pod_name,container_name}`. Platform metadata is never returned, including for records indexed before the Fluent Bit filter above was added.
- `actor` and `search` are leading-wildcard substring matches over keyword fields. Without an `agent` or `project` filter they may span at most 31 days, so a single search cannot scan the full 186-day retention of a store every org shares.
- The API returns `502` with a generic message when OpenSearch cannot be queried. Details go only to the service log.

## Existing installations (manual steps)

Run these steps in order. Set the following first:

```bash
OBS_NS=openchoreo-observability-plane
AMP_NS=wso2-amp
SECRET=amp-audit-opensearch-reader
```

Use `--reset-then-reuse-values` when the chart version changes: `--reuse-values` keeps the old values and ignores new chart defaults such as `audit.*` (Helm 3.14+).

1. **Reader Secret in both namespaces, with the same password:**

   ```bash
   PW="$(openssl rand -hex 24)"
   for ns in "$OBS_NS" "$AMP_NS"; do
     printf '%s' "$PW" | kubectl create secret generic "$SECRET" -n "$ns" \
       --from-literal=username=amp_audit_reader --from-file=password=/dev/stdin \
       --dry-run=client -o yaml | kubectl apply -f -
   done
   ```

2. **Observability extension.** This creates the ConfigMap, the index template, the retention policy and the reader user:

   ```bash
   helm upgrade amp-observability-traces oci://ghcr.io/wso2/helm-charts/wso2-amp-observability-extension \
     -n "$OBS_NS" --version <version> --reset-then-reuse-values \
     --set audit.enabled=true \
     --set audit.reader.existingSecret="$SECRET" --set audit.sources.controlPlane.namespace="$AMP_NS"
   # Releases whose Fluent Bit ships to opensearch:9200 directly (no TLS passthrough route):
   #   --set audit.fluentBit.openSearchHost=opensearch --set audit.fluentBit.openSearchPort=9200 \
   #   --set audit.fluentBit.openSearchVHost=opensearch
   kubectl logs -n "$OBS_NS" job/amp-observability-traces-audit-setup
   ```

3. **Switch Fluent Bit to the AMP configuration** (after step 2, so the index template exists before the first audit record arrives):

   ```bash
   helm upgrade observability-logs-opensearch oci://ghcr.io/openchoreo/helm-charts/observability-logs-opensearch \
     -n "$OBS_NS" --version <installed version> --reuse-values \
     --set fluent-bit.existingConfigMap=amp-fluent-bit
   kubectl rollout restart daemonset/fluent-bit -n "$OBS_NS"
   ```

   To roll back, set `fluent-bit.existingConfigMap=fluent-bit` and restart the DaemonSet.

4. **Gateways.** Upgrade each `wso2-amp-api-platform-gateway-extension` release with the new chart version and `--set audit.trafficLogging.enabled=true` (it is off by default; see the gateway image note above). The gateway operator rolls the gateway.

5. **Agent Manager:**

   ```bash
   helm upgrade amp oci://ghcr.io/wso2/helm-charts/wso2-agent-manager -n "$AMP_NS" --version <version> --reset-then-reuse-values \
     --set agentManagerService.config.auditQuery.enabled=true \
     --set agentManagerService.config.auditQuery.ca.secretName=<secret holding the OpenSearch CA as ca.crt> \
     --set console.config.featureFlags.enableAuditLogs=true
   # Local clusters with the bundled, self-signed OpenSearch have no CA to trust.
   # There, and only there, replace the ca line with:
   #   --set agentManagerService.config.auditQuery.insecureSkipVerify=true
   ```

6. **Grant `amp:audit:read` in ThunderID.** The Thunder extension's bootstrap runs on install only. On upgrade, the `wso2-agent-manager` chart's Thunder sync Job (`amp-thunder-sync`, on unless `thunderSync.enabled=false`) adds what is missing: the `audit` resource with its `read` action, `amp:audit:read` on the Agent Manager Admin role, and the scope on the same Agent Manager applications a fresh install's bootstrap gives it. The Job records what it added in the audit trail (`system:thunder-sync`). Nothing else is needed after step 5.

   With the sync Job turned off, run the idempotent script once instead. It adds the resource and action, grants it to the Admin role, and adds it to the allowed scopes of the console, amctl, MCP and `amp-api-client` clients:

   ```bash
   THUNDER_URL=http://thunder.amp.localhost:8080 \
   THUNDER_CLIENT_SECRET=<amp-system-client secret> \
   CLIENT_SECRETS="amp-api-client=<its secret>" \
     deployments/scripts/add-audit-read-permission.sh
   ```

   The script re-sends each client's configuration with PUT, so confidential clients need their secret in `CLIENT_SECRETS`. After it runs, users sign in again to get a token that carries the scope.

### Check that it works

```bash
# Audit indices exist and grow:
kubectl exec -n "$OBS_NS" opensearch-master-0 -c opensearch -- sh -c \
  'curl -sk -u "admin:$OPENSEARCH_INITIAL_ADMIN_PASSWORD" "https://localhost:9200/_cat/indices/amp-audit-*?v"'
# Fluent Bit is not reporting delivery errors:
kubectl logs -n "$OBS_NS" daemonset/fluent-bit | grep -i "amp-audit\|error" | tail
# The API answers (with a token holding amp:audit:read):
curl -H "Authorization: Bearer $TOKEN" "$AMP_API/api/v1/orgs/default/audit/events?limit=5"
```

## Self-hosted gateways

A self-hosted gateway runs outside the cluster, so the log pipeline never reads its container output. Its traffic-log lines reach the audit trail through Agent Manager instead: the gateway's `traffic_logging` `http` sink posts them to `POST /api/internal/v1/gateways/traffic-logs` on the control-plane host it already connects to, authenticated with its gateway token in the `api-key` header, as on every internal route.

Agent Manager accepts lines only from gateways registered as self-hosted (a managed gateway's lines are collected in-cluster), and only lines that are traffic-log records (`"component":"pol"` with a `timestamp` no older than a day and no more than 5 minutes ahead). For each line it:

- decodes it into the traffic-log schema and encodes it again, so only the gateway's own fields, with their types, reach the audit indices. Request and response headers and bodies are never kept;
- replaces the `gateway` block with the authenticated gateway's id and its organization's handle, so a gateway can only add records to its own organization;
- writes it to its own stdout with a relay marker (`relayedBy`, shown in the record's raw view). The observability extension's Fluent Bit accepts relayed lines only from the Agent Manager container's stdout and indexes them as gateway records.

A relayed record is the self-hosted gateway's own account of the request: Agent Manager vouches for which gateway and organization it came from, not for its content.

A batch is at most 2 MiB and 1,000 lines. A line that is malformed, more than 256 KiB long, or more than 16 KB once re-encoded is counted and skipped, and the rest of the batch is kept; a batch with no valid line is refused (400). Each gateway may post about 2 batches a second (bursts of 10), and at most 8 batches are relayed at once; above that the relay answers 429 and the sink retries. With the sink's defaults (`batch_max_events = 100`, batches sent one after another) that is about 200 lines a second per gateway; a busier gateway should raise `batch_max_events` (up to 1,000), or its in-memory queue drops lines. Each gateway's relay calls are recorded in the trail as `gateway:relay-traffic-logs`, at most once per 5 minutes per gateway and status class, so a failure is recorded even after a success.

Add this to the gateway runtime's `config.toml`. With Docker Compose, it is `configs/config.toml` of the distribution, and `APIP_GW_CONTROLLER_CONTROLPLANE_TOKEN` already reaches the runtime from `api-platform.env`. With the Helm chart, put it in `gateway.config_toml`, and give the runtime the token as a file rather than an environment variable: keep it in a Secret, mount it under `/secrets/gateway-runtime/` with `gateway.gatewayRuntime.deployment.extraVolumes` / `extraVolumeMounts`, and read it with `{{ file "/secrets/gateway-runtime/controlplane-token" }}`. The gateway token also authorizes the gateway's key sync, and the runtime runs the policies, so keep it out of the runtime's environment where you can.

```toml
[collector]
request_headers = false
response_headers = false
request_body = false
response_body = false

[traffic_logging]
enabled = true
outputs = ["http"]
masked_headers = ["authorization", "x-api-key", "x-jwt-assertion", "x-amp-api-key"]
environment = "production"   # shown in the trail; the gateway id and organization are set by Agent Manager
audit_claims = ["act"]
# Optional: the same key as Agent Manager's AUDIT_TOKEN_FINGERPRINT_KEY, so API-key
# calls are attributed to their key and agent. Leave it unset otherwise.
# token_fingerprint_key = '{{ env "AMP_TRAFFIC_LOG_FINGERPRINT_KEY" }}'

[traffic_logging.http]
endpoint = "https://<control-plane host>/api/internal/v1/gateways/traffic-logs"
on_queue_full = "drop_new"

[traffic_logging.http.auth]
type = "header"

[traffic_logging.http.auth.header]
name = "api-key"
value = '{{ env "APIP_GW_CONTROLLER_CONTROLPLANE_TOKEN" }}'          # Docker Compose
# value = '{{ file "/secrets/gateway-runtime/controlplane-token" }}' # Helm

# Only when the control plane's certificate is not signed by a public CA (the
# gateway's controller then usually runs with insecure_skip_verify): the CA
# that signed it. The sink verifies the certificate and drops every batch
# otherwise.
# [traffic_logging.http.tls]
# ca_file = "/secrets/gateway-runtime/controlplane-ca.crt"
```

When the gateway's token is rotated (the console's "Reconfigure" revokes the old one), restart the gateway runtime too, or the relay answers 401 and the sink drops its batches.

`<control-plane host>` is the value of `APIP_GW_CONTROLLER_CONTROLPLANE_HOST` (Docker) or `gateway.controller.controlPlane.host` (Helm). The audit fields (`gateway`, `auth`, `decision`, `eventId`) need a gateway image with the audit-fields change; see the gateway image note above.

## Not in this iteration

- A hash chain or signed checkpoints over the trail, an export API, and legal hold.
- Cloud wiring (alerting, dashboards and runbook live in the cloud repository).
- Upgrading the OpenChoreo logs module.
- Egress through the gateway only, so that every agent call is recorded.

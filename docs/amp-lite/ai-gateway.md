# The AI Gateway module

The `ai-gateway` module (`modules/aigateway`) is the largest module in this repository and the reference for most of the contract in [Writing a module](modules.md). This page covers what is particular to it: how far it runs on the contract, its settings, how the gateway that ships with Agent Manager registers itself, and what it imports from gateways.

## Where the gateway stands

The `ai-gateway` module (`modules/aigateway`) runs on the contract alone; its non-test packages import no core package. Where it still differs (its controllers' fixed internal paths, its first activation) is noted below.

What it already does as a module:

- **Permissions:** its 42 permissions are its own (`ai-gateway:<resource>.<action>`, such as `ai-gateway:llm-providers.read` and `ai-gateway:deploy.production`), declared in its manifest and rendered into ThunderID as the `ai-gateway` resource.
- **API:** `Activate` mounts its public API with `rt.Handle` under `/m/ai-gateway`. LLM providers (`/llm-providers`, with their API keys, deployment history, consumers and policies), LLM provider templates (`/llm-provider-templates`), MCP proxies (`/mcp-proxies`), gateways (`/gateways`, with their tokens, health and identity providers; only a self-hosted gateway can be registered, edited or removed, and it goes in the organization's default environment), identity providers (`/identity-providers`) and agents (`/agents/{agentName}/...?project=`) take the organization from the access token, and the resources among them serve documents; the other routes keep `/orgs/{orgName}/...`, which the core resolves the organization from. The API is described by its own document, `modules/aigateway/api/openapi.yaml`, with Go types in `gwspec` and an amctl client in `cli/pkg/clients/aigateway`. The console calls it through `GATEWAY_BASE` in `libs/api-client`.
- **Agent routes use the default environment:** the agent routes carry no environment (the `/environments/{envID}` and `/environments/{envName}` segments were dropped), so keys, the agent card, the A2A proxy, deploy settings and config keys all act on the organization's default environment, and their audit records and events name it. Bringing environments back to these routes would be another breaking path change.
- **Controller API:** the routes its gateway controllers call, and their WebSocket, stay at `/api/internal/v1/...` with the controllers' `api-key` header, mounted with `rt.HandleInternalAt` until the controllers can register as workloads ([#2493](https://github.com/wso2/agent-manager/issues/2493)).
- **Tables:** its 34 tables are `mod_ai_gateway_*`, created by its own migrations, with no foreign keys into core; its finalize hooks clean up after agents, projects and environments ([database-schema.md](database-schema.md#gateway-module-tables)).
- **Credentials:** the upstream credentials it keeps (LLM provider and proxy upstream auth, including the key minted on a provider for a proxy, MCP proxy endpoint auth and A2A proxy auth) are in `rt.Secrets()`, not in its rows; the core's vault seals them. A row's configuration carries the path as its `secretRef`; the value is written and deleted in the row's own transaction with `Secrets().In(tx)`, so a rolled-back create leaves no secret, and responses never carry it. Paths (`gwsecret`) are named after the owning row: `llm-providers/<id>/upstream-auth`, `llm-proxies/<id>/upstream-auth`, `a2a-proxies/<id>/upstream-auth` and `mcp-proxies/<proxy id>/endpoints/<handle hash>/upstream-auth` (an update re-creates a proxy's endpoints, so the endpoint's handle names it). A row's credential goes with the row, including in the agent teardown, the environment finalize hook and an agent artifact's delete. The controller-facing routes read them with the organization of the artifact they serve, since those requests carry no caller organization.
- **Provider placement is declared:** an LLM provider is deployed and undeployed through `spec.gateways` on its create or update. The only deployment routes left are `GET /llm-providers/{providerId}/deployments` (the history) and `POST .../deployments/restore` (a rollback). A create or update raises `ai-gateway.llm_provider.deployed` for each gateway it newly placed the provider on and `ai-gateway.llm_provider.undeployed` for each it took it off, with `modkit.EmitAlso`.
- **Agent bindings:** an agent create or update carries the agent's LLM providers and MCP proxies as `spec.extensions.ai-gateway` (`{modelConfig, mcpConfig, settings}`). The validate hook checks them, and the apply hook stores them as `pending` bindings in the agent's transaction. The `agent.created` event (and, on update, the module's own `ai-gateway.agent.bindings_changed`) then provisions each binding in the background: a retried, idempotent handler creates its LLM or MCP configuration, adopting one an earlier attempt already made, and marks it `ready`, or `failed` with the last error while it keeps retrying. `GET /m/ai-gateway/agents/{agentName}/configurations?project={projName}` returns the settings and each binding's state. Deleting the agent records a teardown in its transaction; the `agent.deleted` handler revokes and undeploys whatever was provisioned, pending bindings included, and retries until it is done. Until then a new agent with the same name is refused with 409.
- **Audit and webhooks:** its routes declare their audit actions (`ai-gateway:<resource>.<verb>`, such as `ai-gateway:api-keys.rotate`) and webhook events (`ai-gateway.<type>`, such as `ai-gateway.llm_provider.created`) with `modkit.Audit`, `AuditCoalesce`, `AuditFailClosed` and `Emits`; the manifest declares them with their detail keys (`gwaudit`). Key, token, trust and A2A-proxy routes are fail-closed, and its handlers name what they acted on with `AuditResource` and `AuditDetail`.

- **Lifecycle:** `Activate` builds the gateway on `rt.DB()`, `rt.Logger()`, `rt.Core()` and its settings the first time it runs on a replica, and reuses that gateway on later activations while the module stays active, so a change to another module keeps its controller connections. Building writes nothing. One worker, `gateway`, first registers the default gateway (idempotent, so it runs on every start), then runs its A2A card reconciler, deployment timeout sweeper and reconcile worker; when the module is disabled or the server stops, it stops them, closes the controllers' WebSockets and its event hub, and the next activation builds a new gateway. A controller that connects before the default gateway is registered is refused and retries. This first activation does more than register, against the rule above: building the gateway's services is not cheap, though it has no side effects.
- **Switching it off:** `amp` installs it by default; `amp module disable ai-gateway` turns it off at runtime on every replica. Its routes (public and the controllers' fixed internal paths) answer 404, its hooks, capabilities, MCP tools, permissions and pages go, its workers stop, and every replica closes its controllers' WebSockets; its data stays. `enable` brings it back, and controllers reconnect and resync. An agent create carrying `extensions.ai-gateway` while it is off is a 400. Known limitation until controllers register as workloads ([#2493](https://github.com/wso2/agent-manager/issues/2493)): a released controller treats the 404 as permanent, exits, and Docker restarts it in a loop while it is off, and the gateway runtime keeps serving its last configuration; after `enable`, its next restart connects and resyncs.
- **No environment attach offer:** the proposal's one-click "attach a gateway" offer on `environment.created` is not built. In Lite an organization has one environment, created on its first request, and a gateway serves exactly one environment; the default gateway is attached to the trial organization's environment, and other organizations (including an identity provider's) add a gateway for theirs. Revisit if Lite gains more environments per organization.
- **Workloads and health:** its manifest declares the `gateway-controller` workload (a trusted service, not required, protocol `amp-gateway/v1`). Released controllers send no heartbeat yet ([#2493](https://github.com/wso2/agent-manager/issues/2493)), so no instance is listed, and the module is never degraded for lack of one. Its `Health` reports each registered gateway's connection from the gateway table (connected, and since when), which the replica holding the gateway's WebSocket keeps current, so every replica and `amp module health ai-gateway` give the same answer; it adds the platform gateway failure summary. "ok, no gateway connected" is a healthy state. Revoking a gateway token publishes `gateway_token.revoked` on that gateway's event stream (the gateway's own event hub, which reaches whichever replica holds its WebSocket, unlike a module event, which one replica claims); that replica closes the socket if it authenticated with the token, and the controller's reconnect is then refused. The event is never sent to the controller.
- **MCP tools:** its 11 tools are registered with `rt.MCPTool` from `Activate` (`gwmcp`), so they leave `/mcp` with the module, and the MCP endpoint's protected-resource metadata lists their scopes only while it is active.
- **Agent identity:** its agent-identity pages and MCP proxy scopes reach the environment's directory through the core's `identity.directory/v1`, not a ThunderID client of their own.
- **Settings:** its settings are module settings, `MODULE_AI_GATEWAY_<KEY>` (or the `config:` block of its `modules:` entry), loaded and checked by `gwconfig`:

  | Keys | What they set |
  |---|---|
  | `DEFAULT_GATEWAY_NAME`, `_DISPLAY_NAME`, `_VHOST`, `_TYPE`, `_ORG_OU_ID`, `_TOKEN`, `_TOKEN_FILE` | The gateway registered when the module activates (Compose sets the bundled one), in the trial organization file sign-in names (`00000000-0000-0000-0000-000000000001`) unless `_ORG_OU_ID` names another. The default does not follow the core's `DEFAULT_ORG_OU_ID`: if you change the trial organization, set `_ORG_OU_ID` to the same id. An empty name registers none. |
  | `A2A_CARD_FETCH_DIAL_ADDR` | The `host:port` platform agent-card fetches dial instead of the card URL's host. |
  | `MANIFEST_CACHE_BACKEND` (`memory` or `redis`), `MANIFEST_CACHE_REDIS_HOST`, `_PORT`, `_PASSWORD`, `_DB`, `_TLS_ENABLED` | Where gateway-reported policy manifests are cached; use `redis` with more than one replica. |
  | `WEBSOCKET_MAX_CONNECTIONS`, `WEBSOCKET_CONNECTION_TIMEOUT`, `WEBSOCKET_RATE_LIMIT_PER_MIN` | Limits on gateway controller connections. |
  | `DEPLOYMENT_TIMEOUT_SECONDS`, `DEPLOYMENT_TIMEOUT_SWEEP_INTERVAL_SECONDS` | When an unacknowledged deploy or undeploy fails. |
  | `RECONCILE_RENDER_INTERVAL_SECONDS`, `_PLACE_INTERVAL_SECONDS`, `_DRIFT_INTERVAL_SECONDS`, `_RENDER_LEASE_SECONDS`, `_RENDER_ATTEMPT_BUDGET` | The reconcile worker. |
  | `FAILURE_THRESHOLD_SECONDS`, `FAILURE_MAX_AGE_SECONDS`, `FAILURE_PERCENTAGE_THRESHOLD` | The platform gateway failure summary. |
  | `AGENT_CORS_ALLOWED_ORIGIN`, `_METHODS`, `_HEADERS`, `AGENT_CORS_ALLOW_CREDENTIALS` | The CORS policy agents' gateway routes get by default. |

  `amp init ai-gateway DIR` reads its own keys from the same place: `CONTROLPLANE_HOST`, `ADMIN_PASSWORD`, `AMP_JWKS_URL`, `THUNDER_ISSUER`, `THUNDER_JWKS_URL`, `HOST`, `LISTENER_PORT` and `FILE_OWNER` for the controller's `config.toml`, and `DEFAULT_GATEWAY_TOKEN` as the registration token it writes (it generates and keeps one when unset). `THUNDER_ISSUER` and `THUNDER_JWKS_URL` are optional but go together: they seed the `ThunderKeyManager` key manager, which trusts the platform identity provider's tokens. Without them the gateway trusts no platform identity provider, so Agent Identity on MCP proxies is unavailable there, as on any self-hosted gateway. Give the server the same two values: it records `ThunderKeyManager` among the default gateway's identity providers when it registers it, because agent OAuth accepts only recorded issuers and a managed gateway refuses identity providers added through the API.

  Identity providers a gateway trusts for agent OAuth live in its `config.toml` (`[[policy_configurations.jwtauth_v1.keymanagers]]`), which the gateway reads at start. The identity provider routes (`/gateways/{gatewayID}/identity-providers`) keep only the module's record of them, which agent OAuth settings are checked against; the console generates the matching `config.toml` entry, which the operator adds to the gateway before restarting it.

Its write routes call `rt.Core().EnsureOrg` before the handler, so an organization's first gateway rows never precede the organization. Its test helpers (`gwtest`) use the core's test database, as module tests may.

## How the default gateway registers itself

A gateway connects to Agent Manager with a registration token: Agent Manager keeps the token's salted hash as the gateway's credential, and the gateway's controller presents the token itself. Registering a gateway by hand means creating it in the console, copying its token and putting the token into the gateway's configuration. For the gateway that runs next to Agent Manager, the module does this on its own: `amp init` creates the token and hands it to both sides, and the module registers the gateway with it when it starts. `DEFAULT_GATEWAY_NAME` turns this on; empty, nothing is registered.

```mermaid
sequenceDiagram
    autonumber
    participant Init as amp init ai-gateway
    participant Vol as Gateway config<br/>(gateway-config volume)
    participant API as amp-api<br/>(ai-gateway module)
    participant DB as Database
    participant Ctl as gateway-controller

    Note over Init,Vol: First run only, later runs keep the token
    Init->>Init: DEFAULT_GATEWAY_TOKEN, or generate one
    Init->>Vol: registration-token
    Init->>Vol: config.toml [controller.controlplane] host + token

    Note over API,DB: Every start, before the module's workers run
    API->>Vol: read the token (DEFAULT_GATEWAY_TOKEN_FILE)
    API->>DB: gateway DEFAULT_GATEWAY_NAME in DEFAULT_GATEWAY_ORG_OU_ID?
    alt not registered
        API->>DB: register it (display name, vhost, type, default environment)
    else registered
        API->>API: keep it (a different vhost only logs a warning)
    end
    API->>DB: store the token's salted hash, unless already stored

    Ctl->>Vol: read config.toml
    Ctl->>API: WebSocket /api/internal/v1/ws/gateways/connect, api-key: token
    API->>DB: find the token by its UUID prefix, compare the hash
    API-->>Ctl: connected as gateway DEFAULT_GATEWAY_NAME
    API-->>Ctl: deployed LLM providers, proxies and policies
```

1. **The token** (`gwinit`). `amp init ai-gateway DIR` uses `DEFAULT_GATEWAY_TOKEN` when it is set, and otherwise generates a token on the first run and keeps it: a UUID, a dash and 43 base64url characters, where the UUID is the prefix the token is looked up by. It writes the token to `DIR/registration-token` and into `DIR/config.toml`, next to the control plane's address (`CONTROLPLANE_HOST`). A token set later replaces the kept one.
2. **The registration** (`gwsvc.DefaultGatewaySeeder`, run by the module before its workers start). It reads the token from `DEFAULT_GATEWAY_TOKEN`, else from `DEFAULT_GATEWAY_TOKEN_FILE`, and resolves the default environment of the organization in `DEFAULT_GATEWAY_ORG_OU_ID` (the trial organization unless set; the module ensures that organization's default environment first). A gateway not yet registered under `DEFAULT_GATEWAY_NAME` is registered as a managed gateway with `DEFAULT_GATEWAY_DISPLAY_NAME`, `DEFAULT_GATEWAY_VHOST` and `DEFAULT_GATEWAY_TYPE`, attached to that environment. It then stores the token's salted hash as an active token of the gateway.
3. **The connection.** The controller opens its WebSocket at `/api/internal/v1/ws/gateways/connect` on the internal port with the token in the `api-key` header. The module finds the stored token by its prefix, checks the hash, and from then on pushes the gateway everything deployed to it. A controller that connects before step 2 is done is refused and retries; a failed step 2 restarts the module's worker with backoff.

Step 2 runs on every start and changes nothing that is already there:

| Found at start | What happens |
|---|---|
| No gateway with that name | Registered, then its token stored |
| The gateway, with another vhost | Kept as registered; a warning names both vhosts |
| The gateway, its token already stored | Nothing |
| The gateway, a new token (another prefix) | The new token is added; the old one stays active |
| A token with this prefix that belongs to another gateway, or another token | Startup fails: configure a new token |
| `DEFAULT_GATEWAY_NAME` set without a vhost and a token or token file | Settings are refused at startup |

**In the Compose stack**, `amp-init` writes the token into the `gateway-config` volume, which `amp-api` mounts read-only and the gateway reads `config.toml` from, and `docker-compose.yml` sets `DEFAULT_GATEWAY_NAME=default`, the vhost from `GATEWAY_HOST` and `GATEWAY_PORT`, and `DEFAULT_GATEWAY_TOKEN_FILE=/amp/gw/registration-token`. Nothing needs setting.

**A gateway you run yourself** registers the same way: set `MODULE_AI_GATEWAY_DEFAULT_GATEWAY_NAME`, a `MODULE_AI_GATEWAY_DEFAULT_GATEWAY_VHOST` agents can reach, and the token (`MODULE_AI_GATEWAY_DEFAULT_GATEWAY_TOKEN` or `_TOKEN_FILE`), and give the gateway controller the same token and Agent Manager's internal address. `amp init ai-gateway DIR` writes a `config.toml` with both. To register gateways in the console instead, leave the name empty.

## Artifacts created on a gateway

A gateway also runs artifacts created on it directly, through its own management API. Gateway 2026.09.24, the version Agent Manager ships, pushes each of them to its control plane when it is created, updated or removed, and all of them again on every connect. The module takes the push at `POST /api/internal/v1/artifacts/import-gateway-artifacts`, with the controller's `api-key` like its other routes, and imports each item into its own tables, recorded as deployed on that gateway. It never renders, places or sends an imported artifact back, and leaves it out of the gateway's startup sync.

| Gateway kind | Imported as |
|---|---|
| `LlmProviderTemplate` | An organization template. The gateway's copy of an Agent Manager built-in (`managedBy: wso2`) is accepted with nothing written; any other template under a built-in's handle is refused. |
| `LlmProvider` | An LLM provider. Its template must exist in Agent Manager, built in or imported earlier in the push. |
| `LlmProxy` | An LLM proxy in the project its metadata names. The project and the provider must exist. |
| `Mcp` | An organization MCP server with one endpoint, deployed to the organization's environment, where every gateway is placed. |

- **Response:** 200 with a result per item (`{total, success, failed, artifacts: {<dpid>: {id, status, error}}}`); the gateway keeps the `id` as its `cp_artifact_id`. Only a missing or bad token (401), a body that cannot be read (400) or one over the limit (413) fail the request, because the gateway retries the whole batch on any other status. A failed item gets its own error; an unexpected one is reported as `import failed` and logged, never with the configuration.
- **Matching:** each item runs in its own transaction, so one bad item never undoes another, and is matched by kind and handle (`metadata.name`) in the gateway's organization. An artifact Agent Manager created is never taken over: a push under its handle fails.
- **Re-pushes:** an unchanged re-push writes nothing, and one older than what is recorded is skipped. The import record (`gateway_imports`) compares an HMAC-SHA256 of the configuration, keyed per organization with a random key in the module's vault (`gateway-imports/config-hash-key`).
- **Credentials:** a pushed upstream key goes into the vault like any provider's; rows, deployment content, logs and audit records carry only its reference.
- **Removal** (`status: undeployed`): a provider or proxy stays and shows as undeployed; an MCP server keeps its definition and loses its deployment; a template is deleted unless a provider still uses it. Gateway 2026.09.24 does not push a template's delete, so a template deleted there stays until you delete it in Agent Manager.

**Who owns what.** The gateway owns an imported artifact's runtime; Agent Manager owns its own fields.

- The API refuses a runtime change with 409: the template, the connection (upstream URL and auth), context, access control, security, rate limits, guardrails and policies, a provider's `spec.gateways` and OpenAPI definition, an MCP server's endpoints, tools, scopes and offered subscription plans, a proxy's deploy and undeploy, restore, a delete while the gateway runs the artifact, and any change to an imported template. The message is `this resource was created on a gateway and its runtime settings can only be changed there (gateway <gateway>)`, which names the gateway by its display name, else its name, else its id once it no longer exists. Change these on the gateway; its next push updates Agent Manager.
- The description, catalog visibility and API keys stay editable, and the gateway's later pushes keep them. A provider update that names the gateways it is already deployed on is a plain update, so the console's edit form can save a description.
- **Forgetting an import.** Delete removes from Agent Manager an import its gateway no longer runs: a provider, proxy or MCP server none of whose deployments is marked deployed (the gateway removed it, or the gateway was deleted), or a template no provider uses. Its rows, stored credentials and import record go in one transaction, and nothing is sent to any gateway; if the gateway still has the artifact, its next push imports it again. The console enables Delete for a discovered provider that lists no gateways, and says the gateway is not changed; its MCP server list has no deployment state, so a discovered MCP server is forgotten through the API.
- **The gateway itself.** Its imports are its own, so they don't stop it being deleted (the 409 for a gateway that still serves a deployment leaves them out), and the placement pass never puts an imported MCP server on another gateway. Deleting the gateway drops their deployments, after which they can be forgotten.
- Provider, template and MCP server documents carry `metadata.origin` (`control_plane` or `gateway`) and, for an import, `metadata.sourceGatewayId` and `metadata.sourceGatewayName`, in lists too; an LLM proxy carries the same fields at the top of its body. The console marks providers and MCP servers created on a gateway "Discovered" and shows their runtime settings read-only.

**Not covered:**

- REST APIs and A2A agents. They hang off core agents, which a module cannot create, so their kinds get a per-item error.
- API keys created on the gateway.
- A removal Agent Manager missed. The gateway does not retry a failed removal push, and reconciling from its complete reconnect push needs a gateway change.
- One artifact from more than one gateway. The first gateway's import stands, and another gateway's push under the same handle fails; only a template with the same configuration is accepted. Once the first gateway is deleted from Agent Manager, the next gateway of the organization that pushes the artifact takes it over.
- Settings Agent Manager doesn't render. Gateway 2026.09.24 providers also carry `globalPolicies`, `operationPolicies` and `upstreamDefinitions`, and MCP proxies `tools`, `resources` and `prompts`; the importers read only the shape Agent Manager renders, so a Discovered artifact's read-only tabs may show less than the gateway runs.

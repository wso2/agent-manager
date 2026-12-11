# The AI Gateway module

The `ai-gateway` module (`modules/aigateway`) is the largest module in this repository and the reference for most of the contract in [Writing a module](modules.md). This page covers what is particular to it: how far it runs on the contract, its settings, and how the gateway that ships with Agent Manager registers itself.

## Where the gateway stands

The `ai-gateway` module (`modules/aigateway`) runs on the contract alone; its non-test packages import no core package. Where it still differs (its controllers' fixed internal paths, the gateway its `Start` builds) is noted below.

What it already does as a module:

- **Permissions:** its 36 permissions are its own (`ai_gateway:<resource>:<action>`, such as `ai_gateway:llm_provider_gateway:read` and `ai_gateway:deploy:production`), declared in its manifest and rendered into ThunderID as the `ai_gateway` resource with one child resource per gateway resource (`amp` → `ai_gateway` → `llm_provider_gateway` → `read`). The LLM providers themselves are the core's (`llm_provider:*`); the gateway's parts of them are `llm_provider_gateway:*`. So are the MCP servers (`mcp_server:*`); the gateway's MCP proxies are `mcp_proxy:*`.
- **API:** `Start` mounts its operations with `rt.Handle` under `/api/v1`, beside the core's; they are in the API spec tagged `x-amp-module: ai-gateway`, and answer `501 module_disabled` while the module is off. LLM providers' gateway settings and placement (`/llm-providers/{providerId}/gateway-config`, with their API keys, deployment history, consumers and policies), LLM provider templates' gateway settings (`/llm-provider-templates/{templateId}/gateway-config`), MCP proxies (`/mcp-proxies`), gateways (`/gateways`, with their tokens, health and identity providers; only a self-hosted gateway can be registered, edited or removed, and it goes in the organization's default environment), identity providers (`/identity-providers`) and agents (`/agents/{agentName}/...?project=`) take the organization from the access token, and the resources among them serve documents; the other routes keep `/orgs/{orgName}/...`, which the core resolves the organization from. Their Go types are generated into `pkg/apiv1` with the core's, amctl calls them through its generated `amsvc` client, and the console through `libs/api-client/src/ai-gateway`.
- **Agent routes use the default environment:** the agent routes carry no environment in their paths, so keys, the agent card, the A2A proxy, deploy settings and config keys all act on the organization's default environment, and their audit records and events name it. Naming another environment on these routes would need a change to their paths.
- **Controller API:** the routes its gateway controllers call, and their WebSocket, stay at `/api/internal/v1/...` with the controllers' `api-key` header, mounted with `rt.HandleInternalAt` until the controllers can register as workloads ([#2493](https://github.com/wso2/agent-manager/issues/2493)).
- **Tables:** its 33 tables are `mod_ai_gateway_*`, created by its own migrations, with no foreign keys into core; its delete hooks clean up after agents, projects, environments, LLM provider templates, LLM providers and MCP servers ([database-schema.md](database-schema.md#gateway-module-tables)).
- **Credentials:** the upstream credentials it keeps (LLM proxy upstream auth, including the key minted on a provider for a proxy, and A2A proxy auth) are in `rt.Secrets()`, not in its rows; the core's vault seals them. A row's configuration carries the path as its `secretRef`; the value is written and deleted in the row's own transaction with `Secrets().In(tx)`, so a rolled-back create leaves no secret, and responses never carry it. Paths (`gwsecret`) are named after the owning row: `llm-proxies/<id>/upstream-auth` and `a2a-proxies/<id>/upstream-auth`. An MCP proxy keeps no credential: its MCP server's is the core's. A row's credential goes with the row, including in the agent teardown, the environment finalize hook and an agent artifact's delete. The controller-facing routes read them with the organization of the artifact they serve, since those requests carry no caller organization.
- **LLM providers are the core's:** the gateway keeps one artifact and one gateway config per provider, keyed by the core provider's id and handle, and reads the provider (template, upstream, models) through `rt.Core()`. A deployment stores the gateway config only; when a gateway pulls it, the module adds the provider's current upstream and reads its credential with `ReadCredential`. So `llm_provider.updated` redeploys the provider on every gateway it is placed on (`reconcile.Core.MarkStale`, a new deployment each), and a restore replays the old gateway config against the current upstream. The provider's delete hooks refuse (409, naming them) while LLM proxies use it, even with the module off, and otherwise delete its gateway rows and record a teardown that the `llm_provider.deleted` handler finishes by dropping it from its gateways.
- **MCP proxies front the core's MCP servers:** an org MCP proxy names its server (`spec.mcpServer`, a core MCP server handle, stored as `mcp_server_id`); its endpoints keep only gateway settings (resilience, policies, security, placement). The upstream, its credential, the tools and the MCP versions are the server's, read through `rt.Core()`: a deployment stores the gateway settings only, and when a gateway pulls it the module adds the server's current URL and versions and its credential, read with `ReadCredential`, as a header the gateway sets. A scope may name only the server's tools. `mcp_server.updated` redeploys every placement of every proxy on the server (a new deployment each). The server's delete hooks refuse (409, naming the proxies) while proxies front it, even with the module off. A project MCP proxy (one exposing a hosted agent's own MCP endpoint) can be read, listed and deleted like an org proxy, unless an agent still uses it or the agent whose endpoint it exposes still exists, but not changed, and nothing in Lite creates one. Its project cannot be deleted while it has one (409 naming what is left). Registering a server and probing it (`fetch-server-info`) are the core's; the gateway has no probe of its own.
- **Provider placement is declared:** an LLM provider is deployed and undeployed through `gateways` on `PUT /llm-providers/{providerId}/gateway-config` (`llm_provider_gateway:update`, plus `deploy` when the list changes). The PUT replaces the whole config: a setting it leaves out returns to its default, except `gateways`, whose absence keeps the placement (and redeploys it with the new settings); an empty list undeploys the provider everywhere. A gateway the save could not deploy to or remove from is listed in the read-only `warnings`, and the settings are saved anyway. The only deployment routes left are `GET /llm-providers/{providerId}/deployments` (the history) and `POST .../deployments/restore` (a rollback). A save raises `ai-gateway.llm_provider.deployed` for each gateway it newly placed the provider on and `ai-gateway.llm_provider.undeployed` for each it took it off, with `modkit.EmitAlso`.
- **Agent gateway configuration:** an agent's LLM providers, MCP proxies and deploy settings are set with the module's own agent operations (`/agents/{agentName}/model-configs`, `/mcp-configs` and `/deploy-settings`), synchronously; the core's agent document carries nothing for the module. `GET /agents/{agentName}/configurations?project={projName}` returns the deploy settings. Deleting the agent records a teardown in its transaction; the `agent.deleted` handler revokes and undeploys whatever the agent's configurations and exposure hold, and retries until it is done.
- **Audit and webhooks:** its routes name their audit actions (`ai_gateway:<resource>:<action>`, such as `ai_gateway:api_key:rotate`) with `modkit.Audit`, `AuditCoalesce` and `AuditFailClosed`, and the manifest declares them with their detail keys (`gwaudit`); its webhook events (`ai-gateway.<type>`, such as `ai-gateway.llm_provider.deployed` and `ai-gateway.mcp_proxy.created`) are declared in the API spec with `x-amp-event` on the operations that raise them. Key, token, trust and A2A-proxy routes are fail-closed, and its handlers name what they acted on with `AuditResource` and `AuditDetail`.

- **Lifecycle:** `Start` runs once at boot, on every replica where the module is on, and builds the gateway on `rt.DB()`, `rt.Logger()`, `rt.Core()` and its settings. Building writes nothing. One worker, `gateway`, first registers the default gateway (idempotent, so it runs on every start), then runs its A2A card reconciler, deployment timeout sweeper and reconcile worker; when the server stops, it stops them and closes the controllers' WebSockets and its event hub. A controller that connects before the default gateway is registered is refused and retries. `Start` does more than register, against the rule in [Writing a module](modules.md#start-and-the-runtime): building the gateway's services is not cheap, though it has no side effects.
- **Switching it off:** `amp` turns it on by default; an install's `modules:` list in `amp.yaml` that leaves it out, or an `AMP_MODULES` that does, turns it off at the next restart. In the Compose stack `AMP_MODULES` in `.env` decides (`ai-gateway` unless set); leave the gateway containers out too, by putting `gateway-config`, `gateway-controller` and `gateway-runtime` in the `gateway` profile with an overlay, as `docker-compose.core.yml` does, or run [amp-core](../../deployments/standalone/README.md#amp-core-no-ai-gateway) (`make up-core`). While it is off its public routes answer `501 module_disabled` and the controllers' fixed internal paths answer 404; its capabilities and MCP tools are absent, its console pages show locked, it runs no workers and accepts no controller WebSockets. Its permissions, audit actions and webhook event types stay registered, its delete hooks still run (so deleting an LLM provider or MCP server it uses is still refused with 409), and its data stays. Turning it back on is another restart, after which controllers reconnect and resync. Known limitation until controllers register as workloads ([#2493](https://github.com/wso2/agent-manager/issues/2493)): a released controller treats the 404 as permanent, exits, and Docker restarts it in a loop while it is off, and the gateway runtime keeps serving its last configuration; once the module is on again, its next restart connects and resyncs.
- **No environment attach offer:** the proposal's one-click "attach a gateway" offer on `environment.created` is not built. In Lite an organization has one environment, created on its first request, and a gateway serves exactly one environment; the default gateway is attached to the trial organization's environment, and other organizations (including an identity provider's) add a gateway for theirs. Revisit if Lite gains more environments per organization.
- **Workloads and health:** its manifest declares the `gateway-controller` workload (a trusted service, not required, protocol `amp-gateway/v1`). Released controllers send no heartbeat yet ([#2493](https://github.com/wso2/agent-manager/issues/2493)), so no instance is listed, and the module is never degraded for lack of one. Its `Health` reports each registered gateway's connection from the gateway table (connected, and since when), which the replica holding the gateway's WebSocket keeps current, so every replica and `amp module health ai-gateway` give the same answer; it adds the platform gateway failure summary. "ok, no gateway connected" is a healthy state. Revoking a gateway token publishes `gateway_token.revoked` on that gateway's event stream (the gateway's own event hub, which reaches whichever replica holds its WebSocket, unlike a module event, which one replica claims); that replica closes the socket if it authenticated with the token, and the controller's reconnect is then refused. The event is never sent to the controller.
- **MCP tools:** its 9 tools are registered with `rt.MCPTool` from `Start` (`gwmcp`), so they are on `/mcp` only while the module is on, and the MCP endpoint's protected-resource metadata lists their scopes only then.
- **Agent identity:** its agent-identity pages and MCP proxy scopes reach the environment's directory through the core's `identity.directory/v1`, not a ThunderID client of their own.
- **Settings:** Agent Manager's side of the gateway is set in `amp.yaml`, under `config:` in the module's `modules:` entry, and loaded and checked by `gwconfig`. `MODULE_AI_GATEWAY_<KEY>` in the server's environment overrides a key; the Compose stack passes `amp-api` none, so set them in `amp.yaml` there. The gateway's own settings are on the gateway containers. The [configuration reference](configuration.md#module-ai-gateway) lists every key.

  In `amp.yaml`:

  | Keys | What they set |
  |---|---|
  | `default_gateway_name`, `_display_name`, `_vhost`, `_type`, `_token`, `_token_file` | The gateway registered when the module starts (the Compose stack's `amp.yaml` sets the bundled one), in the core's default organization (`default.org_ou_id`; the trial organization file sign-in names, `00000000-0000-0000-0000-000000000001`, unless set), which the module reads through `rt.Core().DefaultOrgID`. An empty name registers none. |
  | `a2a_card_fetch_dial_addr` | The `host:port` platform agent-card fetches dial instead of the card URL's host. |
  | `manifest_cache_backend`, `manifest_cache_redis_host`, `_port`, `_password`, `_db`, `_tls_enabled` | Where gateway-reported policy manifests are cached: `memory` by default, one cache per replica; `redis` is required with more than one replica. |
  | `websocket_max_connections`, `websocket_connection_timeout`, `websocket_rate_limit_per_min` | Limits on gateway controller connections. |
  | `deployment_timeout_seconds`, `deployment_timeout_sweep_interval_seconds` | When an unacknowledged deploy or undeploy fails. |
  | `reconcile_render_interval_seconds`, `_place_interval_seconds`, `_drift_interval_seconds`, `_render_lease_seconds`, `_render_attempt_budget` | The reconcile worker. |
  | `failure_threshold_seconds`, `failure_max_age_seconds`, `failure_percentage_threshold` | The platform gateway failure summary. |
  | `agent_cors_allowed_origin`, `_methods`, `_headers`, `agent_cors_allow_credentials` | The CORS policy agents' gateway routes get by default. |

  On the gateway containers, in the Compose stack the `gateway-config` service's environment, which `deployments/standalone/gateway/render.sh` renders into the controller's and runtime's `config.toml` from `gateway/config.toml.tmpl`:

  | Variable | What it sets |
  |---|---|
  | `GATEWAY_CONTROLPLANE_HOST` | Agent Manager's internal server as the controller dials it (`amp-api:9243`, `internal.server_port`). Required. |
  | `GATEWAY_AMP_JWKS_URL` | Agent Manager's public key set, which the gateway checks the tokens Agent Manager issues against. Required. |
  | `GATEWAY_HOST`, `GATEWAY_LISTENER_PORT` | The host agents reach the gateway at, which its listener certificate and MCP authorization name, and the runtime's port (`19080`). The host is required. |
  | `GATEWAY_THUNDER_ISSUER`, `GATEWAY_THUNDER_JWKS_URL` | The platform ThunderID, trusted for agent identities as the `ThunderKeyManager` key manager. Optional, but set together; Compose sets the issuer from `THUNDER_PUBLIC_URL`, ThunderID's own public URL, which `amp-api` also takes as `thunder.base_url`, so the three cannot drift. Without them the gateway trusts no platform identity provider, so Agent Identity on MCP proxies is unavailable there, as on any self-hosted gateway. |
  | `GATEWAY_ADMIN_PASSWORD` | The gateway's admin password; generated on the first run and kept when unset. |
  | `GATEWAY_FILE_OWNER` | The `uid:gid` every file is given (`10001:10001`, the gateway's user). |

  `gateway-config` also generates the gateway's encryption key and listener certificate on the first run and keeps them. Agent Manager hands the gateway one thing, its registration token: `amp init ai-gateway DIR` writes it to `DIR/registration-token`, from `default_gateway_token`, or generated on the first run and kept when unset, and `gateway-config` renders it into `config.toml`. The server reads none of the gateway's settings: it records `ThunderKeyManager` among the default gateway's identity providers from the core's platform ThunderID, where agent identities live (`rt.Core().IdentityProvider`: `thunder.base_url` as the issuer, and its key set as the API dials it, `thunder.resolve_to_host` or else the base URL, with `/oauth2/jwks`), because agent OAuth accepts only recorded issuers and a managed gateway refuses identity providers added through the API. It does so whichever provider operators sign in through, and records none only when no ThunderID is configured.

  Identity providers a gateway trusts for agent OAuth live in its `config.toml` (`[[policy_configurations.jwtauth_v1.keymanagers]]`), which the gateway reads at start. The identity provider routes (`/gateways/{gatewayID}/identity-providers`) keep only the module's record of them, which agent OAuth settings are checked against; the console generates the matching `config.toml` entry, which the operator adds to the gateway before restarting it.

Its write routes call `rt.Core().EnsureOrg` before the handler, so an organization's first gateway rows never precede the organization. Its test helpers (`gwtest`) use the core's test database, as module tests may.

## How the default gateway registers itself

A gateway connects to Agent Manager with a registration token: Agent Manager keeps the token's salted hash as the gateway's credential, and the gateway's controller presents the token itself. Registering a gateway by hand means creating it in the console, copying its token and putting the token into the gateway's configuration. For the gateway that runs next to Agent Manager, the module does this on its own: `amp init` creates the token and hands it to both sides, and the module registers the gateway with it when it starts. `default_gateway_name` turns this on; empty, nothing is registered.

```mermaid
sequenceDiagram
    autonumber
    participant Init as amp init ai-gateway
    participant Cfg as gateway-config<br/>(gateway/render.sh)
    participant Vol as Gateway config<br/>(gateway-config volume)
    participant API as amp-api<br/>(ai-gateway module)
    participant DB as Database
    participant Ctl as gateway-controller

    Note over Init,Vol: First run only, later runs keep the token
    Init->>Init: default_gateway_token, or generate one
    Init->>Vol: registration-token
    Cfg->>Vol: read registration-token
    Cfg->>Vol: config.toml [controller.controlplane] host + token

    Note over API,DB: Every start, before the module's workers run
    API->>Vol: read the token (default_gateway_token)
    API->>DB: gateway default_gateway_name in the core's default organization?
    alt not registered
        API->>DB: register it (display name, vhost, type, default environment)
    else registered
        API->>API: keep it (a different vhost only logs a warning)
    end
    API->>DB: store the token's salted hash, unless already stored

    Ctl->>Vol: read config.toml
    Ctl->>API: WebSocket /api/internal/v1/ws/gateways/connect, api-key: token
    API->>DB: find the token by its UUID prefix, compare the hash
    API-->>Ctl: connected as gateway default_gateway_name
    API-->>Ctl: deployed LLM providers, proxies and policies
```

1. **The token** (`gwinit`). `amp init ai-gateway DIR` uses `default_gateway_token` when it is set, and otherwise generates a token on the first run and keeps it: a UUID, a dash and 43 base64url characters, where the UUID is the prefix the token is looked up by. It writes the token to `DIR/registration-token`. A token set later replaces the kept one. The deployment puts the token into the gateway's `config.toml`, next to the control plane's address (in the Compose stack, `gateway-config` from `GATEWAY_CONTROLPLANE_HOST`).
2. **The registration** (`gwsvc.DefaultGatewaySeeder`, run by the module before its workers start). It reads the token from `default_gateway_token`, else from the file `default_gateway_token_file` names, and resolves the default environment of the core's default organization (`default.org_ou_id`, the trial organization unless set; the module ensures that organization's default environment first). A gateway not yet registered under `default_gateway_name` is registered as a managed gateway with `default_gateway_display_name`, `default_gateway_vhost` and `default_gateway_type`, attached to that environment. It then stores the token's salted hash as an active token of the gateway.
3. **The connection.** The controller opens its WebSocket at `/api/internal/v1/ws/gateways/connect` on the internal port with the token in the `api-key` header. The module finds the stored token by its prefix, checks the hash, and from then on pushes the gateway everything deployed to it. A controller that connects before step 2 is done is refused and retries; a failed step 2 restarts the module's worker with backoff.

Step 2 runs on every start and changes nothing that is already there:

| Found at start | What happens |
|---|---|
| No gateway with that name | Registered, then its token stored |
| The gateway, with another vhost | Kept as registered; a warning names both vhosts |
| The gateway, its token already stored | Nothing |
| The gateway, a new token (another prefix) | The new token is added; the old one stays active |
| A token with this prefix that belongs to another gateway, or another token | Startup fails: configure a new token |
| `default_gateway_name` set without a vhost and a token or token file | Settings are refused at startup |

**In the Compose stack**, `amp-init` writes the token into the `gateway-config` volume, which `amp-api` mounts read-only, `gateway-config` renders it into `config.toml` there, which the gateway reads, and the module's entry in `amp.yaml` sets `default_gateway_name: default`, the vhost from `GATEWAY_HOST` and `GATEWAY_PORT` in `.env` (passed as `STACK_GATEWAY_VHOST`), and `default_gateway_token: ${file:/amp/gw/registration-token:-}`, empty on the first `amp-init` run, before the file exists. Nothing needs setting.

**A gateway you run yourself** registers the same way: set `default_gateway_name`, a `default_gateway_vhost` agents can reach, and the token (`default_gateway_token` or `default_gateway_token_file`) in the module's `amp.yaml` entry, and give the gateway controller the same token and Agent Manager's internal address in its `config.toml`; `deployments/standalone/gateway/config.toml.tmpl` is a starting point. To register gateways in the console instead, leave the name empty.

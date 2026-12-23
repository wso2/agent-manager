# The AI Gateway module

The `ai-gateway` module (`modules/aigateway`) is the largest module in this repository and the reference for most of the contract in [Writing a module](modules.md). This page covers what is particular to it: how far it runs on the contract, its settings, and how the gateway that ships with ACP registers itself.

## Where the gateway stands

The `ai-gateway` module (`modules/aigateway`) runs on the contract alone; its non-test packages import no core package. Where it still differs (its controllers' fixed internal paths, the gateway its `Start` builds) is noted below.

What it already does as a module:

- **Permissions:** its 40 permissions are its own (`ai_gateway:<resource>:<action>`, such as `ai_gateway:llm_provider_gateway:read` and `ai_gateway:deploy:production`), declared in its manifest and rendered into ThunderID as the `ai_gateway` resource with one child resource per gateway resource (`acp` → `ai_gateway` → `llm_provider_gateway` → `read`). The LLM providers themselves are the core's (`llm_provider:*`); the gateway's parts of them are `llm_provider_gateway:*`. So are the MCP servers (`mcp_server:*`); the gateway's MCP proxies are `mcp_proxy:*`.
- **API:** `Start` mounts its operations with `rt.Handle` under `/api/v2`, beside the core's; they are in the API spec tagged `x-acp-module: ai-gateway`, and answer `501 module_disabled` while the module is off. LLM providers' gateway settings and placement (`/llm-providers/{providerId}/gateway-config`, with their API keys, deployment history, consumers and policies), LLM provider templates' gateway settings (`/llm-provider-templates/{templateId}/gateway-config`), MCP proxies (`/mcp-proxies`), gateways (`/gateways`, with their tokens and health; only a self-hosted gateway can be registered, edited or removed, and it goes in the organization's default environment) and agents (`/agents/{agentName}/...?project=`) take the organization from the access token, and the resources among them serve documents; the other routes keep `/orgs/{orgName}/...`, which the core resolves the organization from. Their Go types are generated into `pkg/apiv1` with the core's, amctl calls them through its generated `amsvc` client, and the console through `libs/api-client/src/ai-gateway`.
- **Agent routes use the default environment:** the agent routes carry no environment in their paths, so keys, the agent card, the A2A proxy, deploy settings and config keys all act on the organization's default environment, and their audit records and events name it. Naming another environment on these routes would need a change to their paths.
- **Controller API:** the routes its gateway controllers call, and their WebSocket, stay at `/api/internal/v1/...` with the controllers' `api-key` header, mounted with `rt.HandleInternalAt` until the controllers can register as workloads ([#2493](https://github.com/wso2/agent-manager/issues/2493)). Among them, a controller posts its model price file to `POST /api/internal/v1/gateways/{gatewayId}/pricing` after it connects (the gateway must be the token's own); the control plane keeps them, read-only, in `mod_ai_gateway_model_prices`, and serves them at `GET /api/v2/pricing`: models not stored yet are added and a changed price replaces the stored one, so the last push wins.
- **Tables:** its 40 tables are `mod_ai_gateway_*`, created by its own migrations, with no foreign keys into core; its delete hooks clean up after agents, projects, environments, LLM provider templates, LLM providers and MCP servers ([database-schema.md](database-schema.md#gateway-module-tables)).
- **Credentials:** the upstream credentials it keeps (LLM proxy upstream auth, including the key minted on a provider for a proxy, and A2A proxy auth) are in `rt.Secrets()`, not in its rows; the core's vault seals them. A row's configuration carries the path as its `secretRef`; the value is written and deleted in the row's own transaction with `Secrets().In(tx)`, so a rolled-back create leaves no secret, and responses never carry it. Paths (`gwsecret`) are named after the owning row: `llm-proxies/<id>/upstream-auth` and `a2a-proxies/<id>/upstream-auth`. An MCP proxy keeps no credential: its MCP server's is the core's. A row's credential goes with the row, including in the agent teardown, the environment finalize hook and an agent artifact's delete. The controller-facing routes read them with the organization of the artifact they serve, since those requests carry no caller organization.
- **LLM providers are the core's:** the gateway keeps one artifact and one gateway config per provider, keyed by the core provider's id and handle, and reads the provider (template, upstream, models) through `rt.Core()`. A deployment stores the gateway config only; when a gateway pulls it, the module adds the provider's current upstream and reads its credential with `ReadCredential`. So `llm_provider.updated` redeploys the provider on every gateway it is placed on (`reconcile.Core.MarkStale`, a new deployment each), and a restore replays the old gateway config against the current upstream. The provider's delete hooks refuse (409, naming them) while LLM proxies use it, even with the module off, and otherwise delete its gateway rows and record a teardown that the `llm_provider.deleted` handler finishes by dropping it from its gateways.
- **MCP proxies front the core's MCP servers:** an org MCP proxy names its server (`spec.mcpServer`, a core MCP server handle, stored as `mcp_server_id`); its endpoints keep only gateway settings (resilience, policies, security, placement). The upstream, its credential, the tools and the MCP versions are the server's, read through `rt.Core()`: a deployment stores the gateway settings only, and when a gateway pulls it the module adds the server's current URL and versions and its credential, read with `ReadCredential`, as a header the gateway sets. A scope may name only the server's tools. `mcp_server.updated` redeploys every placement of every proxy on the server (a new deployment each). The server's delete hooks refuse (409, naming the proxies) while proxies front it, even with the module off. A project MCP proxy (one exposing a hosted agent's own MCP endpoint) can be read, listed and deleted like an org proxy, unless an agent still uses it or the agent whose endpoint it exposes still exists, but not changed, and nothing in ACP creates one. Its project cannot be deleted while it has one (409 naming what is left). Registering a server and probing it (`fetch-server-info`) are the core's; the gateway has no probe of its own.
- **Provider placement is declared:** an LLM provider is deployed and undeployed through `gateways` on `PUT /llm-providers/{providerId}/gateway-config` (`llm_provider_gateway:update`, plus `deploy` when the list changes). The PUT replaces the whole config: a setting it leaves out returns to its default, except `gateways`, whose absence keeps the placement (and redeploys it with the new settings); an empty list undeploys the provider everywhere. A gateway the save could not deploy to or remove from is listed in the read-only `warnings`, and the settings are saved anyway. The only deployment routes left are `GET /llm-providers/{providerId}/deployments` (the history) and `POST .../deployments/restore` (a rollback). A save raises `ai-gateway.llm_provider.deployed` for each gateway it newly placed the provider on and `ai-gateway.llm_provider.undeployed` for each it took it off, with `modkit.EmitAlso`.
- **Agent gateway configuration:** an agent's LLM providers, MCP proxies and deploy settings are set with the module's own agent operations (`/agents/{agentName}/model-configs`, `/mcp-configs` and `/deploy-settings`), synchronously; the core's agent document carries nothing for the module. `GET /agents/{agentName}/configurations?project={projName}` returns the deploy settings. Deleting the agent records a teardown in its transaction; the `agent.deleted` handler revokes and undeploys whatever the agent's configurations and exposure hold, and retries until it is done.
- **Audit and webhooks:** its routes name their audit actions (`ai_gateway:<resource>:<action>`, such as `ai_gateway:api_key:rotate`) with `modkit.Audit`, `AuditCoalesce` and `AuditFailClosed`, and the manifest declares them with their detail keys (`gwaudit`); its webhook events (`ai-gateway.<type>`, such as `ai-gateway.llm_provider.deployed` and `ai-gateway.mcp_proxy.created`) are declared in the API spec with `x-acp-event` on the operations that raise them. Key, token, trust and A2A-proxy routes are fail-closed, and its handlers name what they acted on with `AuditResource` and `AuditDetail`.

- **Lifecycle:** `Start` runs once at boot, on every replica where the module is on, and builds the gateway on `rt.DB()`, `rt.Logger()`, `rt.Core()` and its settings. Building writes nothing. One worker, `gateway`, first registers the default gateway (idempotent, so it runs on every start), then runs its A2A card reconciler, deployment timeout sweeper and reconcile worker; when the server stops, it stops them and closes the controllers' WebSockets and its event hub. A controller that connects before the default gateway is registered is refused and retries. `Start` does more than register, against the rule in [Writing a module](modules.md#start-and-the-runtime): building the gateway's services is not cheap, though it has no side effects.
- **Switching it off:** `acp` turns it on by default; an install's `modules:` list in `config.yaml` that leaves it out, or an `ACP_MODULES` that does, turns it off at the next restart. In the Compose stack it is always on, unless `ACP_MODULES` in `.env` replaces the list; then leave the gateway containers out too, with `BUNDLED_GATEWAY=0`, or run [acp-core](../../deployments/compose/README.md#acp-core-no-ai-gateway) (`make up-core`). While it is off its public routes answer `501 module_disabled` and the controllers' fixed internal paths answer 404; its capabilities and MCP tools are absent, its console pages show locked, it runs no workers and accepts no controller WebSockets. Its permissions, audit actions and webhook event types stay registered, its delete hooks still run (so deleting an LLM provider or MCP server it uses is still refused with 409), and its data stays. Turning it back on is another restart, after which controllers reconnect and resync. Known limitation until controllers register as workloads ([#2493](https://github.com/wso2/agent-manager/issues/2493)): a released controller treats the 404 as permanent, exits, and Docker restarts it in a loop while it is off, and the gateway runtime keeps serving its last configuration; once the module is on again, its next restart connects and resyncs.
- **No environment attach offer:** the proposal's one-click "attach a gateway" offer on `environment.created` is not built. In ACP an organization has one environment, created on its first request, and a gateway serves exactly one environment; the default gateway is attached to the trial organization's environment, and other organizations (including an identity provider's) add a gateway for theirs. Revisit if ACP gains more environments per organization.
- **Workloads and health:** its manifest declares the `gateway-controller` workload (a trusted service, not required, protocol `acp-gateway/v1`). Released controllers send no heartbeat yet ([#2493](https://github.com/wso2/agent-manager/issues/2493)), so no instance is listed, and the module is never degraded for lack of one. Its `Health` reports each registered gateway's connection from the gateway table (connected, and since when), which the replica holding the gateway's WebSocket keeps current, so every replica and `acp module health ai-gateway` give the same answer; it adds the platform gateway failure summary. "ok, no gateway connected" is a healthy state. Revoking a gateway token publishes `gateway_token.revoked` on that gateway's event stream (the gateway's own event hub, which reaches whichever replica holds its WebSocket, unlike a module event, which one replica claims); that replica closes the socket if it authenticated with the token, and the controller's reconnect is then refused. The event is never sent to the controller.
- **MCP tools:** its 9 tools are registered with `rt.MCPTool` from `Start` (`gwmcp`), so they are on `/mcp` only while the module is on, and the MCP endpoint's protected-resource metadata lists their scopes only then.
- **Agent identity:** its agent-identity pages and MCP proxy scopes reach the environment's directory through the core's `identity.directory/v1`, not a ThunderID client of their own.
- **Settings:** ACP's side of the gateway is set in `config.yaml`, under `config:` in the module's `modules:` entry, and loaded and checked by `gwconfig`. `MODULE_AI_GATEWAY_<KEY>` in the server's environment overrides a key; the Compose stack passes `acp` none, so set them in `config.yaml` there. The gateway's own settings are on the gateway containers. The [configuration reference](configuration.md#module-ai-gateway) lists every key.

  In `config.yaml`:

  | Keys | What they set |
  |---|---|
  | `default_gateway_name`, `_display_name`, `_vhost`, `_type`, `_token`, `_token_file` | The gateway registered when the module starts (the Compose stack's `config.yaml` sets the bundled one), in the core's default organization (`default.org_ou_id`; the trial organization file sign-in names, `00000000-0000-0000-0000-000000000001`, unless set), which the module reads through `rt.Core().DefaultOrgID`. An empty name registers none. |
  | `default_gateway_key_file` | Where the registered gateway's own gateway key is written ([Gateway keys](#gateway-keys)). Empty writes none; a missing folder is skipped with a warning. |
  | `cost_management_enabled` (default `true`) | Whether cost management is on: budgets, AI costs and the price catalog. Off, the console hides the **Cost** pages, `/budgets`, `/costs` and `/pricing` answer 404 and gateways' usage and cost reports are ignored. Gateways keep enforcing the budgets they already have from the control plane; those can be changed or deleted only when it is on again. |
  | `a2a_card_fetch_dial_addr` | The `host:port` platform agent-card fetches dial instead of the card URL's host. |
  | `a2a_allow_private_card_urls` (default `false`) | Lets an external agent's A2A card URL resolve to a private or loopback address, for an agent on an internal network or this host; link-local (cloud metadata), unspecified, multicast and broadcast addresses stay refused. Off, a card URL must reach a public address. |
  | `manifest_cache_backend`, `manifest_cache_redis_host`, `_port`, `_password`, `_db`, `_tls_enabled` | Where gateway-reported policy manifests are cached: `memory` by default, one cache per replica; `redis` is required with more than one replica. |
  | `websocket_max_connections`, `websocket_connection_timeout`, `websocket_rate_limit_per_min` | Limits on gateway controller connections. |
  | `deployment_timeout_seconds`, `deployment_timeout_sweep_interval_seconds` | When an unacknowledged deploy or undeploy fails. |
  | `reconcile_render_interval_seconds`, `_place_interval_seconds`, `_drift_interval_seconds`, `_render_lease_seconds`, `_render_attempt_budget` | The reconcile worker. |
  | `failure_threshold_seconds`, `failure_max_age_seconds`, `failure_percentage_threshold` | The platform gateway failure summary. |
  | `agent_cors_allowed_origin`, `_methods`, `_headers`, `agent_cors_allow_credentials` | The CORS policy agents' gateway routes get by default. |
  | `budget_usage_flush_seconds` | How often gateways' budget usage and AI cost totals are written to the database (default 5). |

  On the gateway containers, in the Compose stack the `gateway-config` service's environment, which `deployments/compose/gateway/render.sh` renders into the controller's and runtime's `config.toml` from `gateway/config.toml.tmpl`:

  | Variable | What it sets |
  |---|---|
  | `GATEWAY_CONTROLPLANE_URL` | ACP's internal server, `https://<host>:<port>` (`https://acp:9243`, `internal.server_port`). Required. |
  | `GATEWAY_CONTROLPLANE_INSECURE` | `true` skips verifying ACP's certificates (its internal server's and its key set's); `false` by default. The bundled gateway sets it, since the internal server's own certificate is self-signed for `localhost` unless `ACP_INTERNAL_TLS_DIR` gives one. |
  | `GATEWAY_TOKEN` | The registration token; unset, the one `acp init` wrote (below). The standalone gateway (`gateway-standalone/`) sets it. |
  | `GATEWAY_AMP_JWKS_URL` | ACP's public key set, which the gateway checks the tokens ACP issues against. Required. |
  | `GATEWAY_HOST`, `GATEWAY_LISTENER_PORT` | The host agents reach the gateway at, which its listener certificate and MCP authorization name, and the runtime's port (`19080`). The host is required. |
  | `GATEWAY_THUNDER_ISSUER`, `GATEWAY_THUNDER_JWKS_URL` | The platform ThunderID, trusted for agent identities as the `ThunderKeyManager` key manager. Optional, but set together; Compose sets them only with the ThunderID overlay (`.github/compose/thunder.yml`), the issuer from `THUNDER_PUBLIC_URL`, ThunderID's own public URL, which `acp` also takes as `thunder.base_url`, so the three cannot drift. Without them the gateway trusts no platform identity provider, so Agent Identity on MCP proxies is unavailable there, as on any self-hosted gateway. |
  | `GATEWAY_ADMIN_PASSWORD` | The gateway's admin password; generated on the first run and kept when unset. |
  | `GATEWAY_FILE_OWNER` | The `uid:gid` every file is given (`10001:10001`, the gateway's user). |

  `gateway-config` also generates the gateway's encryption key and listener certificate on the first run and keeps them. ACP hands the bundled gateway one thing, its registration token: `acp init ai-gateway DIR` writes it to `DIR/registration-token`, from `default_gateway_token`, or generated on the first run and kept when unset, and `gateway-config` renders it into `config.toml`. The server reads none of the gateway's settings.

  Identity providers a gateway trusts for agent OAuth live in its `config.toml` (`[[policy_configurations.jwtauth_v1.keymanagers]]`), which the gateway reads at start. An agent's OAuth settings name the issuers it accepts, those of the organization's identity providers; the gateway trusts each through the key manager with that issuer.

Its write routes call `rt.Core().EnsureOrg` before the handler, so an organization's first gateway rows never precede the organization. Its test helpers (`gwtest`) use the core's test database, as module tests may.

## Artifacts created on a gateway

An artifact created directly on an AI Gateway, through its management API, can be imported into ACP, so it shows in the console. The gateway pushes what it created to `POST /api/internal/v1/artifacts/import-gateway-artifacts`, an internal route authenticated with the gateway's `api-key` header. The body is multipart: the file field `artifacts` is a zip holding `artifacts.json`, an array of items. The gateway pushes its artifacts when it connects (one batch), again on each deploy, and when an artifact is undeployed. A missing or invalid key returns 401, an unreadable form or archive 400 (a field of the wrong type in any item makes the archive unreadable, as it means the gateway and ACP disagree on the format) and an oversized body 413; anything else returns 200 with a result per item, keyed by `dpid`, so one bad item does not fail the push.

- **Kinds:** LLM provider templates, LLM providers, LLM proxies, MCP servers (the gateway's `Mcp`), model endpoints, Models and Budgets. Any other kind fails its item with `kind "<kind>" is not supported by ACP`, for now. A provider's upstream is the flat `spec.upstream` (a `url` or a `ref` to `upstreamDefinitions`, plus its auth), not a main and sandbox pair.
- **Budgets:** a gateway's `Budget` is stored as one budget row of the organization, with origin `gateway_api`, and shows under Cost > Budgets with the gateway badge. A budget is not a core row and not an artifact, so it is never deployed, and ACP never sends it to a gateway.
  - Budgets of the same name on several gateways are one budget, provided they count the same traffic (same budget key, period, split and filters). A copy that differs fails that gateway's item with the field that differs. For status, amount, action, block point, exemptions and labels, the newest change among the gateways that still hold the budget wins, and one copy is kept. When the gateway with the newest change deletes its copy, the budget keeps that change until a holder pushes a change or the holder of the newest remaining copy reconnects.
  - Only the display name, description and warnings (percentages and channels) are editable in ACP. A change to the status, amount, action, block point, exemptions or labels is refused with 403 `ARTIFACT_READ_ONLY`, naming the field; the key, period, split and filters can't change on any budget (400). A later push never overwrites the display name, description and warnings.
  - A removal marks that gateway's copy removed. While any gateway holds the budget, deleting it is refused with 409 naming the gateways. Once none holds it, the budget stays, locked, with its spend history, and can be deleted. A removal made while the gateway is disconnected never arrives, so the copy stays held until the gateway is removed in ACP. A removal of a budget refused for a console budget's name clears the refusal, which still drops that gateway's reports for the name for a minute or four usage flushes, whichever is longer: reports it sent before may still wait in a replica's buffer. The same goes for a budget refused for a console budget's name: deleted while its gateway is disconnected, its refusal stays, so the console budget doesn't count that gateway's spend, even once the gateway applies it, until the gateway is removed in ACP.
  - A refused push of a budget the gateway held (its copy counts other traffic, or it can't be stored) marks that gateway's copy removed, so it stops counting; its next accepted push holds the budget again.
  - Spend counts only from the gateways that hold the budget.
  - A budget with the name of a console budget fails with `a budget named "<name>" was created in ACP; rename the gateway's budget to import it`, and that gateway's reports for the name no longer count toward the console budget. A name with a dot or over 63 characters, an `environment` filter, split or exemption, or a budget key another budget already uses also fails the item with the field.
- **Managed rows:** an imported template, provider, organization MCP server, model endpoint or Model is a core row managed by the module (`ai-gateway`). Only its description is editable in ACP, and deleting it is refused with 409 `MANAGED_BY_MODULE` until it is detached (`POST .../detach` on the template, provider, MCP server, model endpoint or Model). It stays managed whatever happens on the gateway: removing it there or deleting the gateway changes nothing.
- **MCP servers:** where the item goes depends on its project, given by the annotation `gateway.api-platform.wso2.com/project-id` or else the label `project-id`, by name or ID.
  - Without one, the item is an organization server: a core MCP server managed by `ai-gateway`, plus an imported organization MCP proxy that fronts it. A push that creates or updates the server asks it for its tools, prompts and resources through `mcp.probe/v1`, as the console does when you register a server, sending the pushed credential unless the gateway resolves it (such as `{{ env "NAME" }}`). One push spends at most 30 seconds probing. A server that is not publicly reachable, or whose probe fails or doesn't fit in that time, keeps the lists it has (none for a new one), and so does each list whose request fails; a list the server answers empty is cleared. The next newer push tries again. A second gateway in another environment that pushes the same handle adds an environment binding to that proxy. If a proxy created in ACP already holds the handle, the item fails with `an MCP proxy named "<handle>" was created in ACP; rename the gateway's MCP server to import it`; if one holds the same name and version, with `an MCP proxy named "<name>" version "<version>" already exists in ACP`.
  - With one, the item is a project proxy only, with no core server. Its upstream credential is stored sealed, and `specVersions` and the host rewrite are not kept.
  - An `api-key-auth` policy in the exact shape ACP renders (version, key and location only) becomes the endpoint's API-key security. Any other one that names a key and a `header` or `query` location, such as one with an `executionCondition`, is kept as a policy and also turns API-key security on, so agents bound to the proxy get keys; a deploy from ACP keeps that policy as the key check instead of adding its own. A policy without both is kept with API-key security off, so agents get no key.
  - A project that does not exist fails the item with `project "<name>" does not exist in ACP`. A project named like a UUID is found by name when no project has that ID.
  - A handle already imported at the other level fails the item with `an MCP server named "<handle>" is already imported for the whole organization; push it without a project, or rename it`, or `... is already imported into a project; push it with that project, or rename it`.
- **LLM proxies:** an LLM proxy is a project proxy, so the project is required. It names its provider in the legacy `spec.provider` (with `additionalProviders`) or in `spec.providers[]` with exactly one `isPrimary`; both shapes at once, or `spec.providers[]` without exactly one `isPrimary`, fail with `LlmProxy needs exactly one primary provider`, and no provider at all with `LlmProxy needs a displayName, a version and a provider`. The provider must exist in ACP, or the item fails with `LLM provider "<handle>" does not exist in ACP`. If another LLM proxy of the organization holds the same name and version, the item fails with `an LLM proxy named "<name>" version "<version>" already exists in ACP`. The primary provider's credential is stored sealed, and the auth values of the other providers are dropped.
- **Imported proxies:** an imported LLM or MCP proxy is a module artifact, not a core row, and its documents carry `status.managed` (manager `ai-gateway`, `sourceLabel` the gateway's name, `editableFields` `["description"]`, or `[]` for a project MCP proxy).
  - A `PUT` that changes any field but the description is refused with 403 `ARTIFACT_READ_ONLY`; a field the request leaves out, or sends as null, `[]` or `{}`, counts as unchanged. Deploy, undeploy, restore and scope changes are refused the same way. A project MCP proxy refuses every `PUT`, its description's included, with 409 `PROJECT_OWNED`, as any project MCP proxy does.
  - Deleting one is refused with 409 `ARTIFACT_DEPLOYED` while the gateway that created it still runs it. An MCP proxy that agents use is refused with 409 as well, with `cannot delete MCP proxy: it has associated MCP proxy mappings`, until it is removed from them. Once neither holds, the delete succeeds, and it sends no delete event to the gateway that created the proxy, or to any other gateway ACP did not deploy it to.
  - ACP shows what it has a place for. It does not show a proxy's additional providers, `inboundTemplate`, or its global and operation policies.
- **Read-only pages:** the module's own pages for an imported artifact answer 403 `ARTIFACT_READ_ONLY`: a provider's gateway config (placement included) and restore, and a template's gateway config. Its API keys stay allowed.
- **Revision and source:** each push carries a revision, the item's `deployedAt`, else `updatedAt`, else `createdAt` (a template's: `updatedAt`, else `createdAt`), in microseconds and never past five minutes ahead of now. An item is skipped when that gateway's placement already holds its revision and status; the core row keeps the newest revision any gateway pushed, and so does an imported LLM or project MCP proxy, which every gateway pushing its handle shares: a push that isn't newer than every revision a gateway pushed, removed ones included, records its placement and leaves the proxy's settings alone. A push dated before the gateway removed the item changes nothing, even when the two arrive together: a push and a removal of the same placement take turns. A provider push that wins also brings the API-key header of the proxies made in ACP over the provider in line, as an edit of the provider does, and an MCP push binds the agents already promoted into the proxy's environments, as an edit of the proxy does. The row's source label is the gateway's name, cut to 255 characters.
- **Built-in model endpoint:** every gateway that serves Models provisions the `openai` endpoint and pushes it. The first push turns the built-in entry into a managed row; each gateway that pushes it is a placement of that one row, so ACP can issue its API keys, and they reach every gateway that runs it. The row holds the newest push's context; each gateway's own context stays in its placement, and the endpoint's gateway URLs use it. Users can't change, delete or detach it. Until a gateway pushes it, keys on it answer 409 `MODEL_ENDPOINT_NOT_IMPORTED`.
- **Models:** a Model's targets and endpoints must already be in ACP; an unknown provider, an unknown endpoint, or a `modelName` another Model serves fails the item with the reason. A target's `auth` is a credential and is never kept, not even in the placement.
- **Placement:** an imported provider, model endpoint or Model is placed on the gateway that pushed it, once per gateway, with the status the gateway reported. An undeployed item records that placement as removed; an undeployed template changes nothing.
- **Same name as an artifact created in ACP:** an item whose handle belongs to a row created in ACP is not imported. Its item fails with `an artifact named "<name>" was created in ACP; rename the gateway's artifact to import it` (`a template named ...` for a template), and the row is untouched. A template whose handle is a built-in is accepted and left as the built-in. A handle managed by another module fails with `an artifact named "<name>" is managed by <module> in ACP`.
- **Detach:** detaching a row hands it to ACP. The module learns of a detach lazily, on the next guarded edit or the next push. After that, the gateway's next push of that handle reports `detached in ACP; no longer imported`. Deleting a detached row hands the handle back, so a later push imports it again. Deleting never sends the importing gateway a delete event.
  - A detached organization MCP server (`POST /mcp-servers/{handle}/detach`) unlocks its proxy the same lazy way, on the next guarded edit or push. To hand the handle back, delete the proxy first and then the server, because a server that a proxy fronts cannot be deleted.
- **Credentials:** a credential is stored as the gateway pushed it (any `secretRef` key in a pushed config is dropped), so `{{ env "NAME" }}` stays that text and the gateway resolves it. Prefer `{{ env }}` over `{{ secret }}` in what a gateway pushes: a `{{ secret }}` races ACP's secret sync, and the gateway's controller exits when it loses.

Limitations:

- **Control-plane MCP proxies over a declared server:** the module ignores the events a gateway push raises. When a gateway changes a declared MCP server, a proxy built over it in ACP keeps the URL, credential and MCP versions it was deployed with, and picks up the change when it is redeployed. This is rare, so it is documented rather than handled.

Accepted gaps: a template removed on a gateway is never pushed, so its row stays; a gateway that has no `deployedAt` or `updatedAt` for an item may send its boot time, which then serves as the revision; a gateway whose clock runs more than five minutes ahead has every revision capped, so its pushes are ordered as they arrive; a removal that arrives before the gateway's first push of the item has been recorded is dropped, so that push then shows the item deployed; API keys created on a gateway are not imported; and an API key created in ACP for an LLM proxy a gateway created is not registered on that gateway, so its keys are created on the gateway.

### Create artifacts on the gateway

You can also create LLM provider templates, LLM providers, LLM proxies, MCP servers and budgets directly on the gateway, through its management API. The gateway sends each one to ACP, which shows it as managed by the gateway: only its description is editable. A budget is the exception: you can change its display name, description and warnings. An MCP server created for a project can't be edited at all, as ACP refuses any change to a project's MCP proxy with 409 `PROJECT_OWNED`. The rules are in [Artifacts created on a gateway](#artifacts-created-on-a-gateway).

The management API isn't published outside the stack, and the controller's image has no `curl`, so these commands run `curl` in a throwaway container that shares the gateway controller's network. `gw` hands the admin password to that container as an environment variable, which keeps it off the command line. Run them from the bundle's folder:

```bash
export GW_PASS=$(docker compose exec -T gateway-controller cat /acp/gw/admin-password | tr -d '\r\n')
gw() { docker run --rm -i -e GW_PASS --network container:$(docker compose ps -q gateway-controller) curlimages/curl:8.23.0 -s --variable %GW_PASS --expand-user 'admin:{{GW_PASS}}' -H 'Content-Type: application/yaml' "$@"; }
GWM=http://localhost:9090/api/management/v1
```

**An LLM provider template.** The gateway holds only the fields that read the model and the token counts from a call, so that is all ACP gets. It appears among the templates when you add an LLM provider.

```bash
gw -X POST $GWM/llm-provider-templates --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: LlmProviderTemplate
metadata:
  name: custom-template
spec:
  displayName: Custom Template
  version: v1.0
  requestModel: {location: payload, identifier: $.model}
  responseModel: {location: payload, identifier: $.model}
  promptTokens: {location: payload, identifier: $.usage.prompt_tokens}
  completionTokens: {location: payload, identifier: $.usage.completion_tokens}
  totalTokens: {location: payload, identifier: $.usage.total_tokens}
  remainingTokens: {location: header, identifier: x-ratelimit-remaining-tokens}
EOT
```

**An LLM provider.** Put your own OpenAI key in `upstream.auth`. The `api-key-auth` policy becomes the provider's API-key security in ACP, so the keys you create on its **API Keys** tab work on the gateway, in the `X-API-Key` header. It shows on the **LLM Providers** page within a few seconds.

```bash
gw -X POST $GWM/llm-providers --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: LlmProvider
metadata:
  name: openai-on-gw
spec:
  displayName: OpenAI on GW
  version: v1.0
  template: openai
  context: /openai-on-gw
  upstream:
    url: https://api.openai.com/v1
    auth:
      type: api-key
      header: Authorization
      value: Bearer <your OpenAI key>
  accessControl:
    mode: deny_all
    exceptions:
      - {path: /chat/completions, methods: [POST]}
      - {path: /models, methods: [GET]}
  policies:
    - name: api-key-auth
      version: v1
      paths:
        - {path: /*, methods: ['*'], params: {in: header, key: X-API-Key}}
EOT
```

**An LLM proxy.** A proxy belongs to a project: its `gateway.api-platform.wso2.com/project-id` annotation names an ACP project, by name or ID. Replace `my-project` with one of yours. It calls the provider above with one of the provider's API keys. Its `api-key-auth` policy works as the provider's does: callers send a key in `X-API-Key`, and you create those keys on the gateway: `gw -X POST $GWM/llm-proxies/openai-proxy-on-gw/api-keys -H 'Content-Type: application/json' -d '{"name": "my-key"}'`. A key created in ACP for a proxy a gateway created doesn't reach that gateway. Without the policy, anyone who can reach the gateway can call the proxy on the provider's key. ACP refuses the proxy with `project "<name>" does not exist in ACP` when the project is missing, and with `LLM provider "<id>" does not exist in ACP` when the provider is. The console has no page for LLM proxies yet; `GET /api/v2/llm-proxies?project={project}` lists a project's proxies, with `status.managed` set on the ones a gateway created.

```bash
gw -X POST $GWM/llm-proxies --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: LlmProxy
metadata:
  name: openai-proxy-on-gw
  annotations:
    gateway.api-platform.wso2.com/project-id: my-project
spec:
  displayName: OpenAI Proxy on GW
  version: v1.0
  context: /openai-proxy-on-gw
  provider:
    id: openai-on-gw
    auth:
      type: api-key
      header: X-API-Key
      value: <an API key of openai-on-gw>
  policies:
    - name: api-key-auth
      version: v1
      paths:
        - {path: /*, methods: ['*'], params: {in: header, key: X-API-Key}}
EOT
```

**An MCP server for the organization.** This needs gateway `2.0.0-alpha` or later, which is what the bundle runs. Without a project annotation or `project-id` label, the server is imported for the whole organization: ACP creates an MCP server and a proxy in front of it, and both show on the **MCP Servers** and MCP proxy pages. A second gateway in another environment that creates the same server adds an environment to the proxy.

```bash
gw -X POST $GWM/mcp-proxies --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: Mcp
metadata:
  name: deepwiki-mcp
spec:
  displayName: DeepWiki
  version: v1.0
  context: /deepwiki
  specVersions: ["2025-06-18"]
  upstream:
    url: https://mcp.deepwiki.com/mcp
EOT
```

**An MCP server for a project.** With the annotation `gateway.api-platform.wso2.com/project-id`, or else the label `project-id`, naming a project, ACP imports only a proxy in that project, with no organization server. Agents in the project add it from their **Tools**, and `GET /api/v2/mcp-proxies/{server}` reads it.

```bash
gw -X POST $GWM/mcp-proxies --data-binary @- <<'EOT'
apiVersion: gateway.api-platform.wso2.com/v1
kind: Mcp
metadata:
  name: deepwiki-project-mcp
  annotations:
    gateway.api-platform.wso2.com/project-id: my-project
spec:
  displayName: DeepWiki for my project
  version: v1.0
  context: /deepwiki-project
  upstream:
    url: https://mcp.deepwiki.com/mcp
EOT
```

The samples have no `api-key-auth` policy on the MCP servers, so anyone who can reach the gateway can call them. ACP refuses an item whose handle, or name and version, an MCP proxy created in ACP already holds.

**A budget.** This one blocks requests through the gateway once they cost $100 in a day. It shows under **Cost > Budgets** with the gateway badge within a few seconds, and its page says which gateways hold it. You can change only its display name, description and warnings there. A budget with the same name on another gateway is the same budget, as long as it counts the same traffic (same budget key, period, split and filters; the key defaults to the name). The rules are in [Budgets made on a gateway](../ai-cost-management.md#budgets-made-on-a-gateway). The gateway must have deployment sync on.

```bash
gw -X POST $GWM/budgets --data-binary @- <<'EOT'
apiVersion: gateway.choreolabs.com/v1
kind: Budget
metadata:
  name: openai-daily
spec:
  limit:
    amount: "100.00"
    period: day
    action: block
EOT
```

**If the gateway controller or ACP refuses an item,** the gateway still reports it as deployed and serves it, and the console shows nothing. The reason is in the gateway controller's log, in a `DP->CP artifact push attempt failed` line's `error` field: `docker compose logs gateway-controller | grep 'DP->CP artifact push'` shows it. When that reason is only `import failed`, ACP logged the cause, for one item or for the whole push: `docker compose logs acp | grep -E 'Failed to import a gateway artifact|Failed to read the gateway'` shows it.

To remove an imported LLM provider, LLM proxy or MCP server, delete it on every gateway that runs it first, for example `gw -X DELETE $GWM/mcp-proxies/deepwiki-mcp`, and remove a proxy before the provider it uses. What you can then delete in ACP depends on the kind:

- An LLM proxy, a project's MCP server and an organization MCP server's proxy show as no longer deployed, and you can delete them there too. Until then an MCP proxy's **Delete** button is disabled, and the API refuses the delete with 409 `ARTIFACT_DEPLOYED`. An MCP proxy that agents use can't be deleted either: remove it from those agents first. An LLM proxy has no console page, so delete it with `DELETE /api/v2/llm-proxies/{proxy}?project={project}`.
- An LLM provider, a template and an organization MCP server stay managed by the gateway, with no gateway running them. Detach one first (`POST /api/v2/llm-providers/{handle}/detach`, `/api/v2/llm-provider-templates/{handle}/detach` or `/api/v2/mcp-servers/{handle}/detach`), then delete it; until then the delete is refused with 409 `MANAGED_BY_MODULE`. Delete an organization MCP server's proxy before the server.

Deleting in ACP never sends a delete to the gateway.

To take over an organization MCP server, detach it with `POST /api/v2/mcp-servers/{handle}/detach`. To hand the handle back to the gateway, delete its proxy and then the server.

## How the default gateway registers itself

A gateway connects to ACP with a registration token: ACP keeps the token's salted hash as the gateway's credential, and the gateway's controller presents the token itself. Registering a gateway by hand means creating it in the console, copying its token and putting the token into the gateway's configuration. For the gateway that runs next to ACP, the module does this on its own: `acp init` creates the token and hands it to both sides, and the module registers the gateway with it when it starts. `default_gateway_name` turns this on; empty, nothing is registered.

```mermaid
sequenceDiagram
    autonumber
    participant Init as acp init ai-gateway
    participant Cfg as gateway-config<br/>(gateway/render.sh)
    participant Vol as Gateway config<br/>(gateway-config volume)
    participant API as acp<br/>(ai-gateway module)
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

1. **The token** (`gwinit`). `acp init ai-gateway DIR` uses `default_gateway_token` when it is set, and otherwise generates a token on the first run and keeps it: a UUID, a dash and 43 base64url characters, where the UUID is the prefix the token is looked up by. It writes the token to `DIR/registration-token`. A token set later replaces the kept one. The deployment puts the token into the gateway's `config.toml`, next to the control plane's address (in the Compose stack, `gateway-config` from `GATEWAY_CONTROLPLANE_URL`).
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

**In the Compose stack**, `acp-init` writes the token into the `gateway-config` volume, which `acp` mounts read-only, `gateway-config` renders it into `config.toml` there, which the gateway reads, and the module's entry in `config.yaml` sets `default_gateway_name: default`, the vhost from `GATEWAY_HOST` and `GATEWAY_PORT` in `.env` (passed as `STACK_GATEWAY_VHOST`), and `default_gateway_token: ${file:/acp/gw/registration-token:-}`, empty on the first `acp-init` run, before the file exists. Nothing needs setting.

**A gateway you run yourself** registers the same way: set `default_gateway_name`, a `default_gateway_vhost` agents can reach, and the token (`default_gateway_token` or `default_gateway_token_file`) in the module's `config.yaml` entry, and give the gateway controller the same token and ACP's internal address in its `config.toml`; `deployments/compose/gateway/config.toml.tmpl` is a starting point. To register gateways in the console instead, leave the name empty.

## Gateway keys

A gateway sends its spans to the observability collector with a gateway key, a signed pass that only says which gateway and organization sent them. The observability module makes them: with it off there are none, and the gateway sends no spans.

- `POST /gateways/{gatewayID}/gateway-keys` asks the observability module for a key for the gateway, naming the gateway and its organization from the gateway's own row. observability-controller takes the request, makes a key pair for this key alone, signs the key (ES256; issuer `acp-obs-plane`, as agent keys, audience `acp-gateway-spans`, the gateway in `sub`, its organization in `org_id`, the key's ID in `jti` and `kid`), throws the private key away and serves the public key at its keys URL, which the collector checks gateway spans with. The route returns the key once; the module lists only its ID, gateway, when it was made and whether `acp` sent it over the gateway's connection, which `GET /gateways/{gatewayID}/gateway-keys` shows as `sentOverConnection`. With the module off it answers 501 (`module_disabled`, naming `observability`); when observability-controller doesn't answer within 10 seconds, 503 with `Retry-After: 5`: check that observability-controller is running and try again.
- `DELETE /gateways/{gatewayID}/gateway-keys/{keyID}` cancels a key. Deleting the gateway queues the cancel of all of its keys with the delete; a round every 30 seconds queues any that was missed. The cancel waits in the observability module until observability-controller takes it, also if observability-controller is down when you cancel; observability-controller then stops serving the public key, and the collector refuses spans sent with that key once its 5 minutes of cached keys run out, while the gateway's other keys keep working. A key does not run out by itself.
- The gateway sends the key as `OTEL_EXPORTER_OTLP_TRACES_HEADERS=Authorization=Bearer <key>`. For the registered gateway the module writes that line to `default_gateway_key_file`, readable by its owner and group only (mode 0640), shortly after start and every 30 seconds, unless the file already holds one of the gateway's listed keys, so a cancelled key is replaced within 30 seconds. While observability-controller doesn't answer it logs that once and tries again 3 seconds after each try, so the key is written soon after it starts; acp starts either way. The gateway runtime reads the file only at start, so after a cancel, restart it only once acp has logged `Made the registered gateway's gateway key`, which names the new key's ID only.
- The routes need `ai_gateway:gateway:token_manage`, and making or cancelling a key is audited and refused if it cannot be recorded.
- **Over the gateway's connection.** When the observability module names `gateway_otlp_endpoint` ([Gateway spans](observability.md#gateway-spans)), `acp` sends the gateway's controller where to send spans and a key, as the event `tracing.updated` with `{"endpoint": "<collector address>", "token": "<gateway key>"}`: when it connects, and again when you cancel a key sent this way. It does this only for a controller that lists `tracing.updated` in the `accept-events` header of its connect request; a controller that takes the event lists it only when its `[tracing]` is enabled. Each send carries a new key, listed as sent over the connection; once it reaches the controller, the sent keys listed when it was made are cancelled, and a key that doesn't reach it is cancelled. Keys you make or cancel with the routes send nothing, and they and the registered gateway's file key are never cancelled this way. The address changes only with an `acp` restart: the controller then reconnects and gets the new one. With the observability module off or `gateway_otlp_endpoint` unset, the event has no address and no key, `{"endpoint": ""}`: ACP names no collector, and the gateway uses its own tracing settings again. A sent key stays in the list until it is cancelled. A change made on any `acp` reaches the gateway through the one holding its connection. The key is never logged or stored: `acp` logs only its ID. A controller that doesn't list the event, as released ones don't, gets none of this and keeps using its settings file and `default_gateway_key_file`.
- **observability-controller's own database holds the public keys.** If it is lost, every gateway key stops working: cancel every listed gateway key and make new ones; for the registered gateway, cancel its key and restart `gateway-runtime` once acp has written the new one. When you restore the database from a backup, delete every row of its `mod_observability_gateway_keys` table before observability-controller starts: the backup holds the public keys of the gateway keys cancelled since it was made, which are no longer listed and can't be cancelled again. Then cancel and remake every listed gateway key, as for a lost database.

## How credentials reach the gateway

The gateway property `secretDelivery` controls how ACP delivers upstream credentials for LLM providers, LLM proxies, MCP servers and A2A agents. A gateway without this property uses `reference`, which needs a gateway with secret sync. The bundled Compose gateway has it, configures AES-GCM encryption and persists its key. A self-hosted gateway needs secret sync support and a persistent encryption key.

A gateway without secret sync needs `inline`: set `spec.properties.secretDelivery` to `inline` in its registration or update document. The bundled gateway is managed, so gateway updates refuse it; it takes its mode from `default_gateway_secret_delivery` under `config` in the `modules` entry named `ai-gateway` in `config.yaml`, or from `MODULE_AI_GATEWAY_DEFAULT_GATEWAY_SECRET_DELIVERY`, which the service reapplies at every start. Inline mode places plaintext credentials in fetched artifacts and can persist them in the gateway database. Switching a gateway to `reference` does not erase plaintext from earlier artifacts or backups: redeploy them, and rotate credentials that were sent inline.

In reference mode the gateway receives a placeholder such as `{{ secret "acp-<id>-<version>" }}`. `<id>` names the credential and `<version>` its stored version; both are keyed digests, so a handle reveals nothing about the value. The version comes from the database, not the vault, so artifacts render and the gateway's sync lists handles while the vault is unreachable, and the gateway keeps serving the values it holds. The gateway uses its registration token to call two endpoints.

- `GET /api/internal/v1/secrets` lists handles and hashes for the gateway's deployed artifacts. Add `?includeValues=true` to fetch the values during connection sync.
- `GET /api/internal/v1/secrets/{handle}/value` returns one current credential. Unknown, stale and out-of-scope handles return 404. This is the only call that reads the vault.

Each write of a credential is a new version. Rotating it redeploys the artifacts that use it, with a new handle the gateway fetches; the old handle returns 404. Deleting a credential, or removing the artifact from the gateway, takes its handle out of `GET /secrets`, and its value endpoint returns 404. The gateway keeps the copy it already fetched until it drops handles that leave `GET /secrets`; until it does, revoke the upstream credential if a copy must stop working immediately.

## Console OAuth screens for MCP proxies

For an MCP proxy using an external issuer, Security shows the organization's identity providers and deployed gateway audience. Authorization has Tools and Claims views. A claim is a token key/value pair assigned to one or more tools; a tool can require multiple claims. Create and edit use the same drawer, and deleting a claim removes that pair from every tool when the page is saved. Claims must be assigned to at least one tool because the issuer API stores rules on tools. The page's Save action persists issuer and tool-rule changes together.

Test a token decodes it locally and reports the matching tools with a summary. It does not verify the signature or call the gateway. The optional permission claim override is for gateways configured to extract permissions from a nonstandard token claim; the default check reads `scope` and `scp`.

On an external agent's Agent ID page, MCP access requirements lists each MCP the agent is connected to with the claims every tool requires of the agent's token.

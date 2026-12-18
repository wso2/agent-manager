# MCP Server for Agent Manager

The Agent Manager exposes a Model Context Protocol (MCP) server at `/mcp` so
MCP-capable assistants (Claude Code, etc.) can read and create platform
resources directly from the developer's workflow — no Console required.

The server speaks MCP over Streamable HTTP and is protected by the existing
JWT middleware: every tool call carries a bearer token. With `auth.mode: idp`
the client gets it through the OAuth 2.0 authorization-code + PKCE flow
against the identity provider; with `auth.mode: file` you sign in with
`POST /auth/login` and give the client the token (see below). Each tool additionally
declares the `rbac` permission(s) it requires; calls are denied unless the
token carries the matching `amp:*` scopes.

The caller's organization is always derived from the token's claims — tools
take no `org_name`/`org_handle` input, and every operation is scoped to the
org the caller authenticated against.

## Quick start with Claude Code

1. **Make sure Agent Manager is running** — `make dev-up THUNDER=1` brings
   up the service on `http://localhost:9000` with the development
   ThunderID. The steps below are for `auth.mode: idp`, where MCP sign-in
   goes through ThunderID; for file mode, the stack's default, see
   [File-based sign-in](#file-based-sign-in).

2. **Register the MCP server** in Claude Code:

   ```bash
   claude mcp add --transport http agent-manager http://localhost:9000/mcp \
     --client-id am-mcp \
     --callback-port 33418
   ```

   - `--client-id am-mcp` matches the OAuth client registered in Thunder
     (written into Thunder's bootstrap by `amp init thunder`).
   - `--callback-port 33418` pins Claude Code's local OAuth listener to a
     fixed port that matches the redirect URI registered in Thunder.

3. **Trigger a tool call** in any Claude Code session, e.g.
   *"List all projects in the default org"*. The first tool call opens a
   browser to Thunder's login page; subsequent calls reuse the cached token
   until it expires.

That's it — Claude Code now sees the platform's tools alongside its own.

### File-based sign-in

With `auth.mode: file` there is no identity provider to discover:
`/.well-known/oauth-protected-resource` answers `503`, because the only tokens
the API accepts are the ones it issues itself. Sign in and pass the token:

```bash
TOKEN=$(curl -sf -X POST http://localhost:9000/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"<password>"}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["access_token"])')

claude mcp add --transport http agent-manager http://localhost:9000/mcp \
  --header "Authorization: Bearer $TOKEN"
```

The token expires after `FILE_AUTH_TOKEN_TTL` (8 hours by default) and is not
refreshed. When calls start returning `401`, sign in again for a new `TOKEN`,
remove the old registration, which still holds the expired token, and add the
server again:

```bash
claude mcp remove agent-manager
claude mcp add --transport http agent-manager http://localhost:9000/mcp \
  --header "Authorization: Bearer $TOKEN"
```

## Available tools

### Projects

| Tool | Purpose |
| --- | --- |
| `list_projects` | Paginated list of projects within the caller's organization |
| `create_project` | Create a new project |
| `get_project`, `update_project` | One project's details, and change its display name or description |
| `delete_project` | Delete a project that has no agents left |
| `list_project_agent_pairs` | All `(project, agent)` pairs across the org with optional substring filters |

### Agents

| Tool | Purpose |
| --- | --- |
| `list_agents` | Paginated list of agents within a project |
| `get_agent` | One agent's details: status, provisioning, repository, labels and which security features are on. Never its environment variables or secret references |
| `update_agent`, `delete_agent` | Change an agent's display name, description or labels, and delete an agent |
| `create_external_agent` | Register an externally-hosted agent. Returns the agent identity and a span key, signed by the observability data plane, valid for a year (the optional `environment` defaults to the org's only environment, required when several exist). With observability off, or no answer from its data plane within 5 seconds, the agent is created without a key and a note says how to get one later |

### Environments

| Tool | Purpose |
| --- | --- |
| `list_environments` | Paginated list of the org's environments (name, display name, production flag). Discovers valid names for tools that take an `environment` argument |

### LLM providers and MCP servers

| Tool | Purpose |
| --- | --- |
| `list_llm_providers`, `get_llm_provider` | The organization's LLM providers and one provider's details (upstream URL, whether a credential is set, models) |
| `create_llm_provider`, `update_llm_provider`, `delete_llm_provider` | Add, change and delete an LLM provider. They take no credential: a new provider that needs a key says to add it in the console, and an update keeps the stored credential and refuses to move it to a new URL |
| `list_llm_provider_templates`, `get_llm_provider_template` | The templates a provider is created from |
| `list_mcp_servers`, `get_mcp_server` | The organization's MCP servers and one server's details (upstream URL, whether a credential is set, MCP versions, tools, prompts and resources) |
| `fetch_mcp_server_info` | Preview a server's tools, prompts and resources before adding it. It probes without credentials |
| `create_mcp_server`, `update_mcp_server`, `delete_mcp_server` | Add, change and delete an MCP server. They take no credential: a server that needs one is set up in the console, and an update keeps the stored credential and refuses to move it to a new URL. Given the current URL, an update of a server with no stored credential asks the server for its tools again. When the server doesn't answer the tools list, the result says so |

### Subscription plans

| Tool | Purpose |
| --- | --- |
| `list_subscription_plans`, `get_subscription_plan` | The organization's subscription plans and one plan's limits and usage |

### AI Gateway (`amp` only)

The `ai-gateway` module adds these tools with `rt.MCPTool` while it is active. `amp-core` serves only the tools above.

| Tool | Purpose |
| --- | --- |
| `add_llm_provider_guardrails`, `remove_llm_provider_guardrail` | Add or remove guardrails on all of a provider's routes |
| `list_llm_guardrails` | The guardrails the organization's gateways can enforce |
| `add_llm_provider_to_catalog` | Put a provider back in the catalog so agents can be attached to it |
| `list_mcp_proxies`, `get_mcp_proxy` | MCP proxies that publish registered MCP servers through the gateway, and the server each fronts |
| `attach_llm_provider_to_agent`, `attach_mcp_proxy_to_agent` | Give an agent access to an LLM provider or an MCP proxy's tools |
| `list_deployments` | Where an agent is reached and its gateway deployment status |
| `list_agent_llm_configs`, `get_agent_llm_config`, `update_agent_llm_config`, `detach_llm_provider_from_agent` | An agent's LLM configs: list, read, change and detach. Detaching revokes the keys of an external agent |
| `list_agent_mcp_configs`, `get_agent_mcp_config`, `update_agent_mcp_config`, `detach_mcp_proxy_from_agent` | The same for an agent's MCP configs |
| `get_agent_configurations`, `set_agent_deploy_settings` | An agent's gateway settings in the default environment (auto-instrumentation, API key or OAuth security), and change them |
| `get_agent_card`, `refresh_agent_card` | An agent's A2A card, and fetch it again from its source |
| `list_a2a_proxies`, `get_a2a_proxy` | A2A proxies |
| `list_gateways`, `get_gateway`, `get_gateway_health`, `get_gateway_status` | The organization's gateways, one gateway's health, and status across all of them. Never a gateway token |
| `deploy_llm_provider`, `get_llm_provider_deployments`, `restore_llm_provider_deployment` | Choose the gateways a provider is deployed to, see where it is deployed, and restore a deployment. The stored credential is kept |
| `list_llm_provider_consumers` | Which agents use a provider |
| `list_llm_proxies`, `get_llm_proxy`, `get_llm_proxy_deployments` | A project's LLM proxies and where each is deployed |
| `list_catalog` | What the organization publishes in its catalog: LLM providers, agents, MCP servers and MCP proxies |
| `list_mcp_policies`, `list_mcp_proxy_scopes`, `list_mcp_proxy_issuers` | The policies MCP proxies can use, and a proxy's scopes and token issuers |
| `create_mcp_proxy`, `update_mcp_proxy`, `delete_mcp_proxy` | Add, change and delete an MCP proxy. They take no credential, refuse an upstream URL that carries one, and an update keeps the stored credential |
| `get_costs`, `list_model_prices` | LLM spend for the last 3 months, grouped by project, agent, provider, user or model, and the model prices it is worked out from. Only when cost management is on |
| `list_budgets`, `get_budget`, `get_budget_usage`, `create_budget`, `update_budget`, `delete_budget` | Budgets and how much of each is used. Only when cost management is on |

### AI Hub (`amp` only)

The `ai-hub` module adds these while it is active. No tool takes or returns an AI Hub's shared key, so adding or changing a hub stays in the console.

| Tool | Purpose |
| --- | --- |
| `list_ai_hubs`, `get_ai_hub` | The organization's AI Hubs |
| `list_publications`, `get_publication` | Where an agent or an MCP proxy is published, and one listing's status |
| `publish_agent`, `unpublish_agent`, `deprecate_agent` | Change an agent's listing on an AI Hub |
| `publish_mcp_proxy`, `unpublish_mcp_proxy`, `deprecate_mcp_proxy` | Change an MCP proxy's listing on an AI Hub |

### Observability (`amp` only)

The `observability` module adds these while it is active. Traces and scores are read from observability-controller's own `/mcp` (`list_traces`, `get_traces`, `get_trace_details`, `get_span_details`, `get_trace_scores`, `list_monitor_runs`, `get_monitor_scores`); see [Observability](../../docs/platform/observability.md#from-an-mcp-client).

| Tool | Purpose |
| --- | --- |
| `list_evaluators`, `get_evaluator` | The evaluators monitors can run |
| `list_monitors`, `get_monitor` | An agent's monitors |
| `start_monitor`, `stop_monitor` | Start or stop a monitor |

## Configuration

### docker-compose (local dev)

With the ThunderID overlay (`make up THUNDER=1`, `.github/compose/thunder.yml`) and `auth.mode: idp`, `amp-api` resolves these settings to:

```yaml
- SERVER_PUBLIC_URL=http://localhost:9000
- OAUTH_AUTHORIZATION_SERVERS=http://thunder.amp.localhost:8080
- KEY_MANAGER_ISSUER=Agent Management Platform Local,http://thunder.amp.localhost:8080
- KEY_MANAGER_AUDIENCE=urn:wso2:amp,localhost,amp-api-client,amp-console-client,amctl,am-mcp,http://localhost:9000/mcp
```

The OAuth client itself comes from `ampinit/templates/thunder/bootstrap/59-am-mcp-client.yaml`, rendered by `amp init thunder`.

## Adding a new tool

The core's tools (projects, agents, environments) live in `mcp/tools/` with handlers in `mcp/handlers/`; the steps below are for those. A module adds its tools with `rt.MCPTool` instead (see [modules.md](../../docs/platform/modules.md#mcp-tools)); the gateway's are in `modules/aigateway/gwmcp/`.

1. **Define an input struct** in the relevant file under `mcp/tools/`
   (e.g., `projects.go`). Use snake_case JSON tags for keys.
2. **Define a typed output struct** in the same file. Avoid
   `map[string]any` — typed structs give MCP clients a stable schema.
3. **Pick the tool's permission(s)** from `rbac/permissions.go` — mirror the
   permission the equivalent REST route declares in `api/*_routes.go`. Every
   tool call is authorized against the caller's token scopes; a tool
   registered without permissions panics at startup, and one registered by
   bypassing `addTool` is denied on every call (fail-closed).
4. **Register the tool** inside the package's `register*Tools` function using
   `addTool(reg, server, tool, handler, perms...)`. Provide a clear
   description; the LLM relies on it to decide when to call the tool.
5. **Implement the handler closure** — validate input, resolve the caller's
   org via `resolveOUID` (never from tool input), call into the toolset
   handler interface, format the output struct, and return via
   `handleToolResult`.
6. **Wire the toolset interface method** in `mcp/tools/types.go` and
   implement it in the corresponding `mcp/handlers/*_handler.go`, or in the
   module's handler package for a module tool (it delegates to the existing
   service-layer interface).
7. **Add a test spec** in the matching `*_specs_test.go`, including the
   `permissions` field — the registration tests fail without it.
8. **Add a license header** matching `agent-manager-service/.github/copyright_header.tmpl`.

After saving, the dev-mode service hot-reloads. Refresh the MCP Server
connection (reconnect) to refresh the cached tool list.

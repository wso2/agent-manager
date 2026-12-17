---
name: name-permissions-and-scopes
description: Use when adding, renaming or reviewing an RBAC permission, OAuth scope, module permission, module resource or module audit action in agent-manager-service, or when ThunderID bootstrap fails with IMP-1002 or RES-1017, the server refuses to start with "declares the resource ... which ... also declares", or checkManifest refuses an audit action name.
---

# Name permissions, scopes and module audit actions

AMP permissions become ThunderID scopes, and ThunderID's 1.0.2 bootstrap importer is stricter than its REST API. Choose a name that the importer accepts and that fits the existing names.

## The format

| Kind | Form | Example |
|---|---|---|
| Core permission | `<resource>:<action>` | `agent:token_manage` |
| Core scope | `amp:<resource>:<action>` | `amp:agent:token_manage` |
| Module permission (manifest name) | `<resource>:<action>` | `llm_proxy:read` |
| Module permission (full name) | `<namespace>:<resource>:<action>` | `ai_gateway:llm_proxy:read` |
| Module scope | `amp:<namespace>:<resource>:<action>` | `amp:ai_gateway:llm_proxy:read` |
| Module audit action (declared) | `<resource>:<action>`, recorded as `<namespace>:<resource>:<action>` | `api_key:rotate` → `ai_gateway:api_key:rotate` |

- Every segment is snake_case: `^[a-z][a-z0-9_]*$`. Use colons only as separators. Never use `-` or `.` in a segment.
- The namespace is the module name with `-` replaced by `_` (`ai-gateway` → `ai_gateway`, from `modkit.PermissionNamespace`). The module name itself and its event types (`ai-gateway.llm_provider.deployed`) stay as they are.
- A resource name is singular: `llm_provider`, not `llm_providers`.
- Modules get exactly one resource level. A thing with its own lifecycle and a unique name can be its own resource (`run:read`). A sub-resource that repeats under several parents (API keys under providers, proxies and servers) or only exists through its parent becomes an action on the parent: `llm_proxy:api_key_manage`, `webhook_secret:version_delete`. Never use `llm_proxy:api_key:manage`.
- Actions are `create`, `read`, `update` and `delete` first. A read with no side effects is always `read`, never `view`, `get` or `list`.
- Use another action only when it appears in the list below, or when you add it to the list in the same PR with a reason. Don't use it just because no CRUD action seemed to fit.

## Allowed actions beyond CRUD

| Action | Means | Used by |
|---|---|---|
| `build`, `suspend` | Lifecycle operations on an agent | `agent` |
| `deploy` | Deploy to a gateway | `llm_provider_gateway`, `llm_proxy` |
| `connect` | Use the resource from an agent | `llm_provider_gateway`, `mcp_proxy` |
| `configure_guardrail` | Change guardrail policies | `llm_provider_gateway`, `mcp_proxy` |
| `rotate` | Replace a credential's value | `webhook_secret` |
| `mcp_proxy_publish`, `agent_publish` | Publish, deprecate and unpublish one kind of item's listings on an AI Hub, apart from changing the item or its draft, as the API Control Plane's per-type `ap:api_portal:<type>:manage` | `publication` |
| `draft_read`, `draft_update` | Read and save the draft of a publication, apart from publishing it, as the API Control Plane's `api_portal:draft:read` / `:draft:update` | `publication` |
| `token_manage`, `api_key_manage` | Issue, rotate and revoke credentials of the resource | `agent`, `gateway`, `llm_provider_gateway`, `llm_proxy`, `mcp_proxy` |
| `manage` | One specific management capability, not "everything under this" | `events`, `agent_api_key` |
| `invite_member`, `remove_member`, `assign_role`, `manage_idp`, `manage_service_account`, `modify_settings` | Organization administration | `org` |
| `update_attributes` | Change your own profile attributes | `profile` |

Two notes on the table:
- `manage` doesn't mean a superset. AMP has no check that accepts a specific scope **or** a `manage` scope. Don't add a `manage` scope expecting it to cover the other actions.
- If a superset `:manage` is added later, the `*_manage` actions are expected to fold into it.

## Descriptions

Every permission has a display name and a description: the manifest's `DisplayName` and `Description` for modules, or `name` and `description` in `60-amp-resource-server.yaml` for the core. The description names the most specific thing the permission acts on, as in "Rotate webhook secrets" rather than "Manage AI Hub". A user picking scopes for a custom role reads only this text.

## Known exceptions

These existing scopes break the rules above. Keep them as they are, and don't copy their pattern:

| Scope | Rule it breaks |
|---|---|
| `amp:ai_gateway:deploy:production`, `amp:ai_gateway:deploy:non_production` | `deploy` is a verb used as the resource, and the environment tier is the action. These gate which environment tier an LLM provider or proxy can be deployed to. A new tier-style gate needs a design discussion. |
| `amp:events:manage`, `amp:events:read` | `events` is plural. |
| `amp:ai_gateway:agent_api_key:manage` | Uses plain `manage`, where its peers use `<parent>:api_key_manage`. |

## Why, and the constraints you can't break

ThunderID renders each scope as resource → child resource → action, under the `amp` resource server.

- **RES-1017: an action handle can't contain a colon.** Everything after the last colon is the action, so it must be a single segment.
- **IMP-1002: a resource handle must be unique in the whole resource server.** The REST API allows duplicates under different parents, but the importer doesn't. So:
  - A module's namespace and resource names must not match any core resource. `rbac.ReservedResources()` holds the core resources plus `amp`.
  - The namespace itself is a resource handle too, so it can't match a core resource or another module's namespace or resources.
  - Two modules must not declare the same resource. If `ai_gateway` already has `agent_identity`, another module can't declare `agent_identity:*`. Prefix the name or pick a different one.
  - `modhost` enforces this when the host is built (`checkResourceClash` and `checkReserved` in `NewWith`), so a binary with a clash panics at startup, naming both owners. Rename the new resource. Don't relax the check.

## Where each name lives

**A core permission** (follow `add-api-resource` for the route itself):
1. `agent-manager-service/rbac/permissions.go`, plus a grant in `rbac/predefined_roles.go`.
2. The resource and its action in `agent-manager-service/ampinit/templates/thunder/bootstrap/60-amp-resource-server.yaml` (and `60-mcp-resource-servers.yaml` if the MCP server exposes it). The client and role files are rendered from `rbac` (`clientScopes`, `rolePermissions`), so don't edit them.
3. `ampScopes` in `test/e2e/framework/auth.go`. `make test-unit` fails until steps 1–3 agree.
4. `AUTH_SCOPES` in `console/apps/web-ui/.env.development`. A deployed console defaults `console.auth_scopes` to every compiled-in module's scopes, on or off, so only explicit lists need editing.

**A module permission:**
1. The module's `Permissions` in its manifest, using the short name (`llm_proxy:read`), and its `RoleGrants`. Keep the names as constants: a large module gets its own package (`modules/aigateway/gwperm`), a small one keeps them beside the manifest (`modules/aihub/aihub.go`).
2. `ampinit/thunder.go` renders module scopes from the manifest, so you don't edit the bootstrap YAML.
3. Add the scope to `AUTH_SCOPES` in the console and to the e2e `ampScopes` whenever the console or e2e tests call the route.

**A module audit action:**
- Add it to the manifest's `AuditActions` (for the AI Gateway, `gwaudit.Actions` in `modules/aigateway/gwaudit/gwaudit.go`), then name it on the route with `modkit.Audit("api_key:rotate")`. Don't add the namespace; the host adds it.
- Use the same name as a permission only when you mean "classify the action this permission produces".
- An audit action's resource doesn't need to be a permission resource, and it isn't a ThunderID handle, so it can't clash (`api_key:rotate` is fine in any module).
- Give each action a `Class` (`credential`, `identity`, `deployment`, `config` or `read`; empty means `config`) and, if needed, a `Severity` (`info`, `notice`, `warning` or `critical`). `checkManifest` in `internal/modhost/contributions.go` refuses anything else.
- Add a row to the action tables in `agent-manager-service/docs/audit-logging.md`. For when to fail closed and for redaction, use the `add-audit-event` skill.

Core audit actions (`role:grant-permission`, `group:add-member`, `agent-identity:provision`) still use their older kebab-case verbs. Leave them alone unless the task is renaming them.

## When you rename a permission, scope or action

A rename breaks every issued token and every saved scope list, so treat it as an upgrade step:
1. Change every place listed above in the same PR, including the docs, the samples and the `.env.example` files. Search for the old name across the whole repo, not only Go files.
2. Search the tests for the old full names (`audit.BuildEvent(ctx, "...")`, `record("...")`, the e2e `r.Action == "..."` checks).
3. Put the full old → new mapping in the PR description, and in the release notes of the release that ships it, with the upgrade steps: run `amp init thunder` again and apply its output (on the Compose stack with the ThunderID overlay, `make up THUNDER=1` reruns `amp-init` and `thunder-setup`; both are additive), update `console.auth_scopes` if it is set, and sign in again for fresh tokens.

## Common mistakes

| Mistake | Fix |
|---|---|
| `ai-gateway:llm-proxies.read` (old kebab form) | `ai_gateway:llm_proxy:read` |
| `amp:ai_gateway:llm_proxy:api_key:manage` (two resource levels) | `amp:ai_gateway:llm_proxy:api_key_manage` |
| A new module resource named `agent`, `gateway` or `project` that matches a core or other-module resource | A distinct handle such as `gateway_route` |
| A module permission on a core resource's module-owned part, named after the core resource (`ai_gateway:llm_provider:deploy` beside the core's `llm_provider`) | A resource for the module's part: `ai_gateway:llm_provider_gateway:deploy` |
| `modkit.Audit("ai_gateway:api_key:rotate")` | `modkit.Audit("api_key:rotate")` |
| Declaring `api-keys.rotate` | `api_key:rotate`, since `checkManifest` refuses dots and dashes |
| `org:view`, `plan:get` or `plan:list` for a plain read | `org:read`, `plan:read` |
| A new action such as `promote` used without adding it to the allowed list | Add it to the list in the same PR with a reason, or use a CRUD action |
| Renaming in Go only | Also update the bootstrap, the console `AUTH_SCOPES`, the e2e `ampScopes`, the docs and the user-guide upgrade note |

# Writing a module

How AMP 2.x is split into a core and modules, how to write a module, and how to run one. The contract lives in [`agent-manager-service/modkit`](../../agent-manager-service/modkit/modkit.go); the module host that runs it is `agent-manager-service/internal/modhost`. The design started as a public proof of concept, [a5anka/amp-modular-poc](https://github.com/a5anka/amp-modular-poc); this page describes what is built here, and [Beyond the proof of concept](#beyond-the-proof-of-concept) lists where it adds to or differs from it.

## What a module is

A module is a Go package compiled into the binary. It registers itself from `init()`, like a `database/sql` driver:

```go
func init() {
	modkit.Register(module{})
}
```

Being compiled in doesn't turn it on. The modules that are on are listed in `amp.yaml` (or `AMP_MODULES`); the server reads that list once at boot and starts each of them once. Changing the list takes a restart; nothing about modules is kept in the database.

- **Every compiled-in module** is on when the modules list names it (see [Operating modules](#operating-modules)), or, with no list, when it is a distribution default. `ai-gateway` (the AI Gateway) is one, `observability` (the control part of traces, whose data plane runs outside the binary: see [Traces](observability.md)) another, and `ai-hub` (the AI Hub) a third; only `ai-gateway` is a default. `tests/modules/testmod` is linked into no binary: tests hand it to the host.
- **Distribution defaults.** A distribution's `main` passes its default modules to `cli.Main` (`cmd/amp`: `cli.Main("amp", "ai-gateway")`; `cmd/amp-core` none). With no modules list declared, the defaults are on. A declared list replaces them; `modules: []` turns every module off.

A distribution is a `main` package that chooses its modules with blank imports:

| Distribution | `main` | Modules |
|---|---|---|
| `amp` | `cmd/amp/main.go` imports `modules/all` | everything in `modules/all/all.go`: `ai-gateway` (on by default), `observability`, and `ai-hub` (on when the modules list names them) |
| `amp-core` | `cmd/amp-core/main.go` imports nothing | none |

Both call `cli.Main`, so they share every command. The Dockerfile builds one or the other with `--build-arg DISTRIBUTION=amp|amp-core`.

## Products

A product is the core plus the modules that are on by default. Products ship the same image and binaries; they differ only in those defaults and in what their distribution is called. They are rows of [`agent-manager-service/config/products.yaml`](../../agent-manager-service/config/products.yaml):

| Key | What it sets |
|---|---|
| `name` | The product, as the release workflow's `product` input names it |
| `title` | Its name in release notes and the release title (`Choreo AI Gateway`) |
| `dist` | The name of its Compose bundle (`<dist>-<version>.tar.gz`, unpacking to `<dist>-<version>/`) and of its Helm chart |
| `modules` | The modules on by default: the Compose stack's `x-modules`, the chart's `modules.<name>.enabled` defaults, and the modules `amp` turns on when `amp.yaml` and `AMP_MODULES` give no list |
| `optional` | The modules a user may still switch on (`COMPOSE_PROFILES`, or `--set modules.<name>.enabled=true` in the chart), named in the bundle's `.env.example` |

Today there is one, `ai-gateway`. At release, `.github/scripts/stamp-product.sh` writes the product into the release commit (`x-modules`, the `.env.example` example, the chart's name, description, `product` value and module defaults, and `.github/release-product`, which a promotion reads), `build-compose-bundle.sh --product` names the bundle, and the release packages the stamped chart. A new product is a new row and a new option of the release workflow's `product` input; `TestProductModulesAreKnown` checks that it names only modules `amp` links.

## Core or module?

**The rule:** the core holds what every distribution needs and what modules build on. Everything else is a module, and the core never imports one.

| Core | Modules |
|---|---|
| Organizations (the token's; the core keeps only their rows, and sets up the trial org at startup with file sign-in), projects, environments, the agent registry, LLM providers and their templates, MCP servers, subscription plans | The AI Gateway (`ai-gateway`): gateways, LLM and MCP proxies, A2A, agent API keys, agent identity pages |
| Users, roles and RBAC, the permission registry | `observability`: the control part of traces (where agents send spans and people read them, the channel that tells its data plane of deleted agents and changed settings) and the evaluation settings (evaluators, monitors, the judge connection, and each monitor's last run report); its data plane, which schedules and keeps monitor runs and whose evaluation runners score them, runs outside the binary |
| Audit log, settings, secrets and JWKS | The AI Hub (`ai-hub`, optional): the subscriptions made in a developer portal, synced to the gateways, and the portal's plans, copied into the core; the developer-portal webhook receiver and its secrets, the API portal registry, and publishing MCP proxies and A2A agents to portals |
| HTTP edge and authentication, the module host, migrations, hooks and events, workload credentials, the embedded console shell | Later: agent identity, A2A and other product areas as they are split out |

Before putting something in the core, ask:

1. Does every distribution need it, including `amp-core`?
2. Do other modules build on it as a primitive, the way they build on agents and projects?
3. Is it identity, tenancy or security?

If the answers are no, it belongs in a module. If a module needs something from another module, that is a capability, not a reason to move it into the core.

## Add a module, step by step

The sections below are the reference; this is the path through them. `tests/modules/testmod` exercises routes, hooks, events, capabilities, workloads, workers, MCP tools, secrets and core lookups; `modules/aigateway` is a large real one and shows the audit, webhook-data, org-override, `Track`, `DeleteHooks` and `InitComponent` surfaces. What the contract adds to the proof of concept, and where it differs, is listed in [Beyond the proof of concept](#beyond-the-proof-of-concept).

1. **Decide it is a module** ([Core or module?](#core-or-module)), then create `modules/<name without dashes>/` with a Go file holding the module type and `init() { modkit.Register(module{}) }` ([Layout](#layout)). testmod leaves out the `init()`; a real module needs it.
2. **Write the manifest:** name, version, `CoreAPI`, its permissions, events and audit actions ([The manifest](#the-manifest)).
3. **Declare permissions and role grants** in the manifest, by short name (`widget:read`); they become the permission `<namespace>:widget:read` and the token scope `amp:<namespace>:widget:read`, where the namespace is the module name in snake_case. On the Compose stack with the ThunderID overlay, `make up THUNDER=1` with the rebuilt image reruns `amp-init`, which writes ThunderID's bootstrap with the new scopes, and `thunder-setup`, which applies it to the existing ThunderID database (additively). Elsewhere, run `amp init thunder <dir>` into the directory your ThunderID setup reads and apply it with ThunderID's setup. File sign-in picks up `RoleGrants` with no step ([The manifest](#the-manifest)).
4. **Add tables** as YAML under `schema/`, run `make schema`, commit both `migrations/sqlite` and `migrations/postgres`, and embed them from `Migrations()`; tables are `mod_<name>_*` and never reference core tables. Until the module is released, change its `001_init.yaml` in place; once released, add a new file and never edit one ([Migrations](#migrations)).
5. **Write `Start`:** register routes with `rt.Handle`, each with a permission and its route options (audit action, `AlsoRequires`, `AllowOrgOverride`, ...), and annotate records and events from handlers with `AuditResource`/`AuditDetail`/`AuditProject` and `EventEnvironment`/`EventProject`/`EventData`/`EmitAlso`. `Start` registers; work that writes belongs in a worker. With file sign-in the trial organization and its environment already exist when it runs; a write route calls `rt.Core().EnsureOrg` before an organization's first rows ([Start and the Runtime](#start-and-the-runtime), [Routes](#routes)).
6. **React to the core** with hooks on agents, projects and environments, and subscribe to or publish events ([Hooks](#hooks), [Events](#events)).
7. **Add the rest it needs:** workers with `rt.Go`, MCP tools with `rt.MCPTool`, secrets with `rt.Secrets()`, settings with `rt.Config` ([Background workers](#background-workers), [MCP tools](#mcp-tools), [Data](#data)).
8. **Offer or use capabilities** for calls between modules, or into the core (`identity.directory/v1`) ([Capabilities](#capabilities)).
9. **Describe its operations** in the API spec, `docs/api_v1_openapi.yaml`, each tagged `x-amp-module: <name>` (and `x-amp-event` for one that raises a webhook event), run `make spec` (`make codegenfmt-check` must stay clean), and add a `Test<Module>SpecMatchesRoutes` to `api/module_routes_invariant_test.go` ([API spec](#api-spec)).
10. **Add console pages** in a UI module whose `serverModule` names the module ([Console UI](#console-ui)).
11. **Add it to a distribution:** import it in `modules/all/all.go` so `cmd/amp` links it. It is then on when an install's `modules:` list names it; to turn it on by default, add it to the default list `cmd/amp` passes to `cli.Main` ([What a module is](#what-a-module-is), [Operating modules](#operating-modules)).
12. **If it ships a service** beside the server, declare it as a workload, and write its files at `amp init <name> DIR` with `modkit.InitComponent` ([Workloads](#workloads), [Optional interfaces](#optional-interfaces)).
13. **Test it** ([Testing](#testing)):
    - unit tests;
    - integration tests (`//go:build integration`, in the style of `tests/module_contract_test.go`) on SQLite and with `DB_DRIVER=postgres`; a module-local test helper package (like the gateway's `gwtest`) is exempt from `depguard` only once it is added to the linter's exclusions;
    - register the module in the `api/` invariant tests, which see only the modules they list (see [Testing](#testing));
    - add smoke checks for its routes to `deployments/compose/scripts/smoke.sh` and run `make smoke` and `make smoke-core`.

    It must import only `modkit`, `pkg/` and its own packages; `depguard` checks the core part of that ([Module boundaries](#module-boundaries)).
14. **Document what you add to the contract**, if anything, in this page and in [Beyond the proof of concept](#beyond-the-proof-of-concept), in the same change.

## Layout

```text
modules/<name without dashes>/
├── <name>.go          # Manifest, Migrations, DeleteHooks, Start, init()
├── schema/            # 001_<description>.yaml ...  (what you edit)
└── migrations/        # sqlite/ and postgres/       (rendered by make schema)
```

The gateway splits its code into `gwapi`, `gwctl`, `gwsvc`, `gwrepo` and `gwwire`, like the core's layers; a small module doesn't need to.

## The manifest

`Manifest()` says what the module needs and offers. From `testmod`:

```go
return modkit.Manifest{
	Name:        Name,
	DisplayName: "Test Module",
	CoreAPI:     modkit.CoreAPIVersion,
	Permissions: []modkit.Permission{
		{Name: "widget:read", DisplayName: "Read Widgets", Description: "Read widgets"},
		{Name: "widget:write", DisplayName: "Write Widgets", Description: "Write widgets"},
	},
	RoleGrants: map[string][]string{"Agent Manager Admin": {"widget:read", "widget:write"}},
	Events: []modkit.EventType{
		{Name: WidgetCreated, Description: "A widget was created."},
		{Name: WidgetArchived, Scope: "org", Description: "A widget was archived."},
	},
	AuditActions: []modkit.AuditAction{
		{Name: "widget:archive", Description: "Archive a widget"},
		{Name: "secret:read", Class: "credential", Description: "Read a secret"},
		...
	},
}
```

- **Name:** lowercase letters, digits and dashes, starting with a letter, at most 24 characters. Two modules can't have names whose table prefixes overlap (`a-b` and `a_b`, or `t` and `t-x`). A module can't be named after a core permission resource (`agent`, `project`, `environment`, ...), since its permissions would then read like the core's.
- **CoreAPI:** `modkit.CoreAPIVersion` (currently `1`). The core refuses a module written against another version.
- **DisplayName:** how people see the module, such as the name of its resource in ThunderID; `Name` when empty.
- **Permissions:** an action (`export`) or a resource and an action (`widget:read`), each segment snake_case: lowercase letters, digits and underscores. The host prefixes the module's namespace, its name with hyphens turned into underscores: `widget:read` in module `testmod` becomes the permission `testmod:widget:read` and the token scope `amp:testmod:widget:read`; the AI Gateway's `llm_provider_gateway:read` becomes `ai_gateway:llm_provider_gateway:read` and `amp:ai_gateway:llm_provider_gateway:read`. ThunderID gets a namespace resource under `amp` and one child resource per resource, so a resource handle, the namespace included, must be unique across the core and every compiled-in module, and a permission cannot name a core resource (`agent`, `org`, ...). The server refuses to start when a module repeats a handle of the core's or of another compiled-in module, naming both, whether or not either module is on; `amp init thunder` refuses the bootstrap too. A permission's `DisplayName` names its action in ThunderID (the action segment when empty).
- **RoleGrants:** predefined role name (`rbac.RoleAdmin` is `"Agent Manager Admin"`, also `Developer`, `AI Lead`, `Platform Engineer`) to the module's permission names. File sign-in grants them whether the module is on or off. ThunderID roles are rendered by `amp init thunder` from every compiled-in module, so a new module's permissions reach ThunderID on the next `amp init`.
- **Events:** the event types the module publishes for modules to handle (`Publish` and `Subscribe`), named `<module>.<event>`, each with a description. The event types organizations subscribe to (webhooks) are not declared here but in the API spec, on the operation that raises them (`x-amp-event`); a manifest that lists one is refused. See [Events](#events).
- **AuditActions:** the audit actions the module's routes and tools name with `modkit.Audit`, each named `<action>` or `<resource>:<action>` in snake_case like a permission and recorded as `<namespace>:<name>`, with a class (`credential`, `identity`, `deployment`, `config` or `read`; `config` when empty) and a severity (`info`, `notice`, `warning` or `critical`; `critical` for credential and identity actions and `info` otherwise when empty). An entry named after one of the module's permissions classifies the action that permission names; that action is the permission's full name (`ai_hub:webhook_secret:create`), and a route or tool that names no action records its permission's full name too. An action named after a permission follows it when it is renamed. `Details` lists the detail keys the action's records may carry, each with its kind (see [Audit records](#audit-records)).
- **Workloads:** the parts of the module that run outside the binary. See [Workloads](#workloads).
- **Settings:** the settings the module reads with `rt.Config` (and `InitRequest.Config`): key, default, description, and whether it is a secret. A module reads its settings only through `rt.Config`, declares every one here, and never declares a setting of an external workload: a gateway's or a data plane's own settings are set on its containers, not in `amp.yaml`. They go into the [configuration reference](configuration.md) (`make config-docs`); a test in the module should check them against what it reads, as `modules/aigateway/settings_test.go` does.

## Migrations

Tables are declared in `modules/<dir>/schema/NNN_<description>.yaml`, in the same logical types as the core's [`001_baseline.yaml`](../../agent-manager-service/db_migrations/schema/001_baseline.yaml), with the module named at the top:

```yaml
module: testmod
tables:
  - name: mod_testmod_agent_tags
    columns:
      - {name: agent_id, type: id}
      - {name: org_id, type: id}
      - {name: tag, type: text, size: 64}
    primary_key: [agent_id]
```

- Every table is named `mod_<name>_<table>` (a dash in the name becomes `_`). The core's tables can never start with `mod_`. A table may reference earlier tables of the same module only.
- `make schema` (in `agent-manager-service`) renders `migrations/sqlite/` and `migrations/postgres/`. Embed that folder and return it from `Migrations()`:

  ```go
  //go:embed migrations
  var migrations embed.FS

  func (module) Migrations() fs.FS {
  	sub, err := fs.Sub(migrations, "migrations")
  	...
  }
  ```

- On SQLite, `amp serve` applies the core's migrations on start, then every compiled-in module's in name order, whether the module is on or off, with one runner (`internal/migrate`). Each applied file is recorded in `schema_migrations` (component, version, checksum) with a sha256 checksum. The runner refuses an applied file that was edited, a recorded file the binary doesn't have (a database newer than the binary), a new file that sorts before an applied one, and any statement that touches a table outside the module's prefix. Until a module is released, change its `001_init.yaml` in place, as the core changes `001_baseline.yaml`; once released, add a new file and never edit one. On PostgreSQL the server applies nothing: `make schema` renders the core's and every first-party module's migrations, with their `schema_migrations` rows, into `deployments/compose/db/postgres/schema.sql`, which the operator applies. Either way, a server won't start while a migration it carries is unrecorded.
- Queries you write in Go follow the [database rules](database-schema.md#rules): one SQL text for SQLite, PostgreSQL and SQL Server, no `ON CONFLICT`, no row-lock clauses, no raw `LIMIT`, no database-specific functions. `db/portability_test.go` checks the repository for them; `pkg/dbx` has the portable helpers (claims, upserts, row locks).

### Stores outside the core database

Agent Manager's migrations change only the core database; the core applies no schema to a store outside it. The observability module keeps its spans in ClickHouse and chose to apply that store's schema from its own data plane (`amp-observability migrate`), which holds the store's logins and reaches amp only as a [workload](#workloads), so amp never opens the store.

## Start and the Runtime

`Start(ctx, rt)` registers everything the module adds. The host calls it once, at boot, on every replica, for a module that is on. It may seed small idempotent rows; work that must run once across replicas belongs in a worker (`rt.Go`) under a lease. If it returns an error, or a registration fails (a write route without a permission, an undeclared capability, ...), the server does not start: the error names the module.

With file sign-in, the trial organization (`DEFAULT_ORG_OU_ID`) has its default environment by the time `Start` runs: the core creates it before any module starts, so no module hook or event sees its creation. With an identity provider, no organization is set up at startup. Either way, a module that seeds rows for an organization does it from a worker or a request handler, calling `rt.Core().EnsureOrg` first.

### Data

- `rt.DB()` is the database handle. Read and write only the module's own `mod_<name>_` tables. Nothing stops a query on another table at run time; the rule is enforced by review and by the migration runner.
- `rt.Core()` reads the core: `GetOrg` (the organization's id and handle, the handle from the request's token; not found until the organization has its default environment, and never created by asking), `ListProjects`, `GetProject`, `ListAgents`, `GetAgent`, `ListEnvironments`, and by the names the API uses, `GetProjectByName`, `GetAgentByName` (project and agent name) and `GetEnvironmentByName`, the LLM provider templates, `GetLLMProviderTemplate` (by handle) and `ListLLMProviderTemplates` (the built-in ones first, `BuiltIn` set), the LLM providers, `GetLLMProvider` (by handle), `GetLLMProviderByID` and `ListLLMProviders`, and the MCP servers, `GetMCPServer` (by handle), `GetMCPServerByID` and `ListMCPServers`, the Models, `GetModel` (by handle), `GetModelByID`, `ListModels` and `ListModelsTargeting` (the Models with a target on a provider), and the model endpoints, `GetModelEndpoint` (by handle, the built-in `openai` one included), `GetModelEndpointByID` (stored ones only) and `ListModelEndpoints` (the built-in one first), and the subscription plans, `GetSubscriptionPlan` (by handle), `GetSubscriptionPlanByID` and `ListSubscriptionPlans` (deprecated ones included). A provider's endpoints (`Main`, `Sandbox`) and a server's `Upstream` carry their URL and auth scheme and name their credential with a `CredentialRef`, never the value. Called with the ctx of a request, hook or event, it answers only for that ctx's organization. One call answers with the core's own settings, so a module never repeats it in its own: `DefaultOrgID` is the default organization (`default.org_ou_id`). It also offers eight calls that are not reads:
  - `ReadCredential(ctx, ref)` returns the value of the credential an endpoint names, and records each read in the audit trail as `llm_provider:credential_read` or `mcp_server:credential_read` with the module's name (it fails closed: a read that cannot be recorded returns no value). Read it when you need it, such as when rendering a gateway's configuration, and don't keep it;
  - `LockAgent(ctx, tx, orgID, agentID)` locks the agent's row inside `tx` (a hook's `req.Tx` or your own transaction) until it ends, so changes to that agent made meanwhile wait;
  - `LockSubscriptionPlan(ctx, tx, orgID, handle)` and `LockSubscriptionPlanByID(ctx, tx, orgID, planID)` lock a subscription plan's row inside `tx` until it ends and return the plan (`modkit.ErrNotFound` when there is none; by id, never another plan made since with its handle). Take it in the transaction that starts using a plan (a subscription on it, an MCP proxy offering it): a deletion of the plan counts what uses it under the same lock, so your write either lands before the count or finds the plan gone;
  - `EnsureOrg(ctx, orgID)` creates the organization's default environment, which is all the core stores of an organization, if no core route has created it yet; call it before a route writes the first rows of an organization;
  - `ApplySubscriptionPlanSourceChange(ctx, change)` and `DeprecateSubscriptionPlanFromSource(ctx, orgID, handle, at)` copy in a plan created, changed or deprecated where it was made (a developer portal), and `DeleteSubscriptionPlanFromSource(ctx, orgID, handle, at)` one deleted there, as of when it happened there, with the plan rules of the core's own API: an older change than the plan's last one there changes nothing, a deletion deletes a plan nothing here uses and deprecates one with subscriptions or MCP proxy offers (or while those can't be counted), and a creation with the handle of a plan made elsewhere, or of one deprecated since, is refused (`modkit.ErrSubscriptionPlanOriginConflict`, `modkit.ErrSubscriptionPlanDeprecated`). The AI Hub calls them from its webhook.
- `rt.Secrets()` keeps secret values in the core's `secrets` table, sealed by the core's configured vault (see [Modules and vaults](#modules-and-vaults)): `Put(ctx, orgID, path, value)`, `Get` (`modkit.ErrNotFound` when there is none) and `Delete`. Paths are the module's own (`providers/<id>/api-key`: segments of letters, digits, `.`, `_` and `-`), so a module never reaches another module's secrets or the core's. With a hook's `ctx` they go through the hook's transaction; `rt.Secrets().In(tx)` writes through your own.
- `rt.Config(key)` returns the module's own setting, from the `config:` block of its `modules:` entry in `amp.yaml`, where a value may be an `${env:...}` or `${file:...}` reference; `MODULE_<NAME>_<KEY>` in the environment overrides it. It is the only way a module reads settings: never the environment or a file of its own.
  The observability data plane's settings (`MODULE_OBSERVABILITY_CLICKHOUSE_URL` and the rest in [Traces](observability.md#data-plane-settings)) share the prefix but are not module settings: `amp-observability` reads them from its own environment and settings files (`observability.yaml` in the Compose stack), and amp-api doesn't read them.
- `rt.Logger()` is a logger tagged with the module.

### Routes

```go
rt.Handle(http.MethodGet, "/tags", "widget:read", func(w http.ResponseWriter, r *http.Request) { ... })
```

`Handle(method, path, perm, h, opts...)` mounts `/api/v1<path>` on the API port, beside the core's routes, with the core's sign-in, permission check, organization from the token and audit trail. Methods are `GET`, `POST`, `PUT`, `PATCH` or `DELETE`; `AlsoRequires`, `AnyPermission`, `PlatformAdmin` and `AllowOrgOverride` apply only to these public routes. `perm` is the module's own permission (short name) or a core one. A `GET` may pass `""` (any signed-in user of the organization); every other method must name a permission, which also names its audit action unless an option names another. Paths under `/internal` belong to the workload routes below. `rt.Can(ctx, perm)` checks a permission inside a handler. The route must be an operation of the API spec tagged with the module; while the module is off (or not compiled in), the core answers that operation with `501` and `{"code":"module_disabled","module":"<name>","message":"..."}` to any signed-in caller, with no permission check, and `401` to anyone else.

Inside a handler or MCP tool:

- `modkit.OrgID(ctx)` is the organization the request acts on (the caller's, or the one an [allowed org override](#route-options) switched to) and `modkit.PrincipalFrom(ctx)` the caller: `User` is the token subject (the signed-in user, or the client of a client-credentials token) and `ClientID` the OAuth client the token was issued to. The PoC's `Principal` also has a `Role`; AMP 2.x grants scopes rather than one role, so it is left out, and `rt.Can` answers permission questions.
- `rt.Track(ctx, event, props)` reports the request as feature usage named `event`, with `props` as its dimensions, after the response is written and with its status. A second call in the same request adds to `props`, later values winning, for dimensions a handler learns as it runs. It does nothing outside a request to one of the module's routes, or when the installation does not report feature usage (`MOESIF_ENABLED`). Feature names follow the product's feature-usage taxonomy, which `middleware/growthanalytics/taxonomy_test.go` checks for the gateway's routes; for a new module, add its packages to `routeDirs` there and declare its features in `middleware/growthanalytics/taxonomy.yaml`.

`HandleInternal(method, path, scope, h, opts...)` mounts `/m/<name>/internal<path>` on the internal server (:9243) for the module's own workloads. Callers present a workload token carrying `scope` as `Authorization: Bearer`; `modkit.WorkloadFrom(ctx)` returns who they are (module, workload, instance, subject, organization, scopes). While the module is off these routes answer `401 {"error":"module_inactive"}`. A workload gets its tokens from:

- a [heartbeat](#workloads), with a credential: the usual way for a service workload;
- `rt.IssueToken(ctx, modkit.TokenRequest{Subject, OrgID, Scopes, TTL, Claims})`: a short-lived token (15 minutes by default, at most an hour) the module mints itself, for jobs, or for a user acting through the module.

Tokens are RS256, signed with the core's agent-token key, with issuer `agent-manager-service/workload`, audience `amp-module:<name>` and type `amp-workload+jwt`. The public API refuses them.

A module may also mint one for a user with `rt.IssueToken`: subject `user:<principal>`, no workload name or instance (`wl` and `inst` empty), and a scope of its own that no internal route accepts.

#### Route options

Options declare what a route does besides needing its permission, in place of the core's tables keyed by its own route patterns:

```go
rt.Handle(http.MethodPost, "/widgets/{name}/archive", "widget:write", archive,
	modkit.Audit("widget:archive"))
rt.Handle(http.MethodGet, "/secrets/{name}", "widget:read", read, modkit.Audit("secret:read"))
```

- `modkit.Audit(action)` records the route under one of the manifest's `AuditActions` (or another of its permissions) instead of its permission, for a permission that gates several operations (create, rotate and revoke). On a read it also records the read, for reads that disclose credentials or security settings; other reads are not recorded. Every route that changes state is recorded either way.
- `modkit.AuditCoalesce(window)` records the route at most once per caller per window, for routes a machine polls.
- `modkit.AuditFailClosed()` makes the route refuse to run unrecorded: the core writes an intent record before the handler runs and answers 503 when it can't, and the route's record names that intent record (`attemptEventId`). Use it for routes whose effect lands outside the database, such as minting a credential a runtime receives.
- `modkit.AlsoRequires(perms...)` makes the route need these permissions too, all of them (an environment tier on top of the capability); the route's own permission still names its audit action.
- `modkit.AnyPermission(perms...)` lets in a caller holding any one of them, on a route registered with no permission of its own; a route that changes state also names its action with `modkit.Audit`.
- `modkit.PlatformAdmin()` admits only callers from the platform-admin organization, for a route that reads across every organization. Its path must not name an organization.
- `modkit.AllowOrgOverride()` lets a deployment's control plane drive an org-scoped route on a tenant's behalf. A request with the `X-Impersonate-Org` header acts on that organization when the deployment's override resolver (`app.Options.OrgOverrideResolver`) allows it, and is refused with 403 otherwise; a path that names `{orgName}` must name the target organization, and `modkit.OrgID` returns it. Without a resolver, a request with the header is refused and one without it is unaffected. Only public routes may use it.

A route naming an audit action its manifest doesn't declare fails `Start`, which stops the server.

#### Audit records

Every route that changes state gets one audit record, written by the core after the handler returns, with the caller, the outcome from the status code, the project from `{projName}`, else the `project` query parameter, and the environment from `{envName}`, `{envID}` or `{environmentId}`, else the `environment` query parameter. A handler, or a service it calls, adds to that record:

```go
modkit.AuditResource(ctx, "widget", w.ID, w.Name)
modkit.AuditDetail(ctx, "colour", w.Colour)
```

- `modkit.AuditResource(ctx, kind, id, name)` names what the request acted on.
- `modkit.AuditEnvironment(ctx, name)` names the environment when the path does not, such as a route that always acts on the default environment. An environment in the path wins.
- `modkit.AuditProject(ctx, name)` names the project when the request carries it in its body, such as a create whose document names its project. It wins over the path and the project query parameter.
- `modkit.AuditDetail(ctx, key, value)` adds a field. The key must be one the action declares in its manifest `Details`, with a kind: `identifier`, `name`, `email`, `name-list`, `count`, `flag`, `enum`, `fingerprint` or `url`. Undeclared keys are dropped when the record is written, a `url` loses its credentials and query, and values are strings, booleans, numbers or string lists, so a request payload cannot reach the trail. An unknown kind stops the server at boot, whether the module is on or off.
- A handler that refuses a request for a reason only the module can check answers 403 and sets `reason` (and `missingScope` for a missing scope); every action may carry those two. The record's outcome is then a denial.

The same calls work in an MCP tool, where they add to the tool call's record, and do nothing outside a request, so services stay testable without audit wiring.

#### Fixed internal paths

`HandleInternalAt(method, absPath, h, opts...)` mounts a route at a fixed path below `/api/internal/v1` on the internal server, while the module is on (404 otherwise). The core doesn't authenticate its callers: the handler does, and a route that changes state names its audit action with `modkit.Audit`. Two modules use it. The AI Gateway keeps the paths its released controllers call (`/api/internal/v1/...`, with an `api-key` header) until they can register as workloads ([#2493](https://github.com/wso2/agent-manager/issues/2493)); those routes go away then. The observability module mounts the one WebSocket its data plane keeps open (`/api/internal/v1/ws/observability/connect`) and checks that caller's workload credential with `rt.CheckIn` ([Credentials](#credentials)); that route stays. `TestHandleInternalAtUsers` in `internal/modhost` lists the modules allowed to call it; every other internal route uses `HandleInternal`.

Since the core doesn't know who called such a route, the handler tells it with `modkit.AuditInternalCaller(ctx, modkit.InternalCaller{...})` once it has authenticated the caller, so the route's record names it. With `Refused` set it records an authentication failure instead, at most once a minute per source and reason; the credential itself is never passed. Webhooks (below) use it the same way.

#### Webhooks

`HandleWebhook(method, path, h, opts...)` mounts `/m/<name>/webhooks<path>` on the internal server for a sender outside the installation that signs each delivery, such as a developer portal, rather than presenting a workload token. The core doesn't authenticate its callers: the handler verifies the signature and names the sender with `AuditInternalCaller`, and a route that changes state names its audit action with `modkit.Audit`. While the module is off these routes answer `401 {"error":"module_inactive"}`, as `HandleInternal`'s do. The AI Hub receives subscription plans (which it copies into the core) and subscriptions from a developer portal at `POST /m/ai-hub/webhooks/events`. `TestHandleWebhookUsers` in `internal/modhost` lists the modules allowed to call it.

### Background workers

```go
rt.Go("reconciler", func(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(30 * time.Second):
			...
		}
	}
})
```

`rt.Go(name, fn)` runs `fn` on every replica where the module is on, from when every module has started until the server stops. Then `fn`'s ctx is cancelled and it must return: a worker gets 10 seconds before it is abandoned. Workers start after every module's `Start` has returned, so a worker finds the capabilities of modules that start after its own. A worker that returns an error or panics is restarted with backoff (1 second, doubling, at most a minute); one that returns `nil` is done. Commands such as `amp module health` run no workers. Work that must happen once across replicas needs its own claim, such as a row lock or a lease in the module's tables.

### MCP tools

```go
rt.MCPTool(modkit.MCPTool{
	Name: "testmod_count_tags", Description: "Counts the agents testmod has tagged.",
	InputSchema: json.RawMessage(`{"type":"object","properties":{"tag":{"type":"string"}}}`), ReadOnly: true,
}, "widget:read", func(ctx context.Context, args json.RawMessage) (any, error) { ... })
```

`rt.MCPTool(tool, perm, h, opts...)` adds a tool to the core's MCP server at `/mcp`. The server lists the tools of the modules that are on. A call needs `perm` (never `""`, unlike a `GET` route); tool names are lowercase letters, digits and underscores, starting with a letter, at most 64 characters. A call is audited under its name unless `modkit.Audit` names another (a read-only tool's calls only with `Audit`). The handler gets the call's arguments as sent and a ctx carrying the caller's organization; its result goes back as JSON. A `modkit.Error` is shown to the caller; any other error is reported as a failure without its text. A tool that needs a permission besides `perm` only for some arguments checks it with `rt.Can` and returns a `modkit.PermissionDenied` naming it (short name or a core one): the caller sees its message, and the call is recorded as an authorization denial for that permission, as a route's `AlsoRequires` refusal is, not as a failed call. Tool names are lowercase with underscores, unique across the core and every module: a module whose tool clashes with that of another module that is on stops the server at boot, and one named like a core tool is never listed.

### Hooks

Hooks run synchronously inside the core's delete of an agent, an environment, a project, an LLM provider template (`modkit.ResourceLLMProviderTemplate`; `Object` carries its `handle`), an LLM provider (`modkit.ResourceLLMProvider`; `Object` is the provider as `rt.Core()` returns it), an MCP server (`modkit.ResourceMCPServer`; `Object` is the server as `rt.Core()` returns it), a Model (`modkit.ResourceModel`; `Object` is the Model as `rt.Core()` returns it), a model endpoint (`modkit.ResourceModelEndpoint`; `Object` is the endpoint as `rt.Core()` returns it) or a notification channel (`modkit.ResourceEventDestination`; `Object` carries its `handle` and `name`, and only `Validate` runs). A module never hooks a create or an update: a module feature is a whole operation of its own, never a field inside a core document. The one exception is a veto: a subscription plan (`modkit.ResourceSubscriptionPlan`, only `Validate`, `Action` `update`; `Object` carries its `handle` and `name`) is asked before an update changes what its subscribers get (its name, conditions or expiry), while no module that is on counts its subscriptions (`subscription.plan-subscriptions/v1`). The AI Hub refuses with 409 while subscriptions are on the plan, so turning the hub off doesn't unlock its subscribed plans; while it is on, its counter answers inside the update's transaction instead.

Hooks are registered in `DeleteHooks(h modkit.Hooks)`, which the core calls at boot for every compiled-in module, on or off. They run whether the module is on or off: they use only the database (`req.Tx`, or `h.DB()` to read in `Validate`) and `h.Secrets()`, so turning a module off never skips its "in use" check or leaves its rows behind. Work they can't finish without the module running (revoking keys on a gateway, undeploying) is recorded in the module's tables or raised as an event, and done once the module is on.

```go
func (module) DeleteHooks(h modkit.Hooks) {
	h.OnDelete(modkit.ResourceProject, modkit.Finalize, func(_ context.Context, req modkit.HookRequest) error {
		... // refuse with &modkit.Error{Status: http.StatusConflict, ...} while the project still has the module's rows
	})
}
```

`OnDelete` takes `Validate` (not for projects) or `Finalize` (not for notification channels):

| Phase | When | Can refuse? |
|---|---|---|
| `Validate` | Before the core tears anything down, outside any transaction (`req.Tx` is nil; read the module's tables through `h.DB()`), read only, in module name order | Yes. `modkit.Reject(...)` is a 400; `&modkit.Error{Status, Message}` sets the status (409 vetoes the delete); any other error is a 500 |
| `Finalize` | Inside the transaction that deletes the resource, in reverse module name order | Agents and environments: no, errors are logged and the delete goes ahead. Projects, LLM provider templates, LLM providers, MCP servers, Models and model endpoints: yes, an error rolls the delete back (for all but projects, so a resource recreated under the handle never inherits rows the cleanup left) |

- Write through `req.Tx`, never `rt.DB()`: each hook runs in its own savepoint, so its writes commit or roll back with the resource, and a failing or timed-out hook's writes are undone without breaking the core's transaction. `req.Tx` stops working when the hook returns.
- Each hook gets its own deep copy of `req.Object`; changing it affects nobody else.
- Each hook has 5 seconds (`modkit.HookTimeout`) and all hooks of one operation share 10 (`modkit.OperationTimeout`).
- Projects take only `Finalize`, when a project is deleted, after the core has checked that no agent is left. It is how a module keeps a project its rows still belong to, as a foreign key would: return `&modkit.Error{Status: http.StatusConflict, ...}` while they exist, and delete what the project takes with it otherwise.

### Events

```go
Subscribes: []string{modkit.EventAgentCreated, WidgetCreated}, // in the manifest
...
rt.Subscribe(modkit.EventAgentCreated, record) // in Start
...
return rt.PublishTx(r.Context(), tx, WidgetCreated, map[string]string{"name": body.Name})
```

- Core events: `agent.created`, `agent.updated`, `agent.deleted`, `environment.created`, `llm_provider.created|updated|deleted`, `mcp_server.created|updated|deleted`, `model.created|updated|deleted`, `model_endpoint.created|updated|deleted` and `subscription_plan.created|updated|deleted` (a deprecation is an update; a plan is deleted only while nothing uses it). The agent events carry the agent with its `identity` when it has one; `agent.updated` adds `identityChanged`. The provider, server, Model, endpoint and plan events are raised in the transaction of the change and carry the resource as `rt.Core()` returns it. A module can also subscribe to any event a compiled-in module declares, or a capability contract declares as a topic (below).
- A module lists the event types it handles in its manifest's `Subscribes` and subscribes to each of them in `Start`, unconditionally. `rt.Subscribe` may name only listed types, a listed type `Start` didn't subscribe to fails `Start`, and a `Subscribes` entry nothing declares stops the server at boot.
- `PublishTx` writes the event in your transaction, so it is delivered only if the transaction commits. `Publish` writes it on its own, or through the hook's transaction when called with a hook's `ctx`. Both refuse an event type the manifest doesn't declare.
- Delivery is asynchronous and **at least once**: one `module_event_deliveries` row per subscribing module, claimed by a replica that runs the module, with a 30-second deadline per delivery. A failed delivery is retried with backoff (2 seconds, doubling, at most 5 minutes) up to 10 attempts, then kept as failed. A handler that overruns may still be running when the retry starts, so handlers must be idempotent and safe to run concurrently; `testmod` checks for the event id before inserting.
- Deliveries are queued for every compiled-in module that lists the type in `Subscribes`, on or off, so an event raised while a module is off is handled after a restart turns it on. Deliveries are kept for 7 days; the hourly sweep logs, per module, the ones that expired unhandled.
- **Webhook events** are declared in the API spec: `x-amp-event` on the operation that raises one (`type`, `scope`, `category`, `description`, and `data: none` when the response holds a credential), or the top-level `x-amp-events` list for one no operation raises. Every module's types are listed in `GET /api/v1/events/event-types` whether the module is on or off, with `module` and `available` (false while it is off); a subscription can name an off module's type and receives it once the module is on. The operation raises it after a 2xx response, with the response body as its data unless `data: none`.
- A route that emits a webhook event can add to it from its handler: `modkit.EventEnvironment(ctx, name)` sets the environment when the path does not name it (an id in the path, a name in the body), and `modkit.EventProject(ctx, name)` sets the project, over the path and the query, when the body names it, and `modkit.EventData(ctx, key, value)` adds a field to the event's data. `modkit.EmitAlso(ctx, type, data)` raises one more event after the 2xx response, about the same resource and caller: one of the module's own webhook types (from the spec), no narrower in scope than the route's event (whose project and agent it takes), with `data` as its data (redacted like a response). Any other type, a core one included, is logged and skipped. A route that changes something only sometimes uses it, as the AI Gateway's update of a provider's gateway config raises `deployed` for each gateway it newly placed the provider on. All three do nothing outside such a route.

### Capabilities

A capability is how one module (or the core) offers a service to others without either importing the other. It is a versioned Go interface in `modkit/contracts/<name>v<N>/`, declared as a typed `modkit.Cap`:

```go
package subplanv1

var ID = modkit.Cap[Source]("subscription.plans/v1")

type Source interface {
	ListPlans(ctx context.Context, orgID string) ([]Plan, error)
	// ...
}
```

- The provider registers it in `Start` with `modkit.Provide(rt, subplanv1.ID, impl)`. A wrong type does not compile. Two modules that are on providing one id stop the server at boot.
- A consumer resolves it with `modkit.Lookup(rt, subplanv1.ID)` **when it needs it**, not once in `Start`: during `Start` a lookup finds only the core's capabilities, whatever order modules start in. The core does the same with `coreext.Lookup[T](id)`.
- `ok` is false when no module that is on provides it, so handle that: carry on without it, or answer with a 400 naming the capability. Nothing is declared in the manifest, and there is no start order between modules.
- Two modules that call each other both ways use one capability each (the AI Hub provides `subscription.plans/v1`, the gateway `subscription.plan-offers/v1`).
- The core consumes a capability the same way: before it saves a Model or model endpoint update, it asks `model.gateway-check/v1` (`modelv1.Check`, provided by the AI Gateway) whether the gateways serving it can take the change. A `*modelv1.Refusal` refuses the update with a 409 and the refusal's code; with no provider, the update goes ahead. Only REST updates ask: a managed update (`managedv1.Apply`, such as a gateway import) is written without the check, because the module applying it is the one that knows what its gateways serve.
- An event a contract carries is a typed topic declared in the contract: `var SubscriptionChanged = modkit.ContractTopic[SubscriptionChange]("ai-hub.subscription_changed")`. The module that raises it lists `SubscriptionChanged.Name()` in its manifest's `Events` and publishes with `modkit.PublishTx(rt, ctx, tx, subplanv1.SubscriptionChanged, change)`; a subscriber lists the name in `Subscribes` and takes the decoded payload with `modkit.On(rt, subplanv1.SubscriptionChanged, func(ctx, e, change) error)`. It can subscribe whether or not the raising module is compiled in. Only `modkit/contracts` packages declare topics (a test checks), and a topic named after a compiled-in module that doesn't declare it in `Events` stops the server at boot.
- A new major version is a new id (`subscription.plans/v2`) and package; providers can offer both while consumers move.
- **Core capabilities.** The core provides a few capabilities itself, listed in `modhost.CoreCapabilities` (today `identity.directory/v1`, `notifications/v1` and `mcp.probe/v1`), so a module could later take one over without changing its consumers. No module may provide one (its `Start` fails). The server supplies the implementations when it attaches the host; a CLI host has none, so a lookup there returns `ok` false.

### Managed resources

A module that keeps core rows in sync with an outside system, such as the LLM providers a connected gateway pushes, writes them through `rt.Core().Managed()` instead of keeping copies of its own. The core writes its own rows, with the validation, credential sealing and events a REST write gets, and records the module as their manager in `managed_resources`. Apply never overwrites a row it did not give you, and the REST API locks your rows for users: they may change only the description (`409 MANAGED_FIELD_LOCKED` otherwise) and cannot delete them (`409 MANAGED_BY_MODULE`). Documents report `status.managed`. An administrator can detach a row (`POST /llm-providers/{providerId}/detach` and the like, with the resource's delete permission), which makes it a user's row.

- **Declare the kinds** in `Manifest.Manages`: `llm_provider_template/v1`, `llm_provider/v1`, `mcp_server/v1`, `model_endpoint/v1`, `model/v1`. The typed kinds and specs are in `modkit/contracts/managedv1`. Writing a kind you do not declare is `ErrManagedUndeclared`.
- **One item, one unit of work.** `managedv1.Do(ctx, rt, fn)` opens a transaction, runs `fn`, and commits if `fn` returns nil. The core owns the transaction: it resolves the organization from the context (`modkit.WithOrgID`, set from your caller's credential, never the payload), and refuses a context without one or inside a delete hook.
- **Inside `fn`,** call `managedv1.Apply(u, kind, item)` and `managedv1.Detach(u, kind, handle)` first, then write your own rows through `u.Tx()`. Call them directly in `fn`, not inside a nested transaction you open on `u.Tx()`: rolling yours back would undo the write but not its audit record. Each Apply and Detach runs in its own savepoint: an error means nothing of that call was written, and you may record a clash or a validation error in your rows and return nil. `u.Tx()` is guarded and bound by the unit's deadline, and is unusable once `fn` returns; do no network calls in `fn`.
- **Outcomes.** Apply returns `created`, `updated` (your row, older revision), `stale` (your row at that revision or newer: nothing written, no event) or a `*modkit.ClashError` whose `Owner` is `user`, `builtin` or `module:<name>`. The core never overwrites a row it did not give you.
- **Retries.** On a deadlock or a busy database the core runs the whole unit again, `fn` included, so write your rows as upserts. Return such an error from `fn` rather than recording it; the unit runs again even if you do not, but your own record of it would be wrong.
- **Detach, never delete.** A module stops managing a row with `Detach`; the row stays as a user's row. Find your rows with `managedv1.List`, outside any unit.
- **Lock order.** The core's part comes before your rows in every unit, and the core's deletes lock their row before running delete hooks, so module rows are always locked after core rows.
- **Authority.** A managed write has no permission check: the module's manifest and the organization in the context are its authority, and your own route authenticates the caller.

### Optional interfaces

- `modkit.InitComponent`: `Init(ctx, req)` writes, at `amp init <module> DIR`, what Agent Manager hands a service the module ships beside the server, such as the AI Gateway's registration token, the way the core writes its ThunderID bootstrap resources at `amp init thunder DIR`. The service's own configuration is the deployment's, not the module's. It runs before any server, with no Runtime: `req.Config` reads the module's settings as `rt.Config` does, `req.Dir` is where its files go, and `req.CoreOwner` is the `uid:gid` for files the core reads back. It runs on every `amp init`, so it keeps what an earlier run generated. `pkg/initfiles` has the helpers.
- `modkit.HealthReporter`: `Health(ctx, rt) map[string]any` adds the module's own detail to `amp module health`. It runs within 5 seconds and must read only shared state (its tables), never one replica's memory, so every replica gives the same answer.

## Workloads

A workload is a part of the module that runs outside the binary: a gateway runtime, a worker pool, a job. Workloads never touch the database. They call the module's internal routes with tokens the core issues. The module declares them in its manifest; from `testmod`:

```go
Workloads: []modkit.WorkloadSpec{{
	Name: "pinger", Kind: modkit.WorkloadService, Trusted: true, Required: true,
	Scopes:    []string{"ping"},
	Protocols: []string{"testmod-ping/v2", "testmod-ping/v1"},
	Endpoints: []modkit.Endpoint{{Name: "events", Path: "/events", WebSocket: true}},
}},
```

- **Kind:** a `service` runs all the time and heartbeats; a `job` runs once per unit of work and gets a token from `rt.IssueToken`, not a credential.
- **Trusted:** whether it runs only first-party code. **Image:** the image this module version expects, if it ships one.
- **Scopes:** the module-local scopes its tokens carry.
- **Protocols:** what this module version accepts in its heartbeats, newest first. Accepting N and N-1 lets old and new instances overlap during a rollout. A heartbeat with any other protocol is refused.
- **Required:** the module is `degraded` while no instance of it is connected.
- **Endpoints:** internal routes the workload uses, by name. Each path must be one the module registers with `HandleInternal` (a `GET` route for a WebSocket), or its `Start` fails and the server stops. `rest`, the module's internal root, is always reported and can't be declared.

### Credentials

A service workload gets a credential from an operator, or from the module:

```bash
amp module credential <module> <workload> [--subject S] [--out FILE]
```

- It prints the credential once on stdout (the id and subject go to stderr). With `--out`, it writes the credential to FILE, readable by its owner only; if FILE already holds one it is kept and nothing is minted, so a bootstrap step can run on every start.
- `--subject` names who uses it (default: the workload's name). Tokens carry it as their subject.
- The module must be on (in `amp.yaml` or `AMP_MODULES`). Only a hash of the secret is stored, in `workload_credentials`.
- A module mints its own with `rt.IssueCredential(ctx, modkit.CredentialRequest{Workload, Subject, OrgID})`, for example one per registered runtime, and revokes one with `rt.RevokeCredential`. Revoking refuses the credential's next heartbeat and drops its instances from health; tokens already issued stay valid until they expire.
- A module that keeps a connection open to a service workload, such as a WebSocket, checks the credential the workload presents on it with `rt.CheckIn(ctx, modkit.CheckIn{Credential, Instance, Protocol, Version})`. It returns the workload, and records its instance as seen now, as a heartbeat does, so health shows it; the module calls it when the connection opens and again while it stays open. `modkit.ErrInvalidCredential` is a credential that is unknown, revoked or another module's; `modkit.ErrUnsupportedProtocol` is a protocol the workload doesn't declare; `modkit.ErrInvalidCheckIn` is a check-in with no credential or protocol, or with a space in its instance, protocol or version. The first check-in of an instance is audited (`workload-token:exchange`), and so is a refused one, as a refused heartbeat is; no token is issued.

### Heartbeat

A workload is configured with two things: the heartbeat URL and its credential. Every 10 seconds or so it sends:

```http
POST /api/internal/v1/workloads/heartbeat
{"credential": "<credential>", "instance": "gateway-0", "protocol": "amp-gateway/v1", "version": "1.4.0"}
```

`instance` names the process (default `default`) and `version` is shown in health. A heartbeat is answered with a 15-minute token and the workload's endpoints as absolute URLs:

```json
{
  "token": "eyJ...",
  "tokenType": "Bearer",
  "expiresAt": "2026-11-18T10:15:00Z",
  "module": "ai-gateway",
  "workload": "gateway-controller",
  "endpoints": {
    "rest": "https://amp-api:9243/m/ai-gateway/internal",
    "websocket": "wss://amp-api:9243/m/ai-gateway/internal/ws/gateways/connect"
  }
}
```

- **Endpoints.** A workload builds every URL from `endpoints`, re-reads them on every heartbeat, and reconnects when one changes, so moving a module's internal routes needs no change to the workload. `rest` is present when the module has internal routes; the others are the ones the workload declares. WebSocket endpoints use `wss` (or `ws` for `http`).
- **Base URL.** `INTERNAL_SERVER_PUBLIC_URL` if set (the internal server's counterpart of `SERVER_PUBLIC_URL`, for a proxy in front of it); otherwise the scheme and host the heartbeat arrived on, honouring the first `X-Forwarded-Proto` and `X-Forwarded-Host` when they are valid, as the console's `config.js` does. The core logs the endpoints it gives each new instance.
- **Registry.** Each heartbeat refreshes a `workload_instances` row (credential, instance, protocol, version, last seen). The first heartbeat of an instance is audited (`workload-token:exchange`) before its token is returned; refreshes are not.
- **Refusals.** The body is `{"error": "<code>", "message": "..."}`:

  | Status | `error` | Meaning | The workload |
  |---|---|---|---|
  | 400 | `invalid_request` | No credential or protocol, or a value with spaces | Fix its configuration |
  | 401 | `invalid_credential` | Unknown or revoked credential | Stands by and retries |
  | 401 | `module_inactive` | The module is off on this replica | Stands by and retries |
  | 409 | `unsupported_protocol` | The module doesn't accept this protocol; `protocols` lists what it does | Stops: deploy a matching version |

  Internal routes answer `401 module_inactive` too while the module is off, `401 invalid_token` for a missing or bad token, and `403 insufficient_scope` for a token of another module or without the route's scope.

### Health

```bash
amp module health [<module>]
```

reports each module that is on (or one) as `ok`, `degraded` or `inactive` (off), with its workloads and their connected instances (those that heartbeated or checked in in the last 30 seconds), and the module's own `HealthReporter` detail. A module is `degraded` when a required service has no connected instance. Health is read from the database, so every replica, and the command, agree.

## Connecting to the core

| You need to | Use |
|---|---|
| Refuse or clean up after a delete of an agent, environment, project, LLM provider template, LLM provider or MCP server, atomically | A delete hook |
| React after something happened, where a delay and a retry are fine | An event subscription |
| Offer a service other modules or the core call directly | A capability |
| Read orgs, projects, agents, environments, LLM provider templates, LLM providers, MCP servers or subscription plans | `rt.Core()` |
| Know the default organization | `rt.Core().DefaultOrgID`, never a module setting of your own |
| Use the credential of an LLM provider or MCP server | `rt.Core().ReadCredential`, audited, when you need it |
| Keep a secret value | `rt.Secrets()` |
| Serve your own API | `rt.Handle`, each route an operation of the API spec tagged `x-amp-module` |
| Let your own workloads call you | `rt.HandleInternal`, with the workload declared in the manifest |
| Receive signed deliveries from a sender outside the installation | `rt.HandleWebhook` |
| Run something in the background | `rt.Go` |
| Offer tools to MCP clients | `rt.MCPTool` |

A module must not:

- import the core's packages (`services`, `repositories`, `controllers`, `models`, ...): see [Module boundaries](#module-boundaries) for what it may import (`tests/modules/testmod` and `modules/aigateway` use only `modkit`, `pkg/` and their own packages);
- read or write core tables, or another module's tables; use `rt.Core()`, a capability or an event instead;
- be named after a core permission resource, or declare permissions outside its own namespace;
- do long work in `Start`: it runs on every replica at boot, and the server waits for it.

### The AI Gateway

The `ai-gateway` module runs on this contract alone. What it does as a module, its settings, and how the gateway that ships with Agent Manager registers itself are in [The AI Gateway module](ai-gateway.md).

It imports the core resources a gateway created on its own, as managed rows: LLM provider templates and LLM providers today. The module does not write core tables for them; the core writes them in a unit of work it owns ([Managed resources](#managed-resources)). What it imports, and how an operator takes a row over, is in [Artifacts created on a gateway](ai-gateway.md#artifacts-created-on-a-gateway).

### The observability module

The `observability` module is split as the AI Gateway is: the binary holds only its control part, and its data plane, `amp-observability`, runs outside it and links only `pkg/` and the module's own data-plane packages, never the core or the control part ([Traces](observability.md)). The control part:

- serves `GET /setup` (where agents send spans and where observability-controller is);
- declares observability-controller as a required service workload with the scope `channel`; the collector opens no channel, so it isn't declared, and its Health names it from observability-controller's report;
- keeps one WebSocket per observability-controller instance, which observability-controller opens with its credential at `/api/internal/v1/ws/observability/connect` ([The channel to amp-api](observability.md#the-channel-to-amp-api)); each message for the data plane waits in the module's own table until it is confirmed;
- writes an `agent.deleted` message on `agent.deleted`, which observability-controller handles as the store's cleaner login;
- serves `POST /observability/agents/{agentName}/span-key` and provides `observability.span-keys/v1` and `observability.gateway-keys/v1`: each key writes a row for the waiting call in its own table and asks observability-controller, which alone signs span keys and gateway keys, with a `key.sign` message; observability-controller signs the key and answers with it sealed to the waiting call (`key.signed`); a gateway key cancel is a `key.cancel` message, which waits in the module's table, also while observability-controller is away, until observability-controller confirms it;
- keeps observability-controller's last report, a `health.report` message on the channel, and shows the newest in its Health, with whether the channel is open;
- owns the evaluation settings: custom evaluators, monitors and the judge connection, in its own tables and the module's secret store, with their own permissions and audit actions ([Evaluation settings](observability.md#evaluation-settings)). Each change is written as a `setting.changed` message in the same transaction, and the full copy observability-controller gets when it connects holds them all. Nothing in the control part runs a monitor: observability-controller schedules and keeps the runs in [its own database](observability.md#observability-controllers-own-database) and serves them itself, and the control part has no run routes. A deleted agent's monitors are deleted in the agent's delete, by a finalize hook, also while the module is off;
- keeps the newest `run.report` of each monitor, which observability-controller sends when a run ends, and shows it as the monitor's `latestRun`;
- serves a monitor run's rerun, audited as `monitor:rerun`, and passes it to observability-controller as a `run.rerun` message.

It opens no store and holds no store setting or password: its settings are `otlp_endpoint`, `controller_url` and `gateway_otlp_endpoint`. A test fails the build if `cmd/amp` or `cmd/amp-core` links the trace store, observability-controller or the data plane's init, or if `cmd/amp-observability` links the control part or the core.

No other module reads traces. Evaluation is part of this module: observability-controller reads the traces a monitor run scores itself and hands them to the evaluation runners. observability-controller accepts only user tokens on its read API, and no `traces.read/v1` capability is built.

### Modules and vaults

Modules and vaults are separate extension points. A module is a feature: it is compiled in through `modkit.Register` and turned on in the modules list, and it reaches secrets only through `rt.Secrets()`. A vault is infrastructure: it decides where secret values are stored for the core and every module, is compiled in with `vault.Register`, and is chosen once at boot by `SECRET_VAULT_PROVIDER` (readers by `SECRET_VAULT_READERS`), reading its own settings from the environment. A module never picks or implements a vault, and switching vaults needs no module change.

## Module boundaries

A module talks to the core only through the contract. The import rules make that checkable: anything a module can import either is the contract or cannot reach the core's internals.

### What a module may import

| Import | Why it is allowed |
|---|---|
| `modkit` and `modkit/contracts/...` | The contract: the Runtime, the manifest types and the capability interfaces. |
| `pkg/...` | Leaf libraries with no domain and no state (below). |
| Its own packages (`modules/<name>/...`) | The module's code. |
| The standard library and third-party modules in `go.mod` | |

Everything else under `agent-manager-service/` is the core (`services`, `repositories`, `controllers`, `models`, `utils`, `config`, `db`, `middleware`, `audit`, `rbac`, ...) and is off limits. Another module's packages are off limits as well; use its capability. The `depguard` linter (`agent-manager-service/.github/linters/.golangci.yaml`) refuses a core import in a module's non-test files (it does not catch an import of another module's packages; review does); module tests and the gateway's test helpers (`gwtest`) are exempt.

### Leaf libraries (`pkg/`)

`agent-manager-service/pkg/` holds code that the core and modules both need and that has nothing to do with AMP's domain:

| Package | What it is |
|---|---|
| `pkg/httpx` | JSON success and error responses, `ValidationError`, the classification errors (`ErrInvalidInput`, `ErrNotFound`, ...), the generic error codes, and `ClientIP` (the caller's address, leftmost `X-Forwarded-For` hop). |
| `pkg/aesgcm` | `Encrypt` and `Decrypt` bytes with AES-256-GCM under a 32-byte key you pass in. |
| `pkg/dbx` | Portable SQL helpers on a `*gorm.DB` you pass in: `InsertIfAbsent`, `Upsert`, `ClaimRows`, `TryLock` (a lease row in a table you name, such as your module's own `mod_<module>_locks`), `LockRow(s)`, keyset pages (`After`), `Chunks`, `JSON`, `Now`. |
| `pkg/dberr` | Classifies driver errors (duplicate key, foreign key, ...) the same way on SQLite, PostgreSQL and SQL Server. |
| `pkg/sqlitedialect` | The GORM SQLite dialect the core opens databases with. |
| `pkg/ssrf` | Checks that an outbound URL points at a public host, and `ErrInvalidURL`. |
| `pkg/oidc` | Fetches an OpenID Connect discovery document (issuer, JWKS, token and registration endpoints) through `pkg/ssrf`. |
| `pkg/initfiles` | Writes `amp init` files: only when they change, generated once and kept, handed to a `uid:gid`. |
| `pkg/logger` | The request-scoped `slog` logger and the correlation id carried in the context. |

A package belongs in `pkg/` only if all of these hold:

- **It imports no core package.** Only the standard library, third-party modules and other `pkg/` packages.
- **It holds no global state.** No database handle, no configuration read, no registry: it works on what the caller passes in (`pkg/dbx` takes the `*gorm.DB`, it never opens one).
- **It knows nothing about AMP's domain.** No agents, projects, permissions or audit records. A helper that needs those is a core service, and a module reaches it through a capability.

The proof of concept allows modules to import only `modkit`. `pkg/` is a deliberate extension of that rule: its packages cannot reach into the core's data or services, so importing them cannot bypass the contract, while copying them into every module would let the copies drift and versioning them as contract would freeze helpers that change freely. If a helper fails one of the three tests above, it is not a `pkg/` library.

### Reaching the core

A module reaches core data and services in one of three ways:

| Use | For | Example |
|---|---|---|
| `rt.Core()` | Reading core resources (organizations, projects, agents, environments, LLM provider templates, LLM providers and MCP servers), the credential an LLM provider or MCP server names (`ReadCredential`, audited) and the few core writes a module needs inside a hook (`LockAgent`, `EnsureOrg`). It is org-scoped: every call names the organization, and another organization's resource is not found. | The gateway resolves an agent's name with `GetAgent`, and reads a provider's upstream and credential when a gateway pulls the provider. |
| A capability | A core or module service with behaviour behind it, versioned so it can change without breaking its users. | The gateway's agent-identity pages manage roles and groups through `identity.directory/v1`. |
| `rt.DB()` | The module's own tables (`mod_<name>_*`), never the core's or another module's. | The gateway's repositories. |

Add a capability when a module needs the core (or another module) to *do* something, or to read something `Core()` does not offer. Add a `pkg/` library only for code with no domain and no state that both sides would otherwise copy. If you are unsure, it is a capability: a `pkg/` package can never reach core data, so it cannot replace one.

Capabilities today:

| Capability | Version | Provider | Methods | Consumers |
|---|---|---|---|---|
| `identity.directory/v1` (`modkit/contracts/identityv1`) | 1 | the core | `For(org, environment)` opens an environment's directory; the client lists, gets, creates, updates and deletes groups and roles, changes group members, role permissions and role assignments, and ensures or removes MCP resource servers. `ListProvisionedAgents(org, environment)` lists the agents the core provisions identities for there, from the core's own records. In AMP 2.x only the default environment has one (the platform ThunderID); any other answers `ErrNotProvisioned`. With file sign-in there is no identity provider, so every environment answers `ErrNotProvisioned` and no agent has an identity; the capability is still offered, as modules require it. | `ai-gateway` (agent-identity pages, MCP proxy scopes) |
| `notifications/v1` (`modkit/contracts/notifyv1`) | 1 | the core | `Notify(ctx, tx, n)` sends a module's event to the organization's notification channels it names (event destinations, by handle), through the core's outbox and event dispatcher, in the caller's transaction; handles that don't exist or aren't available to the project are skipped. `Unusable(ctx, org, project, handles)` lists the handles that are missing or not available to the project, for a module to refuse them. The event goes only to those channels, not to webhook subscriptions. | `ai-gateway` (budget warnings), `observability` (monitor alerts) |
| `mcp.probe/v1` (`modkit/contracts/mcpprobev1`) | 1 | the core | `Probe(org, url, header, value)` asks an MCP server for its tools, prompts and resources (each a JSON array) and the MCP versions it supports, as the console's fetch-server-info does: a URL that is not publicly reachable is refused, the calls take at most 20 seconds, and an organization runs at most four probes at once on each replica. | `ai-gateway` (the tools, prompts and resources of an imported organization MCP server) |
| `subscription.plans/v1` (`modkit/contracts/subplanv1`) | 1 | `ai-hub` | `ListPlans(org)` and `GetPlan(org, id)`: the core's plans (read through `rt.Core()`), deprecated ones included (`Deprecated`), with their conditions and the single throttle limit older gateways read. `ListSubscriptions(org, kind, handle)` and `GetSubscription(org, id)`: subscriptions to an artifact (an MCP proxy, kind `Mcp`), with their keys. `SubscribedPlanIDs(org, kind, handles)`: the plans a subscription to those artifacts is on, without reading any key. The contract also declares `SubscriptionChangedEvent` (`ai-hub.subscription_changed`), published with a `SubscriptionChange` | `ai-gateway`: the subscriptions, and the plans they are on, that its controllers pull on connect, and, on the subscription change event it subscribes to, what it pushes to the organization's gateways: the subscription's plan, then the subscription. A plan change alone is not pushed. It refuses to add a deprecated plan to an MCP proxy. Each module looks the other up when it needs it. |
| `subscription.plan-offers/v1` (`modkit/contracts/subplanv1`, `Offers`) | 1 | `ai-gateway` | An `OfferCounter`: how many MCP proxies of an organization offer a plan | The core: reports it as the plan's usage; with the gateway off, nothing offers plans |
| `subscription.plan-subscriptions/v1` (`modkit/contracts/subplanv1`, `Subscriptions`) | 1 | `ai-hub` | A `SubscriptionCounter`: how many subscriptions are on a plan, read in the caller's transaction when it passes one | The core: reports it as the plan's usage, and keeps a plan with subscriptions from changing its name, conditions or expiry; with the AI Hub off, no subscriptions are counted |
| `mcp.catalog/v1` (`modkit/contracts/mcpcatalogv1`) | 1 | `ai-gateway` | `Describe(org, handle)`: an organization MCP proxy as it is served: its name, version, description, gateway URL and offered plans. `ErrNotDeployed` comes with the proxy, without a URL, when it is not deployed. The contract also declares the topic `ProxyDeleted` (`ai-gateway.mcp_proxy_deleted`), published in the transaction that deletes a proxy | `ai-hub`: publishes MCP proxies to API portals (501 `module_disabled`, naming `ai-gateway`, while the gateway is off) and, on `ProxyDeleted`, removes the proxy's drafts and listing records |
| `agent.catalog/v1` (`modkit/contracts/agentcatalogv1`) | 1 | `ai-gateway` | `Describe(org, project, name)`: an A2A agent as developers reach it: through the gateway when it serves the agent (its gateway URL, card URL and the card as the gateway serves it), else directly (`Direct`, its own card URL and card; its URL is the first interface URL the card lists, else an A2A 0.x card's top-level `url`, and empty when the card has neither). `ErrNotA2A` for an agent that isn't external (only external agents for now); `ErrCardNotReady` (card URL, and the URL through the gateway; no card) while the card is being fetched; `ErrCardFailed` (the same) when fetching it failed for good; `ErrNotExposed` (no URLs, no card) when no one can reach it: the gateway doesn't serve it and it has no card URL, or it has an A2A proxy but the environment has no ingress gateway with a host yet | `ai-hub`: offers the agent's URLs and card to the console, which fills a new listing and saves the card it shows (`GET /agents/{agentName}/publications`, `cardStatus` `READY`, `NOT_READY`, `FAILED` or `NOT_EXPOSED`), and publishes A2A agents to API portals (501 `module_disabled`, naming `ai-gateway`, while the gateway is off). It removes a deleted agent's drafts and listing records in a delete hook (`Finalize` on `ResourceAgent`) |
| `observability.span-keys/v1` (`modkit/contracts/spankeyv1`) | 1 | `observability` | `AgentKey(ctx, req)`: a span key for one agent of the caller's organization, named by its ID (the module looks up its handle), signed by the observability data plane, which the collector accepts with the agent's spans. `ErrNoAnswer` when the data plane doesn't return it in time, `ErrBusy` when too many of the organization's requests wait, `ErrNotFound` for an unknown organization or an agent not in the project, `ErrInvalid` for a lifetime out of range | the core's MCP tool `create_external_agent`, which waits 5 seconds and returns the agent without a key when none comes; with the module off there is none, and the tool creates the agent with no key |
| `observability.gateway-keys/v1` (`modkit/contracts/spankeyv1`, `GatewayKeys`) | 1 | `observability` | `GatewayKey(ctx, req)`: a gateway key for one gateway, named by its organization's and its own ID, which the caller takes from the gateway's row; the data plane signs it with a key pair of its own and serves its public half at the keys URL, and the key's ID is the one a cancel names. `CancelGatewayKeys(ctx, tx, c)` queues the cancel of one key, or of all the gateway's keys, in the caller's transaction; it waits until the data plane takes it, also while the data plane is down. The same errors as `observability.span-keys/v1` | `ai-gateway`: makes, lists and cancels gateway keys on its `/gateways/{gatewayID}/gateway-keys` routes (while it is off, making or cancelling a key answers 501 `module_disabled`, naming `observability`, and listing still answers), cancels a deleted gateway's keys, and writes the registered gateway's key file; with the module off it makes none and the gateway sends no spans |

## Testing

- **Unit tests** for the module's own logic, with no database. The host's boot (starting the modules that are on, refusing unknown ones, start errors) is covered in `internal/modhost`; you don't need to repeat it.
- **Integration tests** in the style of `tests/module_contract_test.go` (`TestModuleContract`): build a host with `modhost.NewWith(db, driver, log, []modkit.Module{...})` so the test binary stands in for a distribution, then check what your module changes over the real API: routes that answer only while the module is on (`tests/module_disabled_test.go` checks the `501` an off module's operation answers), permissions 403 and 200, hooks refusing and writing, events delivered after commit, capabilities found. Run them on both databases: `make test-integration` uses SQLite, and `DB_DRIVER=postgres make test-integration` uses the server in `.env.test`.
- **Invariant tests** in `api/` walk every route and permission of the modules they list: every route is authorized (`route_authz_invariant_test.go`), every mutating route is audited (`audit_coverage_test.go`, and for module routes `module_routes_invariant_test.go`, which also checks that each action is declared), every permission has one owner and reaches roles and ThunderID (`permission_owner_invariant_test.go`), a module's routes are exactly its tagged operations of the API spec (`Test<Module>SpecMatchesRoutes`), and no core route is tagged (`TestNoCoreRouteIsTagged`). For a new module, blank-import it in `api/route_authz_invariant_test.go` and `api/permission_owner_invariant_test.go`, add its route package to `routePackages` (and its permission package to `modulePermissionPackages`), and add `Test<Module>RoutesAreAudited` and `Test<Module>SpecMatchesRoutes` to `api/module_routes_invariant_test.go`. A module whose routes name its manifest's permissions by short name, with no permission package, as the AI Hub's do, goes in `manifestOnlyModules` in `api/permission_owner_invariant_test.go` instead of `routePackages` and `modulePermissionPackages`, and adds a `Test<Module>PermissionsGateRoutes` like `TestAIHubPermissionsGateRoutes`, which checks that every route names one of the module's permissions and every permission gates a route. If it calls `rt.Track`, add its packages to `routeDirs` in `middleware/growthanalytics/taxonomy_test.go` and its features to `taxonomy.yaml`. They run in `make test-unit`; `make security-test-static` at the repository root runs the authorization ones alone.
- **Smoke tests** against a running stack: `make up` then `make smoke`, and `make up-core` then `make smoke-core` (`deployments/compose/scripts/smoke.sh amp|amp-core`); `smoke.sh amp-off` checks the full stack with every module off. The checks name the gateway's routes, so add checks for a new module's routes. Run both whenever a change touches the line between the core and a module.

## API spec

A module's operations are part of the one API spec, `docs/api_v1_openapi.yaml`, beside the core's, each tagged `x-amp-module: <name>`, with paths relative to `/api/v1`. `make spec` generates the whole spec into one package, `pkg/apiv1`, which the core and every module import, and writes `pkg/apiv1/operations_gen.go`: every operation with its module, and every webhook event type. A schema the module shares with the core is the core's; one that differs takes the module's name as a prefix (`GatewayDocumentMetadata`).

- Invariant tests check that a module's routes are exactly its tagged operations (`Test<Module>SpecMatchesRoutes`), that no core route is tagged (`TestNoCoreRouteIsTagged`), and that every tag names a module the server is built with (`TestSpecTagsOnlyKnownModules`).
- Its internal (workload) routes are not in the spec.
- A test-only module (`testmod`) keeps its own document, `api/openapi.yaml`, which the same check reads; its operations are not in the API spec.

### Document metadata

Every document, the core's and a module's, has the same `metadata`: only standard fields (`name`, `uid`, `creationTimestamp`, `annotations`). A project-scoped document (an `Agent`, an agent's model or MCP config, an `LlmProxy`) names its project in the `ai-control-plane.choreolabs.com/project-id` annotation, whose value is the project's handle. A document that lives under an agent (an agent's model or MCP config, `AgentModelConfig` and `AgentMcpConfig`) also names its agent in the `ai-control-plane.choreolabs.com/agent` annotation, whose value is the agent's handle: its `metadata.name` and the `agentName` in the route, not its display name. Both are required on such a document and must match the project and agent the route names. The key is not `agent-id`, as that would read as the agent's UUID (`metadata.uid`). Server-set facts such as `createdBy` and `updateTimestamp` go in `status`, not in `metadata`.

`modkit` holds the helpers because the core and the modules share this shape:

- `modkit.AnnotationProjectID`, `modkit.ProjectOf(annotations)` and `modkit.ProjectAnnotations(project)` for the project annotation;
- `modkit.AnnotationAgent`, `modkit.AgentOf(annotations)` and `modkit.AgentAnnotations(project, agent)` for an agent-scoped document, whose annotations name both;
- `modkit.CheckAnnotations(annotations)` and `modkit.CheckAgentAnnotations(annotations, project, agent)` to check a document when you decode it.

Nothing stores annotations other than these, so a create or update that sends another is refused with a 400 rather than accepted and dropped. Use `CheckAnnotations` for a document that does not live under an agent: it accepts only the project annotation, and refuses the agent one. Use `CheckAgentAnnotations` for one that does: it requires the project annotation to name `project` and the agent annotation to name `agent`, the handles from the route, and accepts nothing else. A module decides which of the two its kinds use, not which keys they accept: the keys are the contract's.

## Console UI

The console's pages live in UI modules under `console/workspaces/ui-modules/<module>/`, one package per page under `pages/<feature>/`. UI modules are named for the product area and need not match the backend module (the gateway's pages are in `ai-gateway`). To add pages:

1. Create the page package and its `plugin.ts`, list it in the UI module's `src/index.ts`, and, for a new UI module, add it to `builtinModules` in `console/workspaces/core-ui/src/plugins/builtinModules.ts`. [console/AGENTS.md](../../console/AGENTS.md) has the recipe.
2. Set the UI module's `serverModule` to the backend module whose operations its pages call (`agent-identity` names `ai-gateway`, `ai-observability` names `observability`).

The console owns its page list. It reads `GET /api/v1/config`, whose `modules` lists the modules that are on, and runs a UI module's pages while its `serverModule` is listed; otherwise its pages show locked to users whose activation hook passes, saying which module to turn on. `acp-core` is always on. A tab open across a restart that turned a module off meets `501 module_disabled`, which the console shows as a feature that is off.

## Operating modules

The modules that are on are listed in `amp.yaml`; the server reads the list at boot:

```yaml
modules:
  - widgets
  - name: reports
    config:
      retention_days: 30   # rt.Config("retention_days"), or MODULE_REPORTS_RETENTION_DAYS
```

- A listed module is on; one that isn't listed is off. An entry is a name, or `name` with the module's `config`.
- No `modules:` key, or one whose entries are all commented out, means the distribution's defaults. `modules: []` turns every module off.
- `AMP_MODULES` overrides the list: `AMP_MODULES=widgets,reports`, or `AMP_MODULES=none` for the empty set. The Compose stack sets it from `COMPOSE_PROFILES` in `.env` (`ai-gateway` and the optional modules it names, unless `.env` sets `AMP_MODULES` itself), so there you choose modules with `COMPOSE_PROFILES`, and `amp.yaml`'s list only carries their settings.
- Listing one of the product's modules that the binary doesn't have (`ai-gateway` in `amp-core`) leaves it off, with a warning at boot; a name that is no module stops the server.
- Changing the list takes a restart. During a rolling restart, replicas may briefly differ.

```bash
amp module list                       # NAME ON DESCRIPTION, from amp.yaml or AMP_MODULES
amp module credential <name> <workload> [--subject S] [--out FILE]
amp module health [<name>]
```

In the Compose stack, run them in the API container (for example `docker compose exec amp-api amp module list`). They read the same `amp.yaml`, which may differ from a running server's until it restarts.

When a module is off:

- its operations answer 501 `module_disabled` (its fixed internal paths answer 404; its internal routes and its workloads' heartbeats answer `401 module_inactive`, so workloads stand by), and its event handlers and capabilities don't run;
- it runs no workers and its MCP tools are not on `/mcp`;
- capability lookups fail (a core feature that needs it answers 400 naming the capability);
- its console pages show locked;
- what it declares is still registered: its permissions (in file sign-in roles and the console's sign-in scopes), its audit actions and its webhook event types, so roles, scopes and subscriptions don't change with `amp.yaml`;
- its delete hooks still run;
- its tables and data stay; turning it on again is a restart and picks up where it left off.

## Beyond the proof of concept

The contract follows the public proof of concept, [a5anka/amp-modular-poc](https://github.com/a5anka/amp-modular-poc). The tables below list what is built here that the proof of concept does not have, or does differently, and why. Each entry is described in full in the section it links to. When you add to the contract or change a rule, add a row here in the same change.

### Additions to the contract

| Addition | Why |
| --- | --- |
| [`Manifest.DisplayName`, `Permission.DisplayName`](#the-manifest) | ThunderID shows permissions to administrators, and a readable name is needed there. |
| [`Manifest.AuditActions`](#route-options) and the route options `modkit.Audit`, `AuditCoalesce` | Every core route is audited under a declared action; module routes keep that rule, and machine-polled routes need coalescing. |
| [`AuditAction.Details`, `modkit.AuditResource`, `AuditDetail`](#audit-records) | A module's records say what was acted on and how, as the core's do; declaring each key with its kind keeps redaction working for module records. |
| [`modkit.AuditEnvironment`](#audit-records) | The gateway's agent routes carry no environment in the path and act on the default one; without it their records name no environment, and reports filtered by environment miss them. |
| [Route option `modkit.AuditFailClosed`](#route-options) | Routes that mint or revoke credentials a runtime receives must not run unrecorded; the core writes the intent record because only it holds the recorder. |
| [`modkit.AuditInternalCaller`](#fixed-internal-paths) | `HandleInternalAt` and `HandleWebhook` routes authenticate their callers themselves, so only the handler can name the caller or report a refused credential. |
| [`x-amp-module`, `x-amp-event` in the API spec](#api-spec) | One spec describes the whole API, modules included; an off module's operations answer 501; webhook types are declared once, on the operation that raises them, and listed whether their module is on or off. |
| Route options [`AlsoRequires`, `AnyPermission`, `PlatformAdmin`](#route-options) | Some gateway routes need several permissions, one of several, or the platform-admin organization; one permission per route could not express them. |
| Route option [`AllowOrgOverride`](#route-options) | A deployment's control plane lists gateways on a tenant's behalf. The core already lets its own routes opt into the org override; the gateway did the same inside its handlers, which bypassed the core's checks (a path naming an organization must name the target, a refused override is a 403) and its audit record. |
| [`Runtime.Go`](#background-workers) | Modules need workers (reconcilers, sweepers) that start and stop with the module on every replica. |
| [`Runtime.MCPTool`](#mcp-tools) | Modules contribute tools to the core's `/mcp` server, authorized and audited like core tools. |
| [`Runtime.Secrets`](#data) | Modules keep secret values sealed by the core's vault without their own key handling. |
| [`Module.DeleteHooks`](#hooks) and [`Manifest.Subscribes`](#events) | A module that is off still keeps its rows consistent with core deletes, and gets the events raised meanwhile once it is on again. |
| [Typed capabilities](#capabilities) (`modkit.Cap`) | A provider or consumer that uses the wrong interface doesn't compile; consumers look providers up when they need them, so modules start in any order. |
| [`Runtime.Config`](#data) | A module reads its own settings (its entry in `amp.yaml`, or `MODULE_<NAME>_<KEY>`) instead of the core's configuration. |
| [`modkit.EventEnvironment`, `EventData`](#events) | A route's webhook event takes its environment from the path; a module route that names it by id or in the body sets it, and adds fields the response does not carry (an API key's name, never the key), as core handlers do. |
| [`modkit.EmitAlso`](#events) | An operation declares one event in the spec; a module route whose change is sometimes also a second event (an update that changes placement) raises it from the handler, after the response, instead of declaring a second route. |
| [`Runtime.PublishTx`](#events) | An event written in the module's own transaction is delivered only if that transaction commits. |
| [`Runtime.Track`](#routes) | The core reports feature usage per route; module routes report theirs the same way. It does nothing when reporting is off. |
| [`Runtime.IssueCredential`, `RevokeCredential`](#credentials) | A module mints workload credentials for the runtimes it registers itself, not only through `amp module credential`. |
| [`Runtime.HandleWebhook`](#webhooks) | A module receives signed deliveries from a sender outside the installation (the AI Hub's developer portal webhook), which can't present a workload token. |
| [`Runtime.HandleInternalAt`](#fixed-internal-paths) | A route at a fixed `/api/internal/v1` path that authenticates its own callers. The observability module's WebSocket channel is a lasting use. The AI Gateway's is time-boxed: it keeps its released controllers working on their fixed paths until they can register as workloads (#2493). A test lists the modules allowed to call it. |
| [`Runtime.CheckIn`](#credentials) | A module that keeps a WebSocket open to its service workload checks the workload's credential itself when the connection opens, with no heartbeat beside it (the observability module's channel). |
| [Wider `CoreAPI`](#data): organizations, projects and environments, lookups by name, LLM provider templates, LLM providers and MCP servers, `ReadCredential`, `LockAgent`, `EnsureOrg` | The proof of concept reads agents only; the gateway addresses projects, agents and environments by name, serves the core's LLM providers and MCP servers with their upstreams and credentials, and must lock an agent or create an organization. |
| [`modkit.OrgID(ctx)`](#routes); `OrgID` on `HookRequest`, `Event` and `TokenRequest` | AMP 2.x is multi-organization, so every call and event is org-scoped. |
| `Event` gains `ID` and `Subject`; the PoC's `AgentCreated` payload type is gone | Handlers dedupe on `ID`, since delivery is at least once; `Subject` names what the event is about. |
| [`modkit.CheckName`](#the-manifest) | Names are at most 24 characters and may not give overlapping `mod_` table prefixes; the PoC only rejects duplicates. |
| [`HookRequest.Tx`, project hooks](#hooks) | A module cleans up its rows of a deleted resource in the core's transaction, and can refuse or clean up a project delete. |
| [`modkit.Reject`, `modkit.Error`](#hooks) | A hook refusal reaches the caller as a 400 or a chosen status with a message, not a 500. |
| [`WorkloadSpec.Endpoints`](#workloads) and endpoints in the heartbeat response | A workload learns every URL from its heartbeat, so it holds no module paths and follows a module's internal API when it moves. |
| [`modkit.InitComponent`](#optional-interfaces) | A module writes its own `amp init` files (the gateway's registration token). |
| [A workload checks core-signed tokens itself, offline](observability.md#rotating-agent-managers-signing-key), against the core's public keys (`/auth/external/jwks.json`), which it downloads every 5 minutes and keeps in memory; it refuses an unknown key without fetching | observability-controller checks a user token on every request without calling amp, and no request makes it fetch keys. |
| [A module's data plane as its own binary under `cmd/`](#the-observability-module) (`cmd/amp-observability`), linking only `pkg/` and the module's data-plane packages, kept out of `cmd/amp` and `cmd/amp-core` by a test | Span content never passes through amp-api, so a data plane can run in the customer's network. The PoC's precedent: `cmd/amp-eval-worker`, a workload binary outside the core. |
| [The trial organization exists at `Start`](#start-and-the-runtime) | AMP 2.x is multi-organization and sets organizations up on first use; a module that seeds rows for the trial organization (the gateway's bundled gateway) needs it to exist before its routes are mounted. |
| [Distribution default modules](#what-a-module-is) | A full install runs the AI Gateway without an operator step; an install's own modules list replaces the defaults. |
| [Document metadata helpers](#document-metadata): `AnnotationProjectID`, `AnnotationAgent`, `ProjectOf`, `AgentOf`, `ProjectAnnotations`, `AgentAnnotations`, `CheckAnnotations`, `CheckAgentAnnotations` | The core and the modules share one document shape. The contract owns which annotations a document may carry and how an agent-scoped one is checked, so every module refuses the same keys and reports the same errors. |
| [Core capabilities](#capabilities) (`identity.directory/v1`, `notifications/v1`, `mcp.probe/v1`) | A module reaches a core service through a versioned contract instead of a core import. The proof of concept has only module-to-module capabilities. |
| [`Manifest.Manages`, `CoreAPI.Managed`, `modkit/contracts/managedv1`](#managed-resources) | A module that imports core resources from an outside system, such as the AI Gateway importing what a gateway created on its own, must not write core tables. The core writes them in a unit of work it owns, so the core row and the module's rows commit together. |

### Differences in shape or rules

| Difference | Why |
| --- | --- |
| [`modkit.Principal`](#routes) has `User` and `ClientID` and no `Role` | AMP 2.x grants scopes, not one role; `rt.Can` answers permission questions. |
| [`WorkloadSpec`](#workloads) has no `Isolation` or `Egress` | No AMP 2.x workload needs them yet. |
| The PoC's `Workload`/`Service`/`Job` are `WorkloadSpec`/`WorkloadService`/`WorkloadJob`; its `Claims`/`ClaimsFrom` are `modkit.Workload`/`WorkloadFrom` (`Name`, `Instance`, `OrgID`) | The workload a token belongs to is what handlers need; scopes are checked by the host. |
| [`Runtime.DB()`](#data) is a `*gorm.DB` on SQLite, PostgreSQL and SQL Server, with migrations written as YAML and rendered per database ([Migrations](#migrations)) | AMP 2.x runs on all three databases; the PoC is PostgreSQL only (`*pgxpool.Pool`). |
| `modkit.Agent` adds `OrgID`, `ProjectID`, `ProjectName` and `Provisioning`, and drops `Description` | Hooks and lookups need the agent's place and how it is provisioned. |
| The PoC's `DevWorkloads`/`DevEnv` and `WriteJSON`/`WriteError` are not carried over | There is no dev workload runner; handlers use `pkg/httpx`. |
| [Workload tokens](#heartbeat) are RS256 with the core's agent-token key, not EdDSA | The runtimes already trust that key. |
| [Modules may import `pkg/`](#leaf-libraries-pkg) as well as `modkit` | `pkg/` holds domain-free libraries with no core imports and no state, so they cannot bypass the contract; copying them into every module would let them drift. |
| [The import rule](#what-a-module-may-import) applies to non-test files only | Module tests may use the core's test harnesses (`db/dbtest`, `internal/modhost`). |
| [The AI Gateway offers no environment attach](ai-gateway.md#where-the-gateway-stands) on `environment.created` | AMP 2.x has one environment per organization, created with it, and a gateway serves one environment, so there is nothing to offer; revisit with more environments. |
| Module permissions and audit actions are both `<resource>:<action>` in snake_case under the module's namespace (`ai_gateway:llm_provider_gateway:read`, `ai_gateway:api_key:rotate`) | Scopes follow one colon path, `amp:<namespace>:<resource>:<action>`, rendered as nested ThunderID resources; a route's audit action reads the same as its scope, and one form means one set of prefixes per module in audit queries. |
| [A refusal only the module can check](#audit-records) (the gateway's environment tier) is recorded on the route's own record, as a denial with `reason` and `missingScope`, not as a separate `authz:deny` record | The route's record already carries the caller and the outcome; a second record would need the core's audit package in the module. |
| [Module records take the project from the path or the `project` query parameter, and the environment from the path or the `environment` query parameter](#audit-records) | Handlers name only what they acted on; the request already says where. Migrated routes name the project in the query parameter instead of `{projName}`, so the core reads both. |
| Module routes never treat a permission as an "axis": the route's own permission names its action, and `AlsoRequires` permissions never do | The core's axis-permission registry existed only for the gateway's environment tier, which `AlsoRequires` now expresses. |
| Module secrets use owner kind `mod:<module>` in the core's `secrets` table | No schema change is needed. |
| Internal routes answer 404 for a wrong method, not 405 | Module internal routes are mounted per path and method, and only while the module is on. |
| No REST endpoint mints workload credentials | Credentials come from `amp module credential` (operators) or `rt.IssueCredential` (the module itself); nothing else needs one yet. |
| [observability-controller](#the-observability-module) runs only as its own container, also in AMP 2.x | Running it inside amp would link the trace store into amp, which this design keeps out (the boundary test). Later, AMP 2.x could colocate it with a binary that links both and starts observability-controller, as `amp-observability serve` does, with `rt.Go`; the test covers only `cmd/amp` and `cmd/amp-core`. |

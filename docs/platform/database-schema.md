# ACP database schema

Status: in progress, development preview. Areas are added as they are agreed.

Diagrams: [data model](data-model.png) ([HTML](data-model.html)) and [architecture](architecture.png) ([draw.io](architecture.drawio)). See [README](README.md) for how to edit them.

## Intent

ACP is a version of Choreo Agent Manager that runs anywhere, with no OpenChoreo. Environments stay in the schema but are internal: each org has one `default` environment that users never see. Its own database is the only source of truth for everything the control plane manages.

## Decisions that shape the schema

- ACP only connects external agents. Agent runtime (builds, deployments, env vars, resources, git credentials, agent kinds) are deferred; if they come back, they come as modules with their own tables. Evaluation's settings (evaluators, monitors and the judge connection) are the observability module's tables; its runs and scores are kept by the observability data plane, not in this database. A monitor's alert rules are in the module's tables too, and its alerts go out through the core's notifications.
- The schema is split between the core and modules (see [Modules](#modules)). The core owns tenancy, agents, identity, secrets, events, audit and the module host's own tables. A module's tables are named `mod_<module>_<table>` and come from the module's own migrations. The AI Gateway's 40 tables are listed under [Gateway module tables](#gateway-module-tables), the AI Hub's seven under [AI Hub module tables](#ai-hub-module-tables) and the observability module's eleven under [Observability module tables](#observability-module-tables); `acp-core` (no modules) doesn't have them.
- Multi-tenant, with the organization taken from the caller's token. No table holds organizations: every tenant-owned row carries its `org_id`, and an organization exists in the database through its `default` environment, created on its first request.
- Environments are kept for a later version but hidden in ACP. Every org gets one `default` environment. ACP's API and console never show or accept an environment; the service always uses the org's default. Tables that are per-environment today keep an `environment_id`, so adding more environments later needs no table changes. No deployment pipeline or promotion.
- Console login is file-based to start with: a default username and password belong to a trial org (`DEFAULT_ORG_OU_ID`); connecting an identity provider starts in the provider's own org, and the trial org's rows stay behind under its id; a file maps scopes to roles (admin, developer). No users, roles or scopes tables. Tables refer to users by username.
- Thunder ships with ACP. With an identity provider (`auth.mode: idp`) it gives every external agent its agent ID; with file sign-in agent identities are not provisioned. Thunder keeps its own separate database; ours stores only IDs returned by Thunder's API.
- Gateways belong to an org, with no limit per org, and are managed by the `ai-gateway` module. With `acp`, the trial org's bundled gateway is running out of the box; users add more (managed or self-hosted).
- Secrets live in our database, encrypted. Production can plug in an external vault.
- Audit log (console actions) and console usage tracking are stored in our database.
- Traces are kept by the observability module in its own trace store (ClickHouse), outside this database; this database holds only that module's waiting messages for its data planes, the planes organizations connect, store health reports and evaluation settings (evaluators, monitors and judge connections). Runtime logs, build logs and metrics are not stored.
- Databases: SQLite ships with ACP and holds everything. Production uses PostgreSQL 18, or SQL Server 2025 with SQL Server 2022 as the oldest supported version. Oracle is planned (wso2/agent-manager#2906).

## Database rules

### Column types

| Logical type | SQLite | PostgreSQL 18 | SQL Server 2022 and later |
|---|---|---|---|
| ID (UUID v7 from the app) | TEXT | UUID | NCHAR(36) |
| Short text (n characters) | TEXT | VARCHAR(n) | NVARCHAR(2n) (MAX over 4000) with a check of n characters; NVARCHAR(n) in a key that would not fit SQL Server's key limit widened |
| Long text | TEXT | TEXT | NVARCHAR(MAX) |
| JSON | TEXT + json_valid check | JSONB | NVARCHAR(MAX) + `ISJSON(col, VALUE)` check |
| Yes/no | INTEGER 0/1 | BOOLEAN | BIT |
| Whole number | INTEGER | INTEGER / BIGINT | INT / BIGINT |
| Time (UTC) | TIMESTAMP (stored as ISO 8601 text) | TIMESTAMPTZ | DATETIMEOFFSET(6) |
| Binary | BLOB | BYTEA | VARBINARY(MAX) |

On SQL Server, IDs and text are `NCHAR`/`NVARCHAR` and times `DATETIMEOFFSET`, because the driver sends Go strings as `NVARCHAR` and times as `DATETIMEOFFSET`: a column of another type is converted to compare, which loses its index seek. Every text column there is `COLLATE Latin1_General_100_BIN2` (rule 9). `NVARCHAR(n)` holds n UTF-16 units, and a character outside the Basic Multilingual Plane (an emoji) takes two, so a text column has room for two a character and a check, `LEN(CONCAT(CAST(col AS NVARCHAR(MAX)), N'.') COLLATE Latin1_General_100_CI_AS_SC) - 1 <= n`, keeps the limit in characters as on PostgreSQL (the `_SC` collation counts such a character as one, the appended character makes trailing spaces count, and the `MAX` cast keeps `CONCAT` from cutting that character off a full `NVARCHAR(4000)`). A key or index column is widened too when every key it is in still fits the 1,700-byte limit that way; otherwise it keeps `NVARCHAR(n)`, and a value at its full length there must stay within the Basic Multilingual Plane. A primary key over 900 bytes is nonclustered. A nullable column is declared `NULL`, so a session's `ANSI_NULL_DFLT_OFF` can't make it `NOT NULL`. The validator refuses a Transact-SQL reserved word as a table or column name, and a text foreign key whose SQL Server width would differ from the column it references (one of them in a key too wide to widen). JSON is checked with `ISJSON(col, VALUE)`, which accepts any JSON value, scalars included, as JSONB does; the native `json` type is SQL Server 2025 only, so the schema doesn't use it. JSON is sent to the database as text, never as bytes: SQL Server would take bytes as binary (model fields holding `json.RawMessage` use GORM's `serializer:json`).

### Rules

1. JSON columns are validated by the database and never filtered, sorted or joined on. Anything queried gets real columns or a child table.
2. The app generates IDs (time-ordered UUID v7) and sets `created_at` / `updated_at`. No database UUID functions, auto-increment columns or triggers.
3. "Not set" is always NULL. No empty-string defaults (Oracle stores `''` as NULL).
4. Hard deletes. No soft-delete columns. The audit log keeps history.
5. Names of tables, columns, indexes and constraints: lowercase snake_case, at most 63 characters. Text that is unique or indexed stays within 4,000 bytes; long text and JSON are never unique or indexed. A key or index is at most 1,700 bytes on SQL Server, counting `NVARCHAR(n)` as 2n bytes; a primary key over 900 bytes is rendered nonclustered there. `make schema` refuses a wider key.
6. Every tenant-owned table has `org_id`: the organization's id, which is the `ouId` of its callers' tokens. No table references an organization, as none stores one, so core and module tables alike hold the id with no foreign key. A child points at its parent through a composite key that includes `org_id` (for example (`org_id`, `project_id`) → `projects(org_id, id)`, or (`org_id`, `gateway_id`) → `mod_ai_gateway_gateways` in a module), so a row can never point at another org's data. A few module keys use the parent's key alone (for example (`gateway_id`, `environment_id`) → `gateway_environments` from `environment_default_gateways`), so the service keeps those in one organization.
7. One cascade path per table (SQL Server rejects more), and no cascade from a table to itself (SQL Server rejects it). Cascades follow project › agent; anything else is deleted by the service.
8. No unique keys on nullable columns (SQL Server allows only one NULL in a unique key).
9. Comparisons are case-sensitive on every database. On SQL Server every text column uses the binary collation `Latin1_General_100_BIN2`, whatever the database's default; case-insensitive searches lower both sides (`LOWER(col) LIKE LOWER(?)`).
10. No database-specific SQL in queries: every query is written once and runs unchanged on every database, with no per-database repositories. Upserts are an insert in a savepoint, then an update (or nothing) on a duplicate-key error. Job claims are lease updates: select candidate ids, then `UPDATE … SET claimed_by, claimed_until WHERE id IN (…)` and the lease is free or expired, then read back the claimed rows. A row is locked for a transaction by updating it first. Singleton workers take a lease row in `locks`. Paging is GORM's `Limit` and `Offset`, never raw `LIMIT` (SQL Server has `OFFSET … FETCH`), and search patterns come from `dbx.LikePattern` with `dbx.LikeEscape`, which also escape `[` (a character class in SQL Server's `LIKE`). Only connection setup, DDL (rule 11), error mapping (`pkg/dberr`) and the steps in `pkg/dbx` differ per database: `ReadSnapshot` (one snapshot for several reads; on SQL Server on a connection of its own, as SQL Server keeps a session's isolation level after its transaction), `BoundStatements` (PostgreSQL's `statement_timeout`; SQL Server's `LOCK_TIMEOUT`, which bounds only a lock wait, so a module statement stuck any other way fails the whole operation there), and the savepoint steps (`ReleaseSavepoint`, and `RollbackToSavepoint`, which reports `ErrTxEnded` when SQL Server ended the transaction, as it does for a deadlock victim). `db/portability_test.go` refuses new database-specific SQL. SQLite needs foreign keys switched on per connection and every transaction started as `BEGIN IMMEDIATE`. GORM's own upsert and row-lock clauses are not used: its SQL Server dialect renders `FOR UPDATE` (rejected) and `MERGE`, and SQLite silently drops row locks.
11. One migration folder per database, same version numbers across all four. SQLite column changes rebuild the table. ACP applies migrations itself only on SQLite. On other databases the operator applies them: `make schema` renders PostgreSQL's into `deployments/compose/db/postgres/schema.sql` and SQL Server's into `deployments/compose/db/sqlserver/schema.sql` (core, then modules in name order, with their history rows, in one transaction), and the server only checks that every migration it carries is recorded. Once released, a migration is never edited; a change is a new one.
12. Time on SQLite: columns are declared `TIMESTAMP` because the pure-Go driver only parses stored text back into a time for columns declared DATE, DATETIME or TIMESTAMP (a TEXT column fails to scan). Values stay ISO 8601 text, always UTC, in the driver's layout `2006-01-02 15:04:05.999999999-07:00` (pinned with `_time_format=sqlite` in the connection string). UTC values end in `+00:00`, and because `+` sorts before `.`, text order is time order even with mixed fractional seconds; a `Z` suffix would break that. Times computed in SQL (`MAX(created_at)`, `COALESCE(...)`) lose the declared type on SQLite and come back as strings: compute them in the app or scan them as text. Reading a TIMESTAMP column into a Go string does not return the stored text (the driver parses it and database/sql formats it as RFC 3339), so never compare times as strings in Go; use `CAST(col AS TEXT)` when the raw stored text is needed.

### locks

Replaces Postgres advisory locks for the core's workers. A module that needs a lease keeps its own table with the same columns (the `ai-gateway` module's drift scan uses `mod_ai_gateway_locks`).

| Column | Type | Null | Notes |
|---|---|---|---|
| name | short text (128) | no | PK, e.g. `agent_identity.reconciler` |
| owner | short text (255) | yes | Instance holding it. NULL = free. |
| expires_at | time | yes | Lease end; an expired lease can be taken over. |

Taken with the same lease update as job claims (rule 10). Rows are seeded by migrations, so taking a lock never inserts.

### Queue tables

Every table a worker claims rows from carries `claimed_by` (short text (255), nullable) and `claimed_until` (time, nullable): `agent_identities`, `agent_cards`, `artifact_gateway_status` (the render queue), `secret_jobs`, `event_deliveries` and `event_outbox`. `module_event_deliveries` uses `claimed_by` with `available_at` as the lease end.

## Orgs and projects

### Organizations

There is no organizations table. An organization is the caller's token's: its id is the token's `ouId` and its handle the token's `ouHandle`, which is also how the API and modules name it (`GET /orgs` answers with the request's organization). A handle is expected not to change once in use. Observability reads find an organization's traces by its id; the handle is only a label on each span, from the span key. The database knows an organization only through its rows, first of all its `default` environment; `EnsureOrg` creates that environment on the organization's first request, and a module's `Core().GetOrg` answers not found until it exists.

### projects

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK. Returned as the API's project `uuid`. |
| org_id | ID | no | The organization's id; no foreign key. |
| name | short text (63) | no | Same pattern as `handle`. Immutable. |
| display_name | short text (255) | no | |
| description | short text (1000) | yes | |
| created_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique: (org_id, name); (org_id, id) for child composite keys.

### Behaviour

- With file sign-in, every start makes sure the trial org (`default.org_ou_id`, `default.org_handle` in `config.yaml`) has its `default` environment; the core does this before modules start, so it works with or without modules and modules can rely on it. With an identity provider nothing is set up at startup: the provider's org gets its environment on its first request. When the `ai-gateway` module is on, it then seeds at startup the default gateway its `config.yaml` entry configures (`default_gateway_*`) in the core's default org (`default.org_ou_id`, the trial org by default) with its registration token, attached to that org's default environment, and keeps an existing gateway and token.
- Orgs are never renamed or deleted here; they belong to the identity provider. Connecting one starts in its own org, with no gateway until one is registered; the trial org's rows stay under the trial id and come back if sign-in returns to file.
- Deleting a project is refused while it still has agents, LLM proxies or MCP proxies; the conflict names what is left, to be deleted first. Its event subscriptions and its entries in event destinations' project lists are removed in the same transaction, before the project row.
- Dropped from today's API: org `namespace`, project `deploymentPipeline`. There is no pipeline table.

## Environments

### environments

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id; no foreign key. |
| name | short text (63) | no | `default` in ACP. Same pattern as project `name`. Immutable. |
| display_name | short text (255) | no | |
| is_production | yes/no | no | `0` for the seeded default. Kept for the full product. |
| created_at, updated_at | time | no | |

Unique: (org_id, name); (org_id, id) for child composite keys.

- ACP never creates, renames or deletes environments after seeding. The service looks up the org's `default` environment (cached per org) and uses it wherever a per-environment row is read or written.
- Per-environment tables point at it through (org_id, environment_id) → environments(org_id, id), no cascade. Their rows are deleted through their owner (agent, gateway, MCP proxy), which keeps one cascade path per table (rule 7).
- OpenChoreo's data-plane reference, DNS prefix and pipeline fields are not carried over.
- The full product adds more rows here, plus a pipeline table, without changing the per-environment tables.

## LLM provider templates

### llm_provider_templates

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id; no foreign key. |
| handle | short text (255) | no | What providers name the template by. Immutable. |
| display_name | short text (255) | no | |
| description | text (1024) | yes | |
| metadata | JSON | yes | The upstream a provider on the template starts with: endpoint URL, auth type, header and value prefix, logo and OpenAPI spec URLs. |
| created_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique: (org_id, handle).

- Only an organization's own templates are stored. The built-in ones (`openai`, `anthropic`, ...) ship in code (`models/llm_provider_template_builtins.go`), are listed first and are read-only; their handles can't be taken.
- A delete runs the modules' delete hooks for `llm_provider_template`; the AI Gateway's removes its settings of the template. A template an LLM provider uses can't be deleted (409 `TEMPLATE_IN_USE`, naming the providers).

## LLM providers

### llm_providers

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id; no foreign key. |
| handle | short text (255) | no | Immutable. |
| display_name | short text (255) | no | |
| description | text (1024) | yes | |
| template_handle | short text (255) | no | The template's handle, built-in or the organization's; no foreign key. |
| upstream | JSON | no | The `main` and `sandbox` endpoints: URL or ref, and auth type, header and `secretId`. Each credential is a row of `secrets` (owner kind `llm_provider`), never the value. |
| model_providers | JSON | yes | The model list as the API documents it. |
| openapi | long text | yes | The provider's own OpenAPI document. |
| created_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique: (org_id, handle). Index: (org_id, template_handle).

- A create, update or delete raises `llm_provider.created|updated|deleted` for modules in the same transaction; a delete runs the modules' delete hooks for `llm_provider` and releases the provider's secrets.

## MCP servers

### mcp_servers

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id; no foreign key. |
| handle | short text (255) | no | Immutable. |
| display_name | short text (255) | no | |
| description | text (1024) | yes | |
| url | text (2048) | no | The server's endpoint URL. |
| auth_type | short text (32) | yes | `api-key` or `none`; null when the server takes no auth block. |
| auth_header | short text (255) | yes | |
| secret_id | ID | yes | The credential, a row of `secrets` (owner kind `mcp_server`), never the value. |
| spec_versions | JSON | yes | The MCP versions the server supports (dates). |
| tools, prompts, resources | JSON | yes | What the server offers, as fetch-server-info found it and the caller kept it. |
| server_info | JSON | yes | The server's info as it reported it. |
| created_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique: (org_id, handle).

- A create, update or delete raises `mcp_server.created|updated|deleted` for modules in the same transaction; a delete runs the modules' delete hooks for `mcp_server` and releases the server's secret. The AI Gateway's hooks refuse (409) while MCP proxies front the server.

## Models

A Model is the model name clients send, routed to LLM providers' models; a model endpoint is the API clients call to reach Models. The built-in endpoint `openai` (context `/openai/v1`) has no row until a gateway pushes it.

### models

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id; no foreign key. |
| handle | short text (63) | no | Immutable. |
| display_name | short text (100) | no | |
| description | text (1000) | yes | |
| version | short text (30) | no | Like `v1.0`. |
| model_name | short text (256) | no | The name clients send in `model`. |
| routing | JSON | yes | The routing policy, its version and parameters. |
| created_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique: (org_id, handle), (org_id, model_name), (org_id, id).

- A create, update or delete raises `model.created|updated|deleted` for modules in the same transaction; a delete runs the modules' delete hooks for `model`.

### model_targets

One LLM provider of a Model, in the Model's target order.

| Column | Type | Null | Notes |
|---|---|---|---|
| model_id, position | ID, integer | no | PK. FK (org_id, model_id) → `models`, cascade. |
| org_id | ID | no | |
| provider_id | ID | no | The provider's id; no foreign key. A provider a Model targets can't be deleted (409 `LLM_PROVIDER_USED_BY_MODELS`). |
| upstream_name | short text (256) | no | The provider's model. |
| alias | short text (100) | yes | How routing parameters name the target. |

Index: (org_id, provider_id).

### model_endpoint_refs

One endpoint that serves a Model, in the Model's endpoint order.

| Column | Type | Null | Notes |
|---|---|---|---|
| model_id, position | ID, integer | no | PK. FK (org_id, model_id) → `models`, cascade. |
| org_id | ID | no | |
| endpoint_handle | short text (63) | no | The endpoint's handle, as the built-in one has no row; no foreign key. An endpoint a Model names can't be deleted (409 `MODEL_ENDPOINT_IN_USE`). |

Unique: (model_id, endpoint_handle). Index: (org_id, endpoint_handle), for the Models of an endpoint: its model count, its in-use check and the `?endpoint=` filter.

### model_endpoints

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id; no foreign key. |
| handle | short text (63) | no | Immutable. |
| display_name | short text (100) | no | |
| description | text (1000) | yes | |
| version | short text (30) | no | |
| context | short text (200) | no | The base path clients call. `/openai/v1` and the paths under it are the built-in endpoint's. |
| inbound_format | short text (20) | no | `openai`, `anthropic` or `gemini`. |
| created_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique: (org_id, handle), (org_id, context).

- A create, update or delete raises `model_endpoint.created|updated|deleted` for modules in the same transaction; a delete runs the modules' delete hooks for `model_endpoint`.

## Subscription plans

### subscription_plans

One row per plan of an organization: the conditions MCP proxies offer and subscriptions are on. A plan is deprecated (`deprecated_at`) while anything uses it, and deleted only once nothing does, so the AI Hub's subscriptions always find the plan they name. A developer portal's plans are copied in by the `ai-hub` module through `rt.Core()`.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK. Gateways key plans by it. |
| org_id | ID | no | The organization's id (no foreign key) |
| handle | short text (40) | no | The API's `id`. Unique per organization. |
| display_name | short text (255) | no | |
| description | short text (1023) | yes | |
| status | short text (20) | no | `ACTIVE` or `INACTIVE` |
| expiry_time | time | yes | |
| created_by, updated_by | short text (200) | yes | Empty for plans copied in by the webhook |
| created_at, updated_at | time | no | A plan copied in by the webhook is dated when it was made at its source. |
| source_changed_at | time | yes | When the plan last changed at the developer portal it was copied from, by the portal's clock; a webhook delivery of an earlier change changes nothing. Null for a plan made here. |
| origin | short text (255) | no | Where the plan was made: `ai-control-plane`, or the name of the developer portal that copied it in (the AI Hub's `webhook_source_name`, `developer-portal` by default) |
| deprecated_at | time | yes | When the plan was deprecated (by the portal's clock for a deletion there). A deprecated plan is kept, read only, for the subscriptions on it. Null while it is current. |

Unique (org_id, handle) and (org_id, id).

### subscription_plan_conditions

The plan's conditions, in order.

| Column | Type | Null | Notes |
|---|---|---|---|
| org_id, plan_id | ID | no | FK (org_id, plan_id) → subscription_plans(org_id, id) ON DELETE CASCADE |
| condition_id | short text (63) | no | `requests`, `tool-calls`, `tokens`, or a custom id |
| condition_type | short text (40) | no | `request-count`, `tool-call-count`, `token-count` or `custom` |
| params | binary | no | The condition's JSON, stored as bytes as the other control planes store it: limit windows and `onExceed` for built-in types; the values of a custom condition |
| sort_order | whole number | no | |

PK (plan_id, condition_id).

## Managed resources

### managed_resources

Which module manages a core row it keeps in sync with an outside system, such as an LLM provider a connected gateway pushes. A row absent here was created in ACP.

| Column | Type | Null | Notes |
|---|---|---|---|
| kind | short text (64) | no | The core kind: `llm_provider_template/v1`, `llm_provider/v1`, `mcp_server/v1`, `model_endpoint/v1` or `model/v1`. |
| resource_id | ID | no | The core row's id; no foreign key. |
| org_id | ID | no | The organization's id; no foreign key. |
| manager | short text (24) | no | The managing module, filled by the module host. |
| source_label | short text (255) | no | Where the module got the row, e.g. a gateway's name; shown to users. |
| revision | big integer | no | The last revision the module applied; an older or equal one changes nothing. |
| updated_at | time | no | |

Primary key: (kind, resource_id). Index: (org_id, kind, manager).

- Written only through `CoreAPI.Managed()` (see [modules](modules.md#managed-resources)), in the module's unit of work with the core row and the module's own rows.
- While a row is managed, the REST API refuses users' changes to fields other than the description (409 `MANAGED_FIELD_LOCKED`) and its delete (409 `MANAGED_BY_MODULE`); detaching it, by the module or an administrator, deletes its record here and leaves the row to users.

## Agents and secrets

ACP has external agents only. Runtime tables (build settings, builds, deployments, env vars, resources, health checks, instrumentation) are added later if hosted agents land in ACP.

### agents

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id, project_id | ID | no | FK (org_id, project_id) → projects(org_id, id), no cascade: a project with agents can't be deleted. |
| name | short text (63) | no | Unique per org (today's behaviour; gateway artifacts key on it). Immutable. |
| display_name | short text (255) | no | |
| description | short text (1000) | yes | |
| provisioning_type | short text (16) | no | CHECK `external` or `internal`. `external` in ACP; `internal` reserved for the full product. The API's `agentType.type` is derived from it (`external` → `external-agent-api`, `internal` → `agent-api`) rather than stored. |
| deleting_at | time | yes | Set before external identity cleanup so updates cannot assign a new identity during deletion; a retry may resume cleanup. |
| created_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique: (org_id, name); (org_id, id) for child composite keys.

### agent_labels

| Column | Type | Null | Notes |
|---|---|---|---|
| agent_id | ID | no | FK (org_id, agent_id) → agents(org_id, id) ON DELETE CASCADE |
| org_id | ID | no | |
| label_key | short text (63) | no | |
| label_value | short text (63) | yes | Empty value stored as NULL, returned as "". |

PK (agent_id, label_key). Index (org_id, label_key, label_value). At most 10 per agent (app).

### agent_identities

One row per agent per environment (one in ACP): its Thunder identity and the provisioning queue. Replaces `agent_thunder_clients`. PK (agent_id, environment_id).

| Column | Type | Null | Notes |
|---|---|---|---|
| agent_id | ID | no | FK (org_id, agent_id) → agents CASCADE. |
| org_id | ID | no | |
| environment_id | ID | no | FK (org_id, environment_id) → environments, no cascade. |
| thunder_agent_id | short text (64) | yes | Set once Thunder returns it. |
| thunder_client_id | short text (255) | yes | |
| status | short text (16) | no | pending, in_progress, completed, failed |
| attempt_count | whole number | no | |
| last_error | long text | yes | |
| next_retry_at | time | yes | |
| claimed_by, claimed_until | short text (255), time | yes | Lease (rule 10). |
| requested_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

External agents' client secrets are never stored, as today: regenerate creates a new secret in Thunder and returns it once.

### agent_external_identities

Created in the core baseline. The identity an agent has (exposed as `spec.identity` by the follow-up API PR): the issuer and the claims that name the agent in that issuer's tokens. At most one per agent. A `trusted_idp` identity is not provisioned in Thunder. Other sources will be added with the AgentID module.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | |
| agent_id | ID | no | FK (org_id, agent_id) → agents CASCADE. Unique. |
| source | short text (32) | no | CHECK `trusted_idp` in this phase. Can't change once set. This source rules out anything in Thunder for the agent. |
| issuer | short text (512) | no | Exact `iss`, an https URL, kept as given. Index (org_id, issuer). |
| claims | JSON | no | 1 to 10 `{claim, value}` rows, sorted by claim, then value. |
| claims_hash | short text (64) | no | Hex SHA-256 of the issuer and the canonical claims. Unique (org_id, claims_hash). |
| created_at, updated_at | time | no | |

The key refuses an exact duplicate. The service in the follow-up API PR refuses two claim sets of one issuer in an org that one token could match: their values agree on every claim they share (claim sets with no claim in common always conflict).

### agent_external_identity_issuers

Created in the core baseline. PK (org_id, issuer), created_at. The follow-up API PR uses this lock row for an issuer: a write of an identity inserts it if absent, then locks it (rule 10) before it checks and changes that issuer's identities, so two writes can't both pass the overlap check. Never deleted by the app.

### agent_gateway_settings

One row per agent per environment, in the `ai-gateway` module (`mod_ai_gateway_agent_gateway_settings`). Replaces `agent_configs`. PK (agent_id, environment_id). Removed with its agent by the module's agent finalize hook.

- Yes/no: api_key_security, oauth_enabled, oauth_forward_token, cors_enabled, cors_allow_credentials
- JSON: oauth_issuers, oauth_audiences, cors_allow_origins, cors_allow_methods, cors_allow_headers
- Short text: oauth_header_name, oauth_header_prefix
- Whole number: timeout_seconds (NULL = gateway default)
- card_cors_enabled, card_cors_allow_origins, card_cors_allow_headers, card_cors_allow_credentials: NULL = inherit from the agent

### secrets

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id; no foreign key. |
| owner_kind | short text (32) | no | What uses it: a core kind (`event_destination`, ...), or `mod:<module>` for a module's secrets (`mod:ai-gateway`). For cleanup; not an FK. `named_secret` rows are addressed by name through the secret management client and are their own owner. |
| owner_id | ID | no | For a module secret, derived from the module and its path (`llm-providers/<id>/upstream-auth`), so a module only reaches its own. |
| provider | short text (16) | no | The vault that protects the value: `local`, or an external vault's name |
| ciphertext | binary | yes | `local` only. AES-256-GCM, nonce stored with it, bound to (org_id, id) so it does not open in another row. |
| key_id | short text (64) | yes | Master key that encrypted it, for rotation. NULL on rows written before the vault. |
| external_ref | short text (512) | yes | Path in the external vault. |
| version | whole number | no | |
| created_at, updated_at | time | no | |

Index (org_id, owner_kind, owner_id). Core tables reference a secret by its id (FK, no action) and the service deletes it after the owner: event destinations by `secret_id`, identity providers by `credential_ref` and OAuth2 keys by `registration_token_ref`. Modules reach theirs only through `rt.Secrets()` by path: the AI Gateway keeps its LLM provider and LLM proxy upstream auth, MCP endpoint upstream auth and A2A upstream auth there, each written and deleted in its row's transaction, and the row's configuration carries the path as its `secretRef`; its rows hold no secret columns. Module secrets go through the same vault and jobs as core ones.

Values go through a vault (`acp/vault`), selected by `SECRET_VAULT_PROVIDER`. The built-in `local` vault encrypts into the row. An external vault is a Go package that implements `vault.ExternalVault` and registers itself with `vault.Register`. It reserves a version-specific reference from the promotion job ID before writing. Retrying the job writes the same value under the same reference. Destroying the reference prevents an interrupted attempt from recreating it. Rows are opened by the vault named in `provider`. The local vault stays loaded, and `SECRET_VAULT_READERS` lists previous external providers still needed for reads and cleanup. `ENCRYPTION_KEY_PREVIOUS` keeps values sealed before a key rotation readable. The Compose file sets it from `ACP_ENCRYPTION_KEY_PREVIOUS`.

During an upgrade or rollback involving a pre-vault binary, keep the local vault, use the same `ENCRYPTION_KEY` on all replicas, and leave `SECRET_VAULT_BIND_LOCAL_ROWS=false` (the default). The local vault writes the legacy AES-GCM format in this mode. After all replicas support the vault and the rollback window has closed, set `SECRET_VAULT_BIND_LOCAL_ROWS=true` to bind newly written local ciphertext to its organization and secret ID. Existing values remain readable and are resealed on update. Enabling row binding, switching to an external vault, or rotating the encryption key can make newly written credentials unreadable by pre-vault replicas. Turning row binding off changes future writes only.

### Standalone OpenBao

Run OpenBao independently of ACP and enable a dedicated KV v2 mount. Follow the [Compose setup](../../deployments/compose/README.md#store-secrets-in-openbao) to install the policy, create an AppRole and provision its secret ID file. For a custom mount, replace the `secret/` prefix on all three KV policy paths with the mount name followed by `/`. Leave the auth and system paths unchanged.

Use AppRole for production. Set `SECRET_VAULT_PROVIDER=openbao`, `OPENBAO_ADDR`, `OPENBAO_AUTH_METHOD=approle`, `OPENBAO_APPROLE_ROLE_ID` and `OPENBAO_APPROLE_SECRET_ID_FILE`. Leave `OPENBAO_TOKEN` unset. The [configuration reference](configuration.md#secrets-and-state) distinguishes the auth mount (`OPENBAO_APPROLE_MOUNT`) from the KV mount (`OPENBAO_KV_MOUNT`). In Compose, set these in `config.yaml`.

```yaml
secret:
  vault_provider: openbao
openbao:
  addr: https://openbao.example.com:8200
  auth_method: approle
  approle_mount: approle
  approle_role_id: YOUR_ROLE_ID
  approle_secret_id_file: /run/secrets/openbao-secret-id
  kv_mount: secret
```

For development with a fixed token, omit `auth_method` and all `approle_*` keys and use `token: "${file:/run/secrets/openbao-token}"` instead.

For a server on the host, `OPENBAO_ADDR` must be reachable from inside the API container. The API accepts an `https://` origin, or plain `http://` only on a loopback host (`localhost`, `127.0.0.1`, `[::1]`); certificates are verified and redirects are refused. A dev server on the host reached from the container (for example `http://host.docker.internal:8200`) or on a Docker bridge IP is not loopback: set `OPENBAO_ALLOW_INSECURE_HTTP=true` only for such a disposable development or test server, since it sends the token unencrypted. Use HTTPS and a trusted CA outside local development. The separate `GET /healthz/vault` check creates one nonsecret probe value at `acp/healthz` in the mount and reads it back, and reports unhealthy unless the mount answers as KV v2 and the token may create, read, destroy and delete values under `acp/`. Give the token as a `${file:...}` or `${env:...}` reference rather than writing it into `config.yaml`, and use a separate mount per ACP deployment.

For a mount named `secret`, the API token needs this OpenBao policy. It is kept in `acp/vault/openbao/policy.hcl`, and the standalone bundle ships a copy as `openbao-policy.hcl`; CI runs the OpenBao tests with tokens limited to it. The last three paths let an AppRole token renew itself, let ACP tell an expired token from a denied operation, and let `/healthz/vault` confirm the token may write and clean up values; tokens otherwise get them from OpenBao's `default` policy:

```hcl
path "secret/data/acp/*" {
  capabilities = ["create", "read"]
}
path "secret/destroy/acp/*" {
  capabilities = ["update"]
}
path "secret/metadata/acp/*" {
  capabilities = ["delete"]
}
path "auth/token/lookup-self" {
  capabilities = ["read"]
}
path "auth/token/renew-self" {
  capabilities = ["update"]
}
path "sys/capabilities-self" {
  capabilities = ["update"]
}
```

The API writes each credential to its own immutable OpenBao path and commits only its reference in SQL. The `ciphertext` and `key_id` columns are null for OpenBao rows, and no promotion job stages the value in SQL. Old locally encrypted credentials stay readable and move to OpenBao when rewritten. Keep `OPENBAO_ADDR` and `OPENBAO_KV_MOUNT` pointed at the original mount while it holds referenced values. If you switch back to local writes, set `SECRET_VAULT_READERS=openbao` to keep existing references readable and allow cleanup.

The API reserves a cleanup job before staging a credential in OpenBao, outside the owning SQL transaction. Committing the reference cancels the cleanup job atomically. If the write fails, SQL rolls back, or the API exits before commit, the previous committed credential remains readable and the worker permanently destroys the abandoned value after the staging window. OpenBao retains a metadata tombstone to prevent delayed writes from recreating the value. Replaced and deleted committed credentials are reclaimed by the normal job worker. A failed vault check returns 503 from `/healthz/vault`. The database readiness endpoint `/healthz` remains independent of vault availability.

Module code writes through `rt.Secrets()`. Under OpenBao, a `Put` inside a transaction (`In(tx)`) needs the context returned by `Prepare` for the same path and value, called before the transaction opens. Hooks run inside the core's transaction, so they can read and delete module secrets but cannot write them under OpenBao.

To test against a disposable standalone server, start `bao server -dev -dev-listen-address=127.0.0.1:8200` in a separate process. Export `OPENBAO_ADDR=http://127.0.0.1:8200` and the dev token as `OPENBAO_TOKEN`, then run `make test-integration` from `acp`. The suite runs `TestStandaloneOpenBaoReferenceOnly` and `TestStandaloneOpenBaoAppRole` when the address is set.


### HashiCorp Vault

HashiCorp Vault serves the same KV v2, token and AppRole API as OpenBao, so the `hcvault` provider is the same vault (`acp/vault/kvv2`) under its own name: everything above applies, with `SECRET_VAULT_PROVIDER=hcvault`, `HCVAULT_*` settings in place of `OPENBAO_*`, and an `hcvault:` block in `config.yaml`. Rows it writes record `hcvault` in `provider`, so values written to OpenBao stay readable only while `openbao` is loaded as a reader. On Vault Enterprise or HCP Vault Dedicated, set `HCVAULT_NAMESPACE` (for example `admin`); ACP sends it as `X-Vault-Namespace` on every request, logins included, and the paths below stay relative to it.

For a mount named `secret`, the API token needs this Vault policy, the same as OpenBao's. It is kept in `acp/vault/hashicorp/policy.hcl`, and the standalone bundle ships a copy as `hcvault-policy.hcl`; CI runs the Vault tests with tokens limited to it:

```hcl
path "secret/data/acp/*" {
  capabilities = ["create", "read"]
}
path "secret/destroy/acp/*" {
  capabilities = ["update"]
}
path "secret/metadata/acp/*" {
  capabilities = ["delete"]
}
path "auth/token/lookup-self" {
  capabilities = ["read"]
}
path "auth/token/renew-self" {
  capabilities = ["update"]
}
path "sys/capabilities-self" {
  capabilities = ["update"]
}
```

To test against a disposable server, start `vault server -dev -dev-listen-address=127.0.0.1:8200` and export `HCVAULT_ADDR=http://127.0.0.1:8200` and the dev token as `HCVAULT_TOKEN` before `make test-integration`. The suite then runs `TestStandaloneHashiCorpVaultReferenceOnly` and `TestStandaloneHashiCorpVaultAppRole`. Both servers can be tested in one run on different ports.

An external vault is never written inside a request's transaction. External vaults use one of two workflows:

- **Reference-only staging (OpenBao, HashiCorp Vault).** Before the owning SQL transaction opens, the API queues an `abandon` job for a reserved reference and writes the value to that reference in the external vault. The transaction then commits only the reference in the row, with `ciphertext` and `key_id` null, and deletes the `abandon` job in the same commit. If the write fails, SQL rolls back, or the API exits before commit, the `abandon` job outlives the staging window and the worker destroys the staged value. The value a committed row points to stays readable until a later commit replaces it.
- **SQL-first promotion (legacy external vaults).** A write seals the value into the row with `local`, so it is readable at once, and queues a `promote` job in the same transaction. After the commit a worker writes the value to the external vault as a new entry or version, points the row at it, and removes the value it replaced. A rolled-back change has written nothing to the external vault.

In both workflows a delete, or a write that replaces an external value, queues a `destroy` job for the old value, which commits or rolls back with the change.

### secret_jobs


| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id, secret_id, owner_kind | ID, ID, short text (32) | no | The secret the job is for, kept so the job outlives it. No foreign keys. |
| action | short text (16) | no | `promote`, `destroy` or `abandon` |
| provider, external_ref | short text (16), short text (512) | yes | `destroy`: the value to remove. `abandon`: the reference staged before the owning transaction, destroyed if that transaction never commits it. `promote`: the external value the promoted version replaces, removed once the row points at the new one. Cleared on a promotion a later write or delete took over. |
| staged_provider, staged_ref | short text (16), short text (512) | yes | `promote`: reserved provider and reference persisted before the external write. Retries reuse the reference. A superseded promotion queues it for cleanup. |
| version | whole number | yes | `promote`: the secrets.version it promotes. NULL once superseded. |
| attempts, last_error | whole number, long text | no, yes | Failures so far; the job is retried with backoff (15 s doubling to an hour) until it succeeds. |
| available_at | time | no | Not run before this. |
| claimed_by, claimed_until | short text (255), time | yes | Renewed during vault calls. Publication and cleanup handoff verify the current claim in the same transaction. |
| created_at | time | no | |

Indexes (available_at, id), (secret_id), (provider, external_ref). A `destroy` job removes nothing a committed row, or a pending promotion, still refers to; it is dropped instead. An `abandon` job is deleted by the commit that adopts its reference, so one that runs destroys a value no row refers to. Every step is safe to repeat.

## Gateways, LLM, MCP and A2A

Everything in this section, and `agent_gateway_settings` above, belongs to the `ai-gateway` module: each table is created by the module's migrations as `mod_ai_gateway_<name>` (see [Gateway module tables](#gateway-module-tables)), and its references to core rows (organizations, projects, agents, environments, secrets) have no foreign keys. The descriptions below use the short names.

Common changes to every existing table here: `ou_id` becomes `org_id`, the organization's id with no foreign key; leftover `organization_name` / `org_name` / `project_name` / `agent_name` columns and `deleted_at` go (rows point at the owner's id instead); `environment_name` + `environment_uuid` become one `environment_id`, likewise with no foreign key. Columns not mentioned keep today's meaning and get the portable types.

### Gateways

- `gateways`: org_id, name (unique per org), display_name, description, functionality_type (ingress | egress | both), hosting (managed | self_hosted), vhost, runtime_url, is_critical, is_active, properties (JSON), manifest (JSON). No limit per org: first start seeds one; users add more (managed or self-hosted).
- `gateway_environments` (was `gateway_environment_mappings`): PK (gateway_id, environment_id), org_id. Cascade from the gateway. A new gateway is attached to the org's default environment automatically; ACP never asks.
- `environment_default_gateways` (replaces the `org_default_gateways` draft): PK (environment_id, role), org_id, role ingress | egress, gateway_id. FK (gateway_id, environment_id) → gateway_environments, no action: the default must be attached to that environment, and the gateway can't be detached or deleted while it is a default. First start points both roles at the bundled gateway. Anything placed automatically (agent model-config proxies, A2A routes, MCP mappings) goes to the matching default; users can change it or pick a gateway explicitly. A gateway can't be deleted while it is a default. This also replaces today's "at most one ingress per environment" migration checks with a plain key.
- `gateway_tokens`: + org_id. `token_prefix` plain unique (was unique among active only).
- `gateway_event_states`, `gateway_events` (were `eventhub_*`): gateway_id becomes a real FK, cascade. event_data is JSON. Index (gateway_id, seq).
- Gateway deployments don't need an environment column: the gateway sets it.

### Identity providers

OAuth2 authorization servers that issue tokens for an org's applications (the API Portal's key managers). An org has any number; Infrastructure > Identity Providers in the console.

- `identity_providers`: org_id, handle (unique per org; the document's metadata.name), display_name, description, type (the identity server product, the API Portal's key manager type: thunderid, wso2is, asgardeo or custom, whose driver the platform registers clients with, or provision when clients are created in the identity server and only recorded; fixed at creation; checked by the service, not the database, so a new driver needs no migration), config (JSON).
- config holds everything apart from the secret: the token and authorization endpoints, how gateways trust its tokens (issuer, jwksUri, jwksSkipTlsVerify) and, unless provision, the registration endpoint, the grants keys may use (supportedGrantTypes, empty for all), and how the platform authenticates to register clients (auth method client_credentials | basic | api_key, client id, scopes, resource, username, header name, scheme). The client secret, password or API key is in `secrets` via credential_ref (FK, no action), deleted by the service after the row. A client's own grants, callback URLs and other properties live at the identity provider, not here.
- `oauth2_keys`: org_id, handle (unique per org; the document's metadata.name), identity_provider_id (FK, no action: an identity provider with keys can't be deleted), display_name, consumer_key (unique per identity provider), config (JSON: the RFC 7592 client configuration URI), created_by, updated_by. An OAuth2 client registered on, or recorded for, an identity provider; Credentials in the console. Its consumer secret is returned once and never stored. The RFC 7592 registration access token, when the identity provider issues one, is in `secrets` via registration_token_ref (FK, no action), deleted by the service after the row.

### Artifacts and gateway deployments

- `artifacts`: base row for every gateway-deployable item (kind: RestApi, WebSubAPI, LlmProvider, LlmProxy, Agent, McpProxy, McpProxyMapping), in_catalog. Unique (org_id, kind, handle), (org_id, kind, name, version): handles are unique per kind, so an LLM provider's artifact, which takes the core provider's handle, can share it with an LLM or MCP proxy. An agent's per-environment artifact (Agent or RestApi) is kept unique by handle across its two kinds by the service.
- `artifact_deployments` (was `deployments`): artifact_id cascade; gateway_id and base_deployment_id no action (SQL Server rejects multiple cascade paths and self-referencing SET NULL; the service clears them). content binary, metadata JSON. An LLM provider's content is its gateway config only: when a gateway pulls it, the module adds the provider's current display name, template and main upstream from the core, with the credential it reads through `ReadCredential`, so a restore replays the old gateway config against the current upstream.
- `artifact_gateway_status` (was `deployment_status`): PK (artifact_id, gateway_id), org_id. Cascade from artifact only; deleting a gateway clears its rows in the service. Status CHECK constraints kept. claimed_by, claimed_until for the render queue.
- Typed rows share the artifact's id (`llm_providers` as provider_id, `llm_proxies`, `mcp_proxies`, `mcp_proxy_mappings`): FK (org_id, id) → artifacts(org_id, id) ON DELETE CASCADE, so deleting the artifact deletes the typed row and everything under it. They have no key into `projects`; the module's project finalize hook refuses (409) to delete a project that still has LLM proxies or MCP proxies, which are deleted first.

### LLM

- `mod_ai_gateway_llm_provider_templates`: the gateway settings (token extraction) of the core's org templates, PK (org_id, template_handle); the template itself is the core's `llm_provider_templates`. Built-in templates' settings ship in code (`modules/aigateway/resources/builtin_llm_templates.go`). The module's template finalize hook deletes the row with the template.
- `llm_providers`: the gateway config of a core LLM provider (the core's `llm_providers`), PK provider_id = the core provider's id = its artifact's id; context, vhost, and resilience, access_control, rate_limiting, policies and security as JSON. No upstream, template or models: those are the core's. Written with the artifact by `PUT /llm-providers/{providerId}/gateway-config`. The module's provider delete hooks refuse (409, naming them) while LLM proxies use the provider, and otherwise delete the artifact (the config, deployments, status rows and API keys cascade) and record a teardown.
- `llm_provider_teardowns`: PK provider_id, org_id, gateways (JSON: the gateways that may hold the deleted provider), last_error. The `llm_provider.deleted` handler sends the provider's delete event to those gateways and removes the row.
- `llm_proxies`: id = artifact id. project_id (no key into `projects`). provider_id is the core provider's id, with no key: the provider's delete hooks refuse while a proxy uses it. Upstream auth, including the key minted on the provider for a proxy, is in the module's secret store; `configuration` carries its path as `secretRef`.

### Agent model and MCP configs

- `agent_model_configs` (was `agent_configurations`): agent_id (no key into `agents`), name unique per agent, description, type text (llm | mcp | agent; was type_id).
- `agent_model_config_llm` (was `env_agent_model_mapping`): PK (config_id, environment_id), llm_proxy_id, policy_configuration JSON.
- `agent_model_config_mcp`: config_id PK, mcp_proxy_id, scope_recorded_at (folds `agent_mcp_config_proxy` and `agent_mcp_config_scope`).
- `agent_model_config_mcp_envs` (was `env_agent_mcp_mapping` + `agent_mcp_config_env_exclusion`): PK (config_id, environment_id), mapping_artifact_id (nullable), excluded yes/no. Same meaning as today: a connection covers every environment unless excluded, so a missing row means "included, not mapped yet" (an environment added later is picked up), and `excluded = 1` records a deliberate removal.
- `agent_model_config_vars` (was `agent_env_config_variables_mapping`): PK (config_id, environment_id, variable_key), variable_name. `secret_reference` dropped (only fed hosted workloads).
- `ai_applications`: one per agent per environment, unique (agent_id, environment_id); handle, name.
- The per-config tables cascade from their config. None of these tables has a key into `agents` or `environments`: the agent's rows go when the `agent.deleted` handler finishes its teardown, and an environment's rows when its finalize hook runs (see [Gateway module tables](#gateway-module-tables)).
- `api_keys`: org_id, artifact_id (cascade), name unique per artifact, display_name, key_hash (indexed), masked_key, status, purpose, expires_at. An external agent's proxy key is returned once in the response; only its hash is kept, and no copy goes to `secrets`.

### MCP

- `mcp_proxies`: id = artifact id. project_id NULL = org-level (no key into `projects`). mcp_server_id: the core MCP server an org proxy fronts (no key into `mcp_servers`: the server's delete hooks refuse while a proxy fronts it); NULL for a project proxy.
- `mcp_proxy_mappings`: unchanged apart from common changes.
- `mcp_proxy_scopes`: unique (mcp_proxy_id, action), description.
- `mcp_proxy_scope_tools`: (scope_id, tool_name) PK; replaces the JSON tools list because agent-identity screens look scopes up by tool.
- `mcp_proxy_endpoints`: cascade from the proxy: an endpoint's gateway settings (resilience, policies, security). The upstream, its credential, the tools and MCP versions are the MCP server's. A project proxy's binding would keep its source component's upstream instead, but nothing in ACP creates a project proxy (see below). Unique (mcp_proxy_id, id) for the child key below. ACP creates one endpoint per proxy.
- `mcp_proxy_endpoint_environments`: PK (endpoint_id, environment_id), mcp_proxy_id, artifact_id (not null, unique, no action), status. One FK (mcp_proxy_id, endpoint_id) → mcp_proxy_endpoints(mcp_proxy_id, id) cascade, so there is one cascade path; deleting the proxy deletes these artifacts in the service. Unique (mcp_proxy_id, environment_id) keeps "one endpoint per environment per proxy". ACP has one row: the single endpoint in the default environment.
- A project MCP proxy (`project_id` set, exposing a hosted agent's own MCP endpoint) can be read and listed in ACP through the org routes, and deleted there with the same teardown as an org proxy once the agent it exposes (`configuration.source.componentName` in its project) is gone, even once its project row is gone (reading it then fails), but nothing in ACP creates one: the API has no route for it.

### A2A

One row per agent per environment each, unique (agent_id, environment_id), removed after the `agent.deleted` handler's teardown:

- `agent_exposures` (was `platform_agent_exposures`): protocol (a2a | rest), artifact_id unique.
- `agent_cards`: source, source_url, card JSON, card_hash, fetched_at, status, attempt_count, last_error, next_attempt_at, claimed_by, claimed_until. OpenChoreo release-name columns dropped.
- `a2a_proxies`: upstream_auth_header; the value is in the module's secret store while the header is set.

### Per-environment Thunder

- `env_thunder_urls` and `env_thunder_system_clients` are not created in ACP: one Thunder ships per install, so its URL and system client come from config. If the full product gives each environment its own Thunder, these come back keyed by (org_id, environment_id).

### Deferred

- Evaluation runs and scores are not in this database: the observability data plane keeps them. Its settings and each monitor's alert rules are the observability module's tables ([Observability module tables](#observability-module-tables)), and its alerts go out through the core's notifications; monitors would pick up `environment_id` with more environments.

## Events, audit log and console usage

### Events (webhooks and other destinations)

Today: `event_destinations`, `event_subscriptions`, `event_deliveries`, `event_outbox` (migrations 056-058). Lists stored as JSON today become child tables because the dispatcher and screens filter on them.

- `event_destinations`: id, org_id, handle (unique per org, never changed), name (unique per org), description, kind, config JSON, `secret_id` → secrets (was `secret_encrypted`), availability (all | org | projects, CHECK), created_by, timestamps.
- `event_destination_projects` (was the `projects` JSON list): PK (destination_id, project_id), org_id. Cascade from the destination; the project FK has no action, so deleting a project removes its rows in the service.
- `event_subscriptions`: id, org_id, scope (org | project | agent, CHECK), project_id and agent_id (nullable, composite FKs; set to match the scope, CHECK), name, description, destination_id (restrict: a destination in use can't be deleted), enabled, created_by, timestamps. Cascade from the agent; project FK has no action. Index (org_id, scope, project_id, agent_id).
- `event_subscription_types` (was `event_types` JSON): PK (subscription_id, event_type). Index (event_type).
- `event_subscription_environments` (was `environments` JSON): PK (subscription_id, environment_id). No rows = all environments. ACP never writes rows here.
- `event_outbox`: id, org_id, body JSON, claimed_by (nullable; was `lease` with `''` for unset), claimed_until (nullable), available_at. Index (available_at, id). Claimed with the same lease update as job claims (rule 10).
- `event_deliveries`: id, org_id, destination_id (cascade), event_id, event_type, event_scope, project_id, agent_id, environment_id (all nullable, no FK: delivery history outlives deleted projects and agents), status, attempts, response_code, last_error, delivered_at, claimed_by, claimed_until, timestamps. Unique (destination_id, event_id). Indexes (org_id, created_at), (destination_id, created_at).
- `event_delivery_subscriptions` (was `subscription_ids` JSON + GIN index): PK (delivery_id, subscription_id). Cascade from the delivery; no FK to the subscription.
- Deliveries older than a configured age are deleted by a cleanup job.

### Audit log

Today audit events (`audit.Event`, schema version 1) go only to stdout through `audit.Sink`. ACP adds a database sink and a read API.

`audit_events`: one row per event, insert only, never updated.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK. The event's `eventId` (UUID v7, so it sorts by time). |
| org_id | ID | yes | No FK. NULL for events outside an org (failed sign-in, system). |
| occurred_at | time | no | |
| schema_version | whole number | no | |
| action | short text (128) | no | e.g. `agent.delete` |
| action_class | short text (32) | no | |
| severity | whole number | no | 1 info … 4 critical |
| outcome | short text (16) | no | success, failure, deny, unknown |
| actor_type | short text (16) | no | user, service, agent, gateway, system, anonymous |
| actor_id | short text (255) | yes | Username for console users. |
| actor_display, actor_token_id, on_behalf_of | short text (255) | yes | |
| auth_method | short text (32) | yes | |
| surface | short text (16) | no | api, mcp, internal, system |
| source_ip | short text (45) | yes | |
| user_agent | short text (512) | yes | |
| correlation_id | short text (64) | yes | |
| request_method | short text (8) | yes | |
| request_path | long text | yes | Not indexed. |
| resource_type | short text (64) | yes | |
| resource_id | short text (255) | yes | |
| resource_name | short text (255) | yes | Kept as text so the entry survives the resource's deletion. |
| project_name, environment_name | short text (63) | yes | Same reason; no FKs. |
| status_code | whole number | yes | |
| error_code | short text (64) | yes | |
| error_message | long text | yes | |
| required_permission | short text (128) | yes | |
| duration_ms | whole number | yes | |
| details | JSON | yes | Already redacted by `audit/redact.go`. |

- No foreign keys at all: the log must outlive whatever it describes, and writes must never fail on a missing parent. This is the one exception to rule 6.
- Indexes: (org_id, occurred_at, id); (org_id, actor_id, occurred_at); (org_id, resource_type, resource_id, occurred_at); (org_id, action, occurred_at).
- Writes are batched by the sink. Actions that must not run unrecorded (today's fail-closed policy) wait for their row to commit.
- Retention: a cleanup job deletes rows older than a configured number of days, in small batches.
- Read API: `GET /orgs/{org}/audit-events`, admin role only. Filters: time range, actor, action, resource type and id, outcome. Newest first, keyset paging on (occurred_at, id).

### Console usage

Today usage events go to Moesif (`middleware/growthanalytics`): server-side feature codes from `Track` wrappers and a fixed allowlist of console events (`acp.console.*`, about 30 codes), each with a few named dimensions plus shared metadata. ACP stores them instead.

`usage_events`: insert only.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK, UUID v7 |
| org_id | ID | yes | No FK. |
| occurred_at | time | no | |
| source | short text (16) | no | api, console |
| feature_code | short text (128) | no | Taxonomy code or `acp.console.*` action. |
| username | short text (255) | yes | |
| session_id | short text (64) | yes | Console session. |
| status_code | whole number | yes | API events only. |
| product_version | short text (32) | no | |
| dimensions | JSON | yes | The event's allowlisted dimensions. |

- No foreign keys, same reason as the audit log.
- Indexes: (org_id, occurred_at); (feature_code, occurred_at).
- Dimensions stay JSON: they differ per event code and are only read in bulk. If a screen ever needs to group by one, it becomes a column.
- Retention: a cleanup job, like the audit log.
- Collection can be switched off in config. Moesif stays an optional extra sink.
- Store and export only: the console never shows usage, so there are no summary tables. An admin-only `GET /orgs/{org}/usage-events/export` streams a time range as NDJSON (one event per line), oldest first, keyset paging on (occurred_at, id). Analysis happens outside the product.

## Modules

Modules are compiled into the binary (`cmd/acp` links them, `cmd/acp-core` links none); which are on comes from `config.yaml` (or `ACP_MODULES`) at boot, and nothing about it is kept in the database. Each module keeps its schema in `modules/<name>/schema/*.yaml`, rendered per database into `modules/<name>/migrations/{sqlite,postgres,sqlserver}` like the core's; every table it creates must be named `mod_<module>_<table>`, and core tables may not start with `mod_`. Every compiled-in module's tables exist whether it is on or off.

### schema_migrations

The migrations applied to the core and to each module, one row per file. The migration runner (`internal/migrate`) creates it; it is not in the YAML schema.

| Column | Type | Null | Notes |
|---|---|---|---|
| component | short text (63) | no | PK part 1. `core`, or a module's name. |
| version | short text (255) | no | PK part 2. Migration file name, e.g. `001_baseline`, `001_init`. |
| checksum | short text (64) | no | sha256 of the statements. An applied migration that was edited is refused. |
| applied_at | time | no | |

The core's migrations run first, then each module's in name order, one transaction per component. Startup is refused while any file of the core or of a compiled-in module is unrecorded, and a database an earlier build created (with `migration_history` and no `schema_migrations`) is refused with a reset message.

### module_events and module_event_deliveries

Events for modules: core events (`agent.created`, `agent.updated`, `agent.deleted`, `environment.created`, `llm_provider.created|updated|deleted`, `mcp_server.created|updated|deleted`) that a module subscribes to, and events modules publish. They are kept apart from `event_outbox`, which feeds external destinations.

- `module_events`: id, org_id (the organization's id, no foreign key), type (short text (128)), source (core or a module name), subject (nullable), data JSON, created_at. Written in the same transaction as the change it describes.
- `module_event_deliveries`: PK (event_id, module), event_id FK → module_events cascade. One row per subscribing module, until that module has handled it. attempts, available_at, claimed_by, last_error, failed_at. A failed delivery is retried with backoff; after the last attempt `failed_at` is set and the row is kept. Index (available_at).
- Deliveries are queued for every compiled-in module that subscribes, on or off: a module that is off handles them once it is on again. Deliveries are deleted after 7 days, handled or not (those that expire unhandled are logged per module), and events once no delivery needs them.

### workload_credentials

Credentials a module's service workloads present in their heartbeats (`POST /api/internal/v1/workloads/heartbeat`), which return short-lived workload tokens. Tokens carry the scopes the workload declares in the module's manifest.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| module | short text (63) | no | Indexed with workload. |
| workload | short text (63) | no | A service workload the module declares. |
| org_id | ID | yes | The organization's id, no foreign key. |
| subject | short text (255) | no | Who uses it, e.g. `default` or `gateway:<id>`. |
| secret_hash | short text (64) | no | sha256 of the secret; the credential (`<id>.<secret>`) is shown once. |
| created_at | time | no | |
| revoked_at | time | yes | |

### workload_instances

Workload instances that heartbeated or checked in on a connection their module keeps open. A row is refreshed on every heartbeat or check-in; an instance seen in the last 30 seconds counts as connected for module health.

| Column | Type | Null | Notes |
|---|---|---|---|
| credential_id | ID | no | PK part 1. FK → workload_credentials, cascade. Revoking the credential deletes its rows. |
| instance | short text (255) | no | PK part 2. The name the instance reports. |
| module | short text (63) | no | Indexed with workload and last_seen. |
| workload | short text (63) | no | |
| protocol | short text (63) | no | From the last heartbeat. |
| version | short text (63) | no | From the last heartbeat. |
| first_seen | time | no | |
| last_seen | time | no | Rows not seen for 24 hours are deleted on the credential's next new instance. |

### Gateway module tables

The `ai-gateway` module (`modules/aigateway`) creates its tables with its own migrations, rendered from `modules/aigateway/schema/*.yaml` by `make schema`: `mod_ai_gateway_` followed by `agent_gateway_settings`, `gateways`, `gateway_environments`, `environment_default_gateways`, `gateway_tokens`, `gateway_keys`, `gateway_event_states`, `gateway_events`, `artifacts`, `artifact_deployments`, `artifact_gateway_status`, `llm_provider_templates`, `llm_providers`, `llm_provider_teardowns`, `models`, `model_endpoints`, `model_teardowns`, `llm_proxies`, `mcp_proxies`, `mcp_proxy_mappings`, `mcp_proxy_scopes`, `mcp_proxy_scope_tools`, `mcp_proxy_endpoints`, `mcp_proxy_endpoint_environments`, `agent_model_configs`, `agent_model_config_llm`, `agent_model_config_mcp`, `agent_model_config_mcp_envs`, `agent_model_config_vars`, `ai_applications`, `api_keys`, `agent_exposures`, `agent_cards`, `a2a_proxies`, `agent_teardowns`, `locks`, `mcp_proxy_issuers`, `mcp_proxy_tool_rules`, `mcp_proxy_external_auth`, `imported_artifacts`, `import_claims`, `import_refused_templates`, `imported_budgets` and `import_refused_budgets`, and for budgets and AI cost management `budgets`, `budget_usage` and `cost_usage`, and for the model price catalog `model_prices`. Foreign keys between them stay; there are none into core tables.

- `budgets`: one row per budget (PK id, unique (org_id, name) and (org_id, budget_key)). `budget_key` is what gateways count its spend under: the one a create request sends, else the name cut to 55 characters, `-` and 8 random hexadecimal characters; it never changes. `origin` is `control_plane` for a budget made in the console and `gateway_api` for one a gateway pushed. There is a column for each field of the Budget kind: `display_name`, `description` and `status`, and the JSON columns `limit_config` (the limit's `amount`, `period`, `action`, `blockAt` and `splitBy`), `filters`, `exemptions`, `thresholds`, `channels` and `labels`, which are read whole and matched in code. `filters`, `exemptions` and `labels` are an empty list when not set; `description` is NULL when not set, and `thresholds` and `channels` are NULL when a budget has no warnings. A budget a gateway pushed is stored here as one row however many gateways hold it (see `imported_budgets`); the console budget names win a name clash. A budget belongs to the organization; a project is limited by a project filter in its settings. A budget created or imported in the control plane is rejected with `REFERENCE_NOT_FOUND` (400, `additionalData.field` the field path) when a filter or exemption names an LLM provider, project, agent or API key that does not exist, an API key being any permanent key, by name, of an LLM provider, LLM proxy or agent in the organization.
- `budget_usage`: one row per budget, allowance, period and source, the spend gateways report. A source is a counter of a gateway's store (a store that lost its data is a new one); each row keeps the highest total its source reported, and the allowance's spend is the sum over its sources. A gateway that reports no source is stored as the source `-`. The spend is a decimal string in USD (a reported `spent` that is not a canonical non-negative decimal, `^(0|[1-9][0-9]*)(\.[0-9]{1,12})?$` of at most 32 characters, skips that row with a rate-limited warning). Goes with its budget; a budget's past periods are deleted by its first write in a new period. A warning threshold is crossed by the one write that takes an allowance's spend from below it to or past it, which sends the warning in that write's transaction; nothing records which warnings were sent.
- `model_prices`: the model price catalog shown under Cost → Pricing catalog: one catalog per organization, one row per model (`(org_id, model)` is the primary key; no gateway, no foreign keys). A gateway posts its price file after it connects (`POST /api/internal/v1/gateways/{gatewayId}/pricing`); the control plane sanitizes it (keeps the provider, the input, output and cached input prices as exact USD-per-1M-token decimal strings) and puts it into the gateway's organization: models not stored yet are added and a changed price replaces the stored one, so the last push wins; a price that has not changed is not written, and models a file no longer lists are kept, so several gateways of one organization add up to the union of their files. `updated_at` is when a price was last added or changed. Read-only: `GET /api/v2/pricing` with `cost:read`.
- `cost_usage`: what LLM traffic cost per organization and month, as gateways report it, with the combination it is for in one JSON column, `dimensions`, keyed `project`, `agent`, `apiKey`, `user`, `llmProvider` and `model` (a key is absent when the value is unknown; a new dimension needs no migration). The primary key is `(org_id, month, cost_key, source)`: a row is the running total one `source` (where a gateway counted it: a gateway controller's memory or its Redis; 1 to 64 printable characters) reached for the combination, and the cost of a combination is the sum over its sources. A reported total only raises the row: the cost and each count keep their higher value. A reported row whose `cost` is not a canonical non-negative decimal (same rule as `budget_usage.spent`), whose `month`, `costKey`, `source` or counters are invalid, or whose `llmProvider` is blank is skipped with a rate-limited warning. The last 3 months are kept; older months are deleted when a new month starts.
- Cost reports: a gateway sends its running totals over its WebSocket (`cost.report`, `{"rows":[…]}`, at most 500 rows a message): the totals that changed, and all of them when it connects. Nothing is acknowledged: a total sent again, late or lower changes nothing, also after a restart or on another replica. Each replica holds the highest totals in memory and writes them every `budget_usage_flush_seconds`; totals the database could not take stay held for the next write, and those a crashed replica never wrote arrive again when its gateways reconnect.

Its finalize hooks do what the dropped keys did, in the core's delete transaction:

- **Agent deleted:** its `agent_gateway_settings` rows are deleted, and an `agent_teardowns` row records the agent's id and organization. Its `agent_model_configs` (and, through their keys, the per-config tables), `ai_applications`, `agent_exposures`, `agent_cards` and `a2a_proxies` rows, and the per-environment `artifacts` that carry its `agent_id`, stay until the `agent.deleted` handler has revoked their credentials and withdrawn them from the gateways; it then deletes them and the teardown row. The handler finds them all by the agent's id, so an agent created with the same project and name meanwhile keeps its own.
- **Project deleted:** refused (409) while the project has LLM proxies or MCP proxies; delete them first. Budgets do not belong to a project, so they do not hold it.
- **Environment deleted:** refused (409) while a gateway mapped to it serves artifacts; otherwise its rows in the module's per-environment tables are deleted.

`locks` (in `001_init.yaml`) holds the drift scan's lease, row `drift_scan`, with the columns of the core's [locks](#locks) table, so only one replica scans at a time.

- **`agent_teardowns`:** one row per deleted agent whose gateway side effects are not yet undone (PK agent_id), with the last error.

- **`imported_artifacts`:** one row per module artifact that a gateway push created (PK artifact_id; FK (org_id, artifact_id) → `artifacts`, cascade), with `source_label` (the gateway's name) and, when the artifact mirrors a core row, `core_kind` (`llm_provider` | `mcp_server` | `model_endpoint` | `model`) and `core_id` (no key into the core). Index (org_id, core_kind, core_id).
- **`import_claims`:** one row per core row the module applied for a pushed handle (PK org_id, kind, handle; kind `llm_provider_template` | `llm_provider` | `mcp_server` | `model_endpoint` | `model`), with the core row's `core_id`. `detached` keeps later pushes of the handle answering "detached". Index (org_id, kind, core_id).
- **`import_refused_templates`:** a template a gateway pushed that a user's template of the same handle refused (PK org_id, gateway_id, template_handle). FK (org_id, gateway_id) → `gateways`, cascade.
- **`imported_budgets`:** one row per gateway's copy of a budget a gateway made (PK budget_id, gateway_id), with the gateway's `dpid`, the `revision` it last pushed and `removed_at`, set when the gateway removed it (a copy not removed is a holder of the budget). FK (org_id, budget_id) → `budgets`, cascade; FK (org_id, gateway_id) → `gateways`, no cascade (SQL Server allows one path), so deleting a gateway deletes its copies in code. Index (org_id, gateway_id).
- **`import_refused_budgets`:** a budget name a gateway pushed that a console budget of the same name refused (PK org_id, gateway_id, name). `cleared_at` is when the gateway deleted that budget: the usage writer still drops the gateway's reports for the name for a minute or four flush intervals after it, whichever is longer, and a row cleared over a day before goes with the gateway's next budget push. FK (org_id, gateway_id) → `gateways`, cascade.

Organizations are not deleted in ACP.


### AI Hub module tables

The `ai-hub` module (`modules/aihub`) creates its seven tables with its own migration, rendered from `modules/aihub/schema/001_init.yaml` by `make schema`, as the AI Gateway's are. They have no foreign keys into core tables: `org_id` holds the organization's id. `acp-core` doesn't have them. In `acp` they are created with every compiled-in module's tables (by `acp serve` on SQLite, by `schema.sql` on PostgreSQL), whether the module is on or off.

**mod_ai_hub_subscriptions**: subscriptions to an MCP proxy on a plan, copied in from the developer portal where the subscriber subscribed. One per subscriber and MCP proxy. The subscription key is not in this table: it is in the core's `secrets` table at `subscriptions/<id>/token`, encrypted with the core's key, and gateways get it to hash.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK. Gateways know the subscription by it |
| org_id | ID | no | The organization's id (no foreign key) |
| source_id | short text (64) | no | The subscription's id at the portal. Unique per organization |
| artifact_kind | short text (32) | no | `Mcp` |
| artifact_handle | short text (255) | no | The MCP proxy's handle (the portal's `referenceId`) |
| plan_id | ID | no | The plan's id (`subscription_plans.id`, no foreign key: a plan with subscriptions is never deleted) |
| subscriber_id | short text (255) | no | The subscriber at the portal. Unique per organization, artifact kind and handle |
| status | short text (20) | no | `ACTIVE` or `INACTIVE` |
| created_at, updated_at | time | no | |
| source_changed_at | time | no | When the subscription last changed at the portal, by its clock; an older event changes nothing |

Unique (org_id, source_id), (org_id, artifact_kind, artifact_handle, subscriber_id) and (org_id, id).

**mod_ai_hub_webhook_secrets**: the secrets developer portals sign their webhook deliveries to an organization with, one per portal (or per portal organization). A delivery names its secret by `secret_hash`, and the secret's row says which organization the delivery is for. The values are not in these tables: each version is in the core's `secrets` table at `webhook-secrets/<id>/v<version>`, encrypted with the core's key.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id (no foreign key) |
| handle | short text (40) | no | The secret's id in the API. Unique per organization |
| display_name | short text (255) | no | |
| reference_id | short text (50) | yes | What the sender says the secret is for, such as the developer portal's id (a UUID, with room for more). Stored and returned, and secrets can be listed by it; never used to route a delivery |
| type | short text (20) | no | Who signs with the secret, as given; `PORTAL` (a developer portal) when none is. Deliveries are verified with `PORTAL` secrets only |
| last_version | integer | no | The highest version issued; a version number is never reused |
| created_by | short text (200) | yes | The subject that created the secret |
| created_at, updated_at | time | no | |

Unique (org_id, handle) and (org_id, id). Index (org_id, reference_id).

**mod_ai_hub_webhook_secret_versions**: the versions of a secret a portal may still sign with. A rotation adds one; the older ones verify deliveries until they are deleted. At most `webhook_secret_max_versions` per secret (3 by default).

| Column | Type | Null | Notes |
|---|---|---|---|
| org_id, secret_id | ID | no | FK (org_id, secret_id) → mod_ai_hub_webhook_secrets(org_id, id) ON DELETE CASCADE |
| version | integer | no | PK with secret_id |
| secret_hash | short text (255) | no | Hex SHA3-256 of `api-portal-webhook-secret-hash-v1:<secret>`, the `secret_hash` a delivery carries. Unique |
| masked_secret | short text (255) | no | The prefix and the last four characters |
| created_by | short text (200) | yes | |
| created_at | time | no | |

**mod_ai_hub_portals**: the API portals an organization publishes MCP proxies and A2A agents to. The access key is not in this table: it is in the core's `secrets` table at `portals/<id>/shared-key`.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id (no foreign key) |
| handle | short text (40) | no | The portal's name in the API. Unique per organization |
| display_name | short text (255) | no | |
| description | short text (1023) | yes | |
| url | short text (500) | no | Where the control plane calls the portal (stored canonical). Unique per organization |
| public_url | short text (500) | yes | The portal organization's URL as people open it, e.g. `https://portal.example.com/api-portal/acme` ("View in portal" links); none means `<url>/api-portal/default` |
| status | short text (16) | no | `pending`, `active` or `failed` |
| created_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique (org_id, handle), (org_id, id) and (org_id, url).

**mod_ai_hub_publications**: one draft and at most one live listing per published item and portal. Deleting the item or the portal removes its rows here; as in Platform API, the portal is not called, so a published listing stays there.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | The organization's id (no foreign key) |
| portal_id | ID | no | FK (org_id, portal_id) → mod_ai_hub_portals(org_id, id) |
| item_id | ID | no | The MCP proxy's id in the AI Gateway, or the agent's id in the core (no foreign key) |
| kind | short text (20) | no | `mcp-proxy` or `agent` |
| is_draft | boolean | no | |
| status | short text (16) | yes | `PUBLISHED` or `DEPRECATED` on the live listing; null on a draft |
| display_name | short text (255) | no | |
| version | short text (30) | no | |
| description | short text (1023) | yes | |
| production_url | short text (255) | yes | The production URL the listing shows, null for none |
| sandbox_url | short text (255) | yes | The sandbox URL the listing shows |
| agent_visibility | short text (10) | no | `VISIBLE` or `HIDDEN` |
| tags, labels | JSON | yes | |
| business_owner, business_owner_email, technical_owner, technical_owner_email | short text (255) | yes | |
| created_by, updated_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique (org_id, item_id, portal_id, is_draft) and (org_id, id).

**mod_ai_hub_publication_contents**: what a listing holds, at most one of each type per draft or live listing. Saving one changes the draft's `updated_at`. Publishing moves the draft's to the live listing.

| Column | Type | Null | Notes |
|---|---|---|---|
| id | ID | no | PK |
| org_id | ID | no | |
| publication_id | ID | no | FK (org_id, publication_id) → mod_ai_hub_publications(org_id, id) ON DELETE CASCADE |
| type | short text (20) | no | `IMAGE` (the thumbnail), `MARKETING` (the landing page), `API_DEFINITION` (the MCP tools, resources and prompts it lists, or the Agent Card, as JSON), `SYNCED_DEFINITION` (MCP proxies: the proxy's definition when the listing was last synced with it) or `CARD_URL` (agents: where A2A clients read the card, as text). The last two are never in the content sent to the portal |
| content_type | short text (64) | no | |
| file_name | short text (255) | yes | The thumbnail's file name |
| content | binary | no | |
| created_by, updated_by | short text (255) | yes | |
| created_at, updated_at | time | no | |

Unique (org_id, publication_id, type).

**mod_ai_hub_publication_plan_mappings**: the subscription plans a listing offers (MCP proxies), read by name. Saving them changes the draft's `updated_at`. Publishing moves the draft's to the live listing.

| Column | Type | Null | Notes |
|---|---|---|---|
| org_id | ID | no | |
| publication_id | ID | no | FK (org_id, publication_id) → mod_ai_hub_publications(org_id, id) ON DELETE CASCADE |
| subscription_plan_id | ID | no | The plan's id in the core (no foreign key) |
| plan_handle | short text (40) | no | What the listing sends to the portal, also once the plan is gone |
| display_name | short text (255) | no | The plan's name when the listing was last saved with it; orders the plans |
| created_by | short text (255) | yes | |
| created_at | time | no | |

PK (org_id, publication_id, subscription_plan_id).

### Observability module tables

The `observability` module (`modules/observability`) creates its eleven tables with its own migrations, rendered from `modules/observability/schema/` by `make schema`, as the AI Gateway's are. They hold no span content and no score: traces are in the module's trace store, which observability-controller reads and writes outside ACP ([observability](observability.md)). Monitor runs are in [observability-controller's own database](observability.md#observability-controllers-own-database); here is only each monitor's last run report.

Scores are kept in ClickHouse beside the spans, never here or in observability-controller's own database ([where a score is kept](observability.md#where-a-score-is-kept)):

- **Where.** One row per organization, agent, monitor, evaluator, trace and span in the `acp_scores` table; the row of the run made later wins.
- **The filter by score.** It is a subquery on that table inside the trace list's one ClickHouse query, so a filtered list pages like any other.
- **Expiry.** The table's TTL deletes a row `clickhouse.ttl_days` after its trace started, as the trace's spans are. Run totals stay with their run, which is deleted 400 days after it was made, or after `clickhouse.ttl_days` if that is longer, once it ended and `acp` confirmed its report. The last run report here stays.
- **When ClickHouse is down.** No run is scored, and trace and score reads answer 500. This database goes on as usual.

- `mod_observability_key_requests`: one row per call that waits for an agent's span key. id (PK, the `key.sign` message's ID), org_id, slot, plane_id, sealed_key (nullable: the signed key, sealed to a one-time key only the waiting call holds), created_at. Unique (org_id, slot), which caps an organization's waiting calls at 20; index (created_at). The waiting call deletes its row and its message when the key is read or the wait ends, and a new call first deletes rows older than a minute.
- `mod_observability_plane_messages`: one row per message that waits for the data plane to confirm it on [the channel](observability.md#the-channel-to-acp). id (PK, the message's ID), plane_id, seq, kind, body JSON, expires_at (nullable), created_at. Index (plane_id, seq). A message is written in the transaction of the change it tells of, or by the handler of the change's event: the `agent.deleted` handler writes one per deleted agent, and the core, which records the event in the delete's transaction, redelivers it up to 10 times and drops a delivery still pending or failed after 7 days ([events](modules.md#events)). Once written, an `agent.deleted` message waits here however long the data plane is away; a `key.sign` message has an expires_at and is dropped unsent after it. The `acp` copy the data plane is connected to sends the rows in seq order; a confirmation deletes the row.
- `mod_observability_plane_states`: one row per data plane, PK plane_id (`shared`, or a connected plane's id): seq, the number of its newest message, raised under the row's lock so numbers follow commit order; seen_at, when a connected `acp` copy last saw it (nullable); updated_at.
- `mod_observability_reports`: the shared plane's observability-controller's last report of the trace store's health, PK instance, one row per controller instance: store, store_reachable, newest_span, keys_age_seconds, runner_asked_age_seconds (how long ago an evaluation runner last asked for work), runs_waiting, error, reported_at. Health shows the newest. Aggregates only. A connected plane's report is kept on its row in `mod_observability_planes`.
- `mod_observability_planes`: one row per plane an organization's admin connected from the console. id (PK, the plane's ID), name, owner_org_id (unique: one plane per owner), otlp_endpoint, gateway_otlp_endpoint, controller_url, credential_id and subject (unique: the plane's credential, by ID and subject only, never the credential; acp finds the plane from the subject when it opens the channel), connected_by, connected_at, first_opened_at (nullable: when its channel first opened, which moves the owner onto it), join_code_hash and join_code_expires_at (nullable: a join code's SHA-256, for one hour, cleared when used), and its observability-controller's newest report: store, store_reachable, newest_span, report_error, reported_at. The shared plane has no row.
- `mod_observability_plane_orgs`: which connected plane serves an organization, PK org_id: plane_id (foreign key to `mod_observability_planes`, cascade), org_handle (nullable: a joining organization's handle, for the owner's list), joined_at. Index (plane_id). An organization with no row is on the shared plane, or on none when there is no shared plane.
- `mod_observability_evaluators`: an organization's custom evaluators, an LLM judge's prompt or Python code. id, org_id, identifier (unique per org), display_name, description, version, kind (`code` or `llm_judge`), level (`trace`, `agent` or `llm`), source, config_schema, tags, created_by, created_at, updated_at. Built-in evaluators are compiled in, not stored.
- `mod_observability_monitors`: a saved choice of evaluators for one agent. id, org_id, project_id, agent_id, name (unique per agent), display_name, description, kind (`future` is for every interval_minutes from now on, `past` for trace_start to trace_end), sampling_ppm, started (false while stopped), alert_channels (the notification channels, by name, its alerts go to), created_by, created_at, updated_at. Deleted in its agent's delete, by the module's finalize hook, also while the module is off.
- `mod_observability_monitor_evaluators`: a monitor's evaluators in order, PK (monitor_id, sort_order): org_id, name (the evaluator's fixed key in the monitor, which its scores and alert rule go under; unique per monitor), identifier, display_name (its label, unique per monitor), config, alert_below_ppm (the alert rule: a run whose mean score is under it alerts; NULL for none). Deleted with the monitor.
- `mod_observability_last_runs`: the newest run report observability-controller sent for a monitor, PK monitor_id: org_id, run_id, state (`success` or `failed`), trace_start, trace_end, started_at, completed_at, error, totals (JSON: for each evaluator how many traces or spans it scored, skipped and failed, and the mean score), received_at, next_run_at (when the monitor runs next, as the report said; cleared when the monitor is started, stopped or given a new interval). The monitor routes show it as `latestRun`, and next_run_at as a started future monitor's `nextRunTime`. Deleted with the monitor. Totals only, never a single score.
- `mod_observability_judge_connections`: the address and model an organization's LLM judges call, and the header their key is sent in, PK org_id: base_url, model, api_key_header, has_api_key, updated_by, updated_at. The key is in the module's secret store (`judge/api-key`), never here.

## Known differences from the code

The schema above is the target. The migrations currently differ in these places:

- `agent_identities` uses its own `id` as the primary key, with (agent_id, environment_id) unique.
- `agent_model_configs.type` allows `llm | mcp | agent` rather than `llm | mcp | other`.
- `agent_model_config_mcp_envs` has an extra `mcp_proxy_id` column, and `a2a_proxies` an extra `artifact_id`.
- `gateways` also enforces that a self-hosted gateway is egress only.
- `audit_events` and `usage_events` exist, but nothing writes or reads them yet.
- The gateway's `gwmodels` (`modules/aigateway/gwmodels/rest_api.go`) still defines a table that is in no schema: `rest_apis`.

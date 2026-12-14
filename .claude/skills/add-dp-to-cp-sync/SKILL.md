---
name: add-dp-to-cp-sync
description: Use when an AI gateway artifact kind has been added to or changed in agent-manager-service's aigateway module (a new gwmodels kind, reconcile.Kind, or a resource the gateway's management API can create), when asked whether something created on a gateway should be imported into or show in Agent Control Plane, or when a gateway push item fails with `kind "<Kind>" is not supported by Agent Control Plane`.
---

# Sync a gateway kind to the control plane (DP to CP)

A gateway pushes the artifacts created through its own management API to `POST /api/internal/v1/artifacts/import-gateway-artifacts`. Agent Control Plane imports each item with its kind's importer and keeps it under the gateway's management. Imported today: `LlmProviderTemplate`, `LlmProvider`, `LlmProxy`, `Mcp`. A push of any other kind fails that one item with `kind "<Kind>" is not supported by Agent Control Plane`.

**Read first:** `docs/platform/ai-gateway.md` → "Artifacts created on a gateway" (the rules every import follows) and `gwsvc/artifact_import.go` (the framework). Paths are under `agent-manager-service/modules/aigateway/` unless they start at the repo root or name another repo.

## 1. Ask the developer whether the kind syncs

Ask before planning or writing code, even when the developer only asked whether they are done. First look up what the code already answers:

- Can an operator create the kind on a gateway? Look for its handler in wso2/api-platform `gateway/gateway-controller/pkg/api/handlers/` (ask for a local checkout if there is none).
- What is the gateway's kind string (`models.Kind...` in the gateway's `pkg/models/stored_config.go`)? Importers are keyed by it, and it can differ from the platform's artifact kind: the gateway's `Mcp` is `McpProxy`.
- Is it already registered in `NewArtifactImportService` (`gwsvc/artifact_import.go`)? If so, the questions are about what the change does to the import: a new field the gateway owns, or a new field the platform may edit.

Then ask, with AskUserQuestion, each question the code didn't answer:

1. Should a `<Kind>` created on a gateway be imported into Agent Control Plane?
2. Org level or project level? A project comes from the `gateway.api-platform.wso2.com/project-id` annotation (or `project-id` label), by ID or name.
3. Which kinds does it refer to (a template, a provider)? They must import before it.
4. What may Agent Control Plane still change on an import? So far: the description (and API keys, where the kind has them).
5. Does its configuration carry credentials, or an `api-key-auth` policy?
6. Does the kind have a core row (a managed kind), or is it a module artifact only?

If the answer to 1 is no, there is nothing to build. Say in the PR that a gateway push of the kind fails that item while the rest of the batch imports.

## 2. Pick the model, then the closest importer

An importer implements `kindImporter` in `gwsvc/artifact_import.go`. The framework decodes and caps the archive, strips `secretRef`s, orders the items (`importKindOrder`), and gives each item its own result. Copy the importer closest in shape:

| The kind | Model | Read |
|---|---|---|
| Template, provider, or an org MCP server (a core row) | Managed | `templateImporter`, `providerImporter`, `mcpImporter.applyOrg` |
| Project or module-only proxy | Module-only | `llmProxyImporter`, `mcpImporter.applyProject` |

**Managed kinds** go through the core's `Apply` inside a `managed.Do` unit (`gwsvc/artifact_import_managed.go`):

- Write only through `u.Tx()`, after `managedv1.Apply`. No `Transaction`, `dbx.Upsert`, `dbx.InsertIfAbsent`, `CreateWithLimitEnforcement` or savepoints inside the unit; read, then `Create` or `Updates`.
- `fn` must be safe to repeat, because the core reruns it on a deadlock or a busy database: reset what it captures at the top, start no goroutines, and do after-commit work once `Do` returns.
- A released clash returns `nil` from `fn`, so its clean-up commits, and the item reports its message afterwards (`refusedClash`).
- The module never deletes or releases a core row.

**Module-only kinds** write their own rows, in the importer's own transaction:

- A mark (`MarkImported`) records that the gateway created the artifact. The guard and `status.managed` read it.
- An import placement (`RecordImported`) records the gateway's deployment, named `gateway-import`.

An import never goes back to a gateway: a `gateway-import` deployment never reaches a pull, render, drift check, `MarkStale` or delete event.

## 3. Guide the change

Give the developer their answers, the importer to copy, and the checklist below, marking what already exists. Write code only when they ask for it.

### Gateway (wso2/api-platform, `gateway/gateway-controller`)

A miss here is silent: the platform never hears of the artifact, or of its deletion.

- The create handler stores it with `Origin: models.OriginGatewayAPI` and pushes it once deployed (`WaitForDeploymentAndPush`, `pkg/api/handlers/handlerkit/handlerkit.go`).
- The delete handler calls `s.pushArtifactUndeploy(cfg, log)`. Template deletes don't, so a template deleted on a gateway stays.
- `artifactPushOrder` in `pkg/utils/api_utils.go` puts it after the kinds it refers to.
- `isOrgLevelKind` / `projectIsOptional` in the same file match answer 2, or the gateway refuses to push it without a project.
- The reconnect push (`pushGatewayArtifacts` in `pkg/controlplane/sync.go`) includes it.

### Service

- **Importer** `gwsvc/artifact_import_<kind>.go`:
  - Fail an item with `newItemError` when the gateway should read why. Its text never quotes the configuration, which can hold credentials. Any other error is logged and reported as `import failed`.
  - Credentials are stored sealed, and the placement content holds the sealed reference (`withSealedAuth`, `withSealedRef`), never the pushed value. Auth values of anything the platform does not use are dropped (`withoutOtherProviderAuthValues`).
  - Project: `importProjectRef` and `findImportProject`. A push that names another project than the import's fails the item.
  - Check unique keys first, so a clash is an item error rather than a database error (`checkNameVersionFree`).
  - Messages say "Agent Control Plane".
- **Registration:** `s.register(...)` in `NewArtifactImportService` and `importKindOrder`, both in `gwsvc/artifact_import.go`. New constructor arguments go in `gwwire/wire.go`; run `make wire` for `wire_gen.go`.
- **Model:** a kind with its own table needs the migrations (`migrations/postgres`, `migrations/sqlite`), `schema/001_init.yaml`, the standalone `schema.sql` and `docs/platform/database-schema.md`.
- **Guard** (`gwsvc/import_guard.go`), in the kind's service:
  - Call the guard at service entry, before any transaction, lock or placement read: it may clean up a released import in its own transaction, which would deadlock inside another write.
  - A save writes only what answer 4 allows; anything else returns `gwerr.ErrArtifactReadOnly` (403 `ARTIFACT_READ_ONLY`). A field the request leaves out counts as unchanged.
  - Deploy, undeploy, restore and placement or scope changes return the same 403.
  - A delete calls `requireImportUndeployed`: 409 `ARTIFACT_DEPLOYED` while a gateway runs it.
  - Delete events for anything with import provenance go only to the gateways Agent Control Plane itself deployed to (`SentGateways`, via `DeletesToSentGatewaysOnly`), never to the gateway that created it.
  - Controllers map the errors through `gwctl/artifact_guard_errors.go`.
- **Lists:** make one `MarksOf` call for the page's ids and one `StillImported` call for the placements, never one per row.
- **API:** the document carries `status.managed` (`ManagedStatus`: manager `ai-gateway`, `sourceLabel` the gateway's name, `editableFields`), taken from the mark (`gwconv/<kind>_document.go`). Add the 403 and 409 responses to the kind's operations in `agent-manager-service/docs/api_v1_openapi.yaml`, then `make spec` (in `agent-manager-service`), and `make amctl-gen-client` and `make api-check` from the repo root.

### Console

- Reuse `ManagedBadge` for `status.managed`.
- On the kind's pages: let the edit page save only what answer 4 allows, disable Delete (with a hint) while a gateway runs the import, and hide deploy and placement controls.

### Docs

- `docs/platform/ai-gateway.md` → "Artifacts created on a gateway": add the kind to **Kinds**, and change every rule it changes.
- `docs/user-guide.md` → "Create artifacts on the gateway": a sample management API call for the kind, and where it then shows in Agent Control Plane.

### Tests (the `add-tests` skill says where each runs)

- **Unit** `gwsvc/artifact_import_<kind>_unit_test.go`: invalid configuration fails the item with a readable error; credentials never reach the stored content.
- **Integration** `gwsvc/artifact_import_<kind>_test.go` (`//go:build integration`, on SQLite and PostgreSQL):
  - The first push creates the item; a newer revision replaces it; an older one doesn't.
  - Status `undeployed` records the placement as removed and deletes nothing.
  - A missing project fails the item.
  - A handle created in Agent Control Plane is refused and left untouched.
- **Guards:** 403 on edit of a locked field, deploy and scope changes; 409 on delete while deployed, and success after the gateway removes it, with no delete event to the gateway.
- **Release** (managed kinds): the guard learns of a release lazily, and the next push reports `released in Agent Control Plane; no longer imported`.
- **Console:** tests for the locked fields and the disabled Delete.
- **Live:** create the kind on a local stack's gateway with the user-guide sample, and check that it shows as managed in the console and that deleting it on the gateway reaches Agent Control Plane.

---
name: add-dp-to-cp-sync
description: Use when an AI gateway artifact kind has been added to or changed in agent-manager-service's aigateway module (a new gwmodels kind, reconcile.Kind, or a resource the gateway's management API can create), when asked whether something created on a gateway should be imported into or show in Agent Manager, or when a gateway push item fails with `kind "<Kind>" is not supported by Agent Manager`.
---

# Sync a gateway kind to the control plane (DP → CP)

A gateway pushes the artifacts created through its own management API to `POST /api/internal/v1/artifacts/import-gateway-artifacts`. AMP imports each item with its kind's importer and keeps it read-only, because the gateway owns it. Imported today: `LlmProviderTemplate`, `LlmProvider`, `LlmProxy`, `Mcp`. A push of any other kind fails that one item with `kind "<Kind>" is not supported by Agent Manager`.

**Read first:** `docs/amp-lite/ai-gateway.md` → "Artifacts created on a gateway" (the rules every import follows) and `gwsvc/artifact_import.go` (the framework). Paths are under `agent-manager-service/modules/aigateway/` unless they start at the repo root or name another repo.

## 1. Ask the developer whether the kind syncs

Ask before planning or writing code, even when the developer only asked whether they are done. First look up what the code already answers:

- Can an operator create the kind on a gateway? Look for its handler in wso2/api-platform `gateway/gateway-controller/pkg/api/handlers/` (ask for a local checkout if there is none).
- What is the gateway's kind string (`models.Kind…` in the gateway's `pkg/models/stored_config.go`)? Importers are keyed by it, and it can differ from AMP's artifact kind: the gateway's `Mcp` is AMP's `McpProxy`.
- Is it already a key of `importers` in `gwsvc/artifact_import.go`? If it is, the questions are about what the change does to the import: a new field the gateway owns, or a new field AMP may edit.

Then ask, with AskUserQuestion, each question the code didn't answer:

1. Should a `<Kind>` created on a gateway be imported into Agent Manager?
2. Org level or project level? A project comes from the `gateway.api-platform.wso2.com/project-id` annotation (or `project-id` label), by ID or name, as for LLM proxies and MCP proxies.
3. Which kinds does it refer to (a template, a provider)? They must import before it.
4. What may AMP still change on an import? So far: the description and API keys. Everything else belongs to the gateway.
5. Does its configuration carry credentials, or an `api-key-auth` policy?

If the answer to 1 is no, there is nothing to build. Say in the PR that a gateway push of the kind fails that item while the rest of the batch imports.

## 2. Read the closest importer

An importer implements `kindImporter` (`artifactKind`, `deployed`, `apply`) in `gwsvc/artifact_import.go`. The framework already decodes and caps the archive, strips `secretRef`s, refuses a handle AMP created (`findExisting`), locks the rows, picks the write mode (`decideMetadataWrite`: the newest `deployedAt` wins), records the deployment and status on the gateway, and gives each item its own transaction and result. The importer only writes the kind's own rows. Copy the one closest in shape:

| The kind | Read |
|---|---|
| Has its own table and is never deployed on its own | `templateImporter`, `gwsvc/artifact_import_template.go` |
| Is an org-level artifact deployed on gateways | `providerImporter`, `gwsvc/artifact_import_provider.go` |
| Belongs to a project and refers to another kind | `proxyImporter`, `gwsvc/artifact_import_proxy.go` |
| Is bound per environment, at org or project level | `mcpImporter`, `gwsvc/artifact_import_mcp.go` |

## 3. Guide the change

Give the developer their answers, the importer to copy, and the checklist below with what goes in each file, marking what already exists. Write code only when they ask for it.

### Gateway (wso2/api-platform, `gateway/gateway-controller`)

A miss here is silent: AMP never hears of the artifact, or of its deletion.

- The create handler stores it with `Origin: models.OriginGatewayAPI` and pushes it once deployed (`WaitForDeploymentAndPush`, `pkg/api/handlers/handlerkit/handlerkit.go`).
- The delete handler calls `s.pushArtifactUndeploy(cfg, log)`. Template deletes don't, so a template deleted on a gateway stays in AMP.
- `artifactPushOrder` in `pkg/utils/api_utils.go` puts it after the kinds it refers to.
- `isOrgLevelKind` / `projectIsOptional` in the same file match answer 2, or the gateway refuses to push it without a project.
- The reconnect push (`pushGatewayArtifacts` in `pkg/controlplane/sync.go`) includes it.

### Service

- **Importer** `gwsvc/artifact_import_<kind>.go`:
  - Fail an item with `newItemError` when the gateway should read why. Its text never quotes the configuration, which can hold credentials. Any other error is logged and reported as `import failed`.
  - When `in.Mode` is `skipWorkingCopy`, write nothing to the working copy, but still return `Deployed` and `Content`.
  - New rows get `Origin: gwmodels.OriginGatewayAPI` and `CreatedBy: importedBy`.
  - Credentials are stored sealed, and `Content` holds the sealed reference (`withSealedAuth`), never the pushed value. An `api-key-auth` policy maps to API-key security (`importedLLMSecurity`, `importedMCPSecurity`).
  - Project: `importProjectRef` and `findImportProject`. A push that names another project than the import's fails the item.
  - Check unique keys first, so a clash is an item error rather than a database error (`checkNameVersion` in the MCP importer).
- **Registration:** add it to `importers` in `NewArtifactImportService` and to `importKindOrder`, both in `gwsvc/artifact_import.go`. New constructor arguments go in `gwwire/wire.go`; run `make codegen` for `wire_gen.go`.
- **Model:** add `Imported()` on the kind's `gwmodels` struct. Artifact rows already have `artifacts.origin`; a new `artifacts.kind` value must be added to the `ck_mod_ai_gateway_artifacts_1` check. A kind with its own table needs an `origin` column in `migrations/postgres/001_init.sql`, `migrations/sqlite/001_init.sql`, `schema/001_init.yaml`, `deployments/standalone/db/postgres/schema.sql` and `docs/amp-lite/database-schema.md`.
- **Read-only**, in the kind's service:
  - A save writes only what answer 4 allows.
  - A placement change, deploy, undeploy or restore returns `gwerr.ErrArtifactReadOnly` (403 `ARTIFACT_READ_ONLY`).
  - A delete calls `requireImportUndeployed` (`gwsvc/artifact_guard.go`): 409 `ARTIFACT_DEPLOYED` while a gateway runs it.
  - Controllers map both through `gwctl/artifact_guard_errors.go`.
  - AMP never renders, places or sends an import back. Check that the kind's paths through `gwsvc/gateway_sync.go` and `reconcile/` skip it; `refuseImport` in `reconcile/core.go` refuses an explicit deploy.
- **API:** the kind's document carries `status.origin` and `status.readOnly` (`gwconv/<kind>_document.go`, and `api/openapi.yaml` followed by `make spec MODULE=ai-gateway`). For Delete to be disabled on a list, list rows need `status.gateways`, as `gwsvc/mcp_proxy_gateways.go` does for MCP proxies.

### Console

- `DocumentOrigin` in `console/workspaces/libs/types/src/api/common.ts` already types `status.origin` and `status.readOnly`.
- On the kind's pages:
  - Add a `utils/gatewayManaged.ts` with one message per locked tab and a `deleteHint` (copy `pages/mcp-proxies/src/utils/gatewayManaged.ts`).
  - Show `GatewayManagedNotice` (`libs/views/src/component/GatewayOrigin`) on each locked tab.
  - Let the edit page save only what answer 4 allows.
  - Disable Delete, with the hint as its tooltip, while a gateway runs the import (as in `LLMProviderTable.tsx`).
  - Hide deploy and placement controls.

### Docs

- `docs/amp-lite/ai-gateway.md` → "Artifacts created on a gateway": add the kind to **Kinds**, and change every rule it changes (Read-only, Delete, Console).
- `docs/user-guide.md` → "Create artifacts on the gateway": a sample management API call for the kind, and where it then shows in AMP.

### Tests (the `add-tests` skill says where each runs)

- **Unit** `gwsvc/artifact_import_<kind>_unit_test.go`: invalid configuration fails the item with a readable error; `skipWorkingCopy` writes nothing.
- **Integration** `gwsvc/artifact_import_<kind>_test.go` (`//go:build integration`, run on SQLite and PostgreSQL):
  - The first push creates the item with `origin` `gateway_api`.
  - A newer `deployedAt` replaces it; an older or undated push doesn't.
  - Status `undeployed` marks it UNDEPLOYED and deletes nothing.
  - A missing project fails the item.
  - The stored deployment holds no pushed credential.
- **Refusals** `gwsvc/artifact_import_refusal_test.go`: a handle AMP created is refused, and a removal of it changes nothing.
- **Guards:** 403 on deploy and placement; 409 on delete while deployed, and success after the gateway removes it.
- **Console:** tests for the locked tabs and the disabled Delete.
- **Live:** create the kind on a local stack's gateway with the user-guide sample, and check that it shows read-only in the console, and that deleting it on the gateway reaches AMP.

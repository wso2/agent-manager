# Shadow Agent Discovery

Shadow Agent Discovery finds the agents your organization runs outside Agent Manager: the **unregistered agents**. It finds them in two places.

- **AI platforms** (OpenAI, Anthropic, Amazon Bedrock, Google Agent Platform, Microsoft Foundry). Agent Manager connects to each platform with a read-only credential and calls only the platform's agent listing APIs. Every agent it shows is an agent object the platform itself lists, with the evidence of which listing returned it; usage, logs and model calls are not read, so nothing is inferred or scored.
- **Source code repositories** (GitHub). Agents that exist only in code are found by a scan command the customer runs on their own machine (see [Source code scans](#source-code-scans)). Agent Manager never stores a Git token and never pulls code: the command publishes only the agents it confirms.

## Access

| What | Read | Change |
|---|---|---|
| Platforms catalog, connections, scans, unregistered agents | `amp:shadow-agent:read` | — |
| Add platforms, test, run, delete and clear scans, create scan commands, upload scan results, cancel scans, onboard and delete agents | — | `amp:shadow-agent:manage` |
| Publish the results of a source code scan from the scan command | — | `amp:shadow-agent:publish` |

All three are granted to the Agent Manager Admin role only: connections hold platform credentials. `amp:shadow-agent:publish` is held by the scan token and used by the scan command only: the publish endpoint refuses a user token, even an Admin's. Every change is in the audit trail (`shadow-connection:*` and `shadow-scan-token:issue` are credential operations; `shadow-scan:create`, `shadow-scan:publish`, `shadow-scan:cancel`, `shadow-scan:delete`, `shadow-scan:clear`, `shadow-finding:onboard`, `shadow-finding:delete`, `shadow-finding:clear`). `shadow-scan:publish` covers both the scan command's publish and a console upload, told apart by the actor. `shadow-scan-token:issue` and `shadow-scan:publish` are fail-closed: nothing is issued or saved unrecorded.

## Platforms

The API calls a platform a *provider* (`provider` fields, the `providers` route). The **Sources** tab shows them on three sub-tabs: **AI platforms**, **Source code** and **Inventory** (agents listed in files the customer uploads, shown as **Your inventory** in lists and filters). **Add source** offers the first two; inventory files are uploaded on the **Inventory** sub-tab itself.

| Platform | Credential | What a scan lists |
|---|---|---|
| OpenAI | A read-only project key per project (scope `api.agents.read` or `api.all.read`) | `GET /v1/agents` of each project with a key |
| Anthropic | A key per workspace | `GET /v1/agents?include_archived=true` (Managed Agents) of each workspace with a key |
| Amazon Bedrock | Access key, optionally assuming a cross-account read-only role | Per region: AgentCore runtimes (`ListAgentRuntimes`, `GetAgentRuntime`), AWS Agent Registry agent records (`ListRegistries`, `ListRegistryRecords`) and classic Bedrock agents (`ListAgents`, `GetAgent`, `ListAgentActionGroups`) |
| Google Agent Platform | Service account key | Agent Runtime engines (`reasoningEngines.list`) and Agent Registry agents (`agents.list`) in each project and location |
| Microsoft Foundry | Entra app with the custom role shown in the console | The Foundry projects of each AI Services account and their agents (`GET {projectEndpoint}/agents`), and optionally classic agents (`GET {projectEndpoint}/assistants`) |
| Bring your own inventory | None. Agent Manager calls nothing | Not scanned: the agents of the newest uploaded inventory file, JSON, CSV or Excel (see **Bring your own inventory** below) |
| GitHub (source code repositories) | None stored. For private repositories, the scan command asks for a fine-grained personal access token on the customer's machine: Contents read-only (GitHub adds Metadata read-only). A classic token is not suitable: its `repo` scope also grants write access | Stored: the organization or user account, every repository or a list of them, whether to include private repositories, and whether to read CI pipeline definitions (GitHub Actions workflows). github.com only: self-hosted servers (GitHub Enterprise Server, GHE.com) are not supported |

What is left out, because it is not an agent: an AgentCore runtime whose `serverProtocol` is `MCP` (an MCP server), AWS Agent Registry records of type MCP or gateway (and a record about an MCP runtime), and Google's built-in registry agents.

**OpenAI and Anthropic keys.** Agents are listed per project (OpenAI) or workspace (Anthropic), with that project's or workspace's own key, so a connection needs at least one. There is no Admin API key: it cannot call `GET /v1/agents`, and no other endpoint is called. An Admin key stored by an earlier version is not used and is dropped when the platform is next saved.

The console shows, for each AI platform, what Agent Manager does with each credential, the least privilege to grant (with ready-to-use role and policy documents), the official endpoints, and which evidence each listing provides (**Test connection**). The form's **Test connection** button, when adding or editing an AI platform, tests the values on the form without saving them (`POST .../connections/test`, the same body as a save, with `connectionId` when editing: an empty secret then uses the stored one, unless an endpoint host changed). It stores nothing, not even the test result. Each credential field links to the section of the Shadow Agent Discovery guide on the docs site that says where to find it and links the platform's own pages (`docsPath` in the provider catalog, such as `/guides/shadow-agent-discovery/#openai`; the console prefixes the docs site URL of its version, so the guide can change its links without a product change, and shows no link when no docs site is configured). A source code repository has no credential to test: the scan command checks the token when it runs.

**Endpoints.** Each AI platform connection stores the base URL of every endpoint it calls, prefilled with the official URL or URL pattern (`{region}`, `{location}`). An endpoint can be changed, for example to reach the platform through a proxy; the console warns when a host is not an official one, because the stored credential is sent to it. The HTTP client never follows a redirect to another host, and it connects only to public addresses: a host that is or resolves to a private, loopback or link-local address fails with an error saying the host is not publicly reachable, unless `SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS` is on (see [Configuration](#configuration)). Because the credential goes to these endpoints, an AI platform endpoint must use `https://` unless `SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS` is on (the client then refuses plain `http://` too, so a connection saved earlier with an `http://` endpoint stops sending its key), and editing a connection so that any endpoint, or one region's URL, moves to another host (scheme, host or port; a path change does not count) discards the stored credential: every key must be entered again, or the save is refused. The audit record of the update says so (`endpointsChanged`). A source code repository has no endpoint to set. It is scanned on github.com. An `api` endpoint equal to `https://api.github.com`, which earlier versions stored and returned, is accepted and not stored. Any other is refused. A GitHub connection saved earlier with a self-hosted server's API URL gets no scan command (400) until it is edited and saved, which drops the URL.

**Changes during a scan.** The scan worker keeps a platform's credential and endpoints in memory while it scans that platform. So while a queued or running scan includes a platform, the platform cannot be deleted, and an edit that changes its credential (with the tenant, client, access key ID and role it belongs to) or any endpoint URL is refused (409): cancel the scan first. Removing a project key, region or location that has its own key or endpoint counts as such a change. A rename and the other settings can still be saved. A pending source code scan uses no stored credential, so it does not block: deleting its platform fails it as before.

**Coverage options** (checkboxes, on by default): every Azure subscription the app can read; the Google `global` Agent Registry location and `us`/`eu` multi-regions; Foundry classic agents.

**Bring your own inventory.** For agents that only the customer's own systems know about. Agent Manager publishes a file format instead of an API: the customer fills a file with one row (CSV, Excel `.xlsx`) or one object (JSON) per agent and uploads it on the **Inventory** sub-tab of **Sources** (`POST .../connections/{connectionId}/inventory`). There is no inventory form: the console sends each file to the organization's inventory connection with the newest upload, and creates a `custom` connection named **Your inventory** only when the organization has none. Each file adds to that connection's inventory: an agent whose `id` is already stored is updated, a new `id` is added, and agents not in the file are kept. The tab lists no connections. The connection stores no setting and no credential, has nothing to test, and is never part of a cloud scan (**Run scan** skips it, and naming it in `connectionIds` is refused). The format is served as `inventoryFields` with the provider (`fileUpload: true`), and `GET .../inventory/template?format=json|csv|xlsx` downloads a template with every column and two example agents. Each agent needs an `id` (at most 256 characters) and a `name`; `description`, `source`, `url`, `framework`, `model`, `version`, `status`, `scope`, `ownerName`, `ownerEmail`, `createdAt` (RFC 3339 or `YYYY-MM-DD`; an Excel date cell also works) and `labels` (`key=value` pairs separated by `;` or new lines; in JSON an object) are optional. Column names match ignoring case, spaces, `_` and `-` (`Owner Email` is `ownerEmail`). A JSON file is `{"agents": [...]}` or a bare list. A CSV file is UTF-8 (a BOM is fine) with `,` or `;` between values; an Excel file is read from its first sheet; the old `.xls` format is refused. The format comes from the file name's extension, else from the content. Limits: 5 MB and 5,000 agents (a file with more is refused with how many it lists; the agents past 5,000 are counted, not read, and a JSON file is read one agent at a time); an Excel file may unpack to at most 20 MB, with at most 8 MB for a sheet or the shared strings (150,000 strings), 1 MB for any other XML part and 2 MB for all of them, and its first sheet may have values in at most 200 columns. Control characters other than tab and new line are dropped from every value. Columns that are not in the format are ignored and never stored (the response lists them). A row without an `id` or `name`, or repeating an `id`, is left out; a bad `createdAt`, `url` or label is dropped and the agent kept. Each is reported with its row (the spreadsheet row, the header being row 1; in JSON the position in the list) and whether the agent was left out, the first 50 in the response with the total count. A file that cannot be used at all (too large, unknown format, invalid JSON, no `id` or `name` column, no valid agent) is refused with 400 and nothing is saved. Each upload is a finished scan of the connection (`inventoryUpload: true`), with one call result such as *Uploaded CSV file* (the file name is never stored or logged). An upload scan is never the summary's `latestScan`, so it does not hide a cloud scan in progress, and the connection's `lastUploadAt` keeps the time of its last saved file after its scans are cleared. An upload never marks an agent as no longer present, and the agents it does not list keep their evidence; an agent it lists keeps only this file's evidence (an earlier file's, in another format, is removed); an agent an earlier upload marked as gone is listed again when a file has its `id`. To remove an inventory agent, delete it from the registry; a later file that lists its `id` adds it again. `url` is kept without its query string, fragment and user info.

**Amazon Bedrock form.** Session token and Role to assume are behind **Advanced configuration** (it opens by itself when one of them is set); the AWS STS endpoint is shown under Role to assume. Agent Manager sends no external ID when it assumes the role, so the role's trust policy must not require `sts:ExternalId`. A connection saved with an external ID by an earlier version still loads: the value is no longer sent or shown, and it is dropped on the next save; a create or update that sends `externalId` is refused (400, unknown setting). Under **Services to scan**, each service's endpoint is shown right under its checkbox while it is ticked.

**Services to scan (Amazon Bedrock, Google Agent Platform).** Each listing a connector can skip is a checkbox, on by default, stored as `config.disabledServices` (an absent key means the service is scanned). Bedrock: AgentCore runtimes, AWS Agent Registry, classic Bedrock agents. Google: Agent Runtime engines, Agent Registry (with Agent Runtime unticked, a registry agent that runs on an engine is listed as a registry agent). An unticked service is never called: its endpoint field is hidden, its calls are listed as *skipped (not selected for this platform)*, **Test connection** does not probe it, and the capabilities that need it are dropped. A Bedrock or Google connection needs at least one service. The AWS STS endpoint is shown only when a role to assume is entered, because STS is called only to assume it. Grant the least privilege of the selected services only.

## Scans

**Run scan** scans every AI platform, or the platforms you choose in its dialog; **Scan** on a platform's row in **Platforms** scans that platform only (`POST .../scans`, with `connectionIds` for a choice). A scan lists each connection's agents in the background. One scan per organization can be queued or running at a time; scans are leased in the database, so any service replica can run them and a scan whose worker stopped is picked up again. Each connection runs on its own: a platform that fails, refuses a permission or rate limits fails only its own calls, and the scan result lists the outcome of every call. Retries honour `Retry-After`. GitHub connections are never part of these scans: naming one in `connectionIds` is refused, and they are scanned by their scan command instead.

**Progress.** While a scan runs, its `results` hold one entry per connection, in order, and the scan worker writes them as it goes (at most every 2 seconds, and at once when a connection starts or ends): `queued` until the connection starts, then `running` with its name, provider, `startedAt` and the calls it has made so far (scrubbed like the final result), then its final outcome with `finishedAt`.

**Cancel.** **Cancel scan** on a queued or running scan (`POST .../scans/{scanId}/cancel`) fails it at once, so a new scan can start. A queued scan fails with every connection *cancelled*. A running scan keeps the results and the agents of the connections that finished (they count in its agents); each connection still queued or running fails with *cancelled* and keeps the calls it made. A connection's agents and its final result are saved in one transaction, and only while the scan is running, so a connection the cancel marked *cancelled* never saves agents. The worker notices within a few seconds, stops the connections' calls, and does not overwrite the cancelled scan. A running scan whose connections have all finished is not cancelled (409): its worker is recording it.

Each scan records the agents it found, so **Scans** > **View agents** lists one scan's agents (`GET .../findings?scanId=`).

**Scans** > **Clear scans** (`DELETE .../scans`) deletes the finished scans and their per-scan agent lists. A queued, running or pending scan is kept, and the agents and their evidence are not changed.

**Delete** on a scan's row, or **Delete scan** on the scan's page (`DELETE .../scans/{scanId}`), deletes one finished scan the same way. A queued, running or pending scan must be cancelled first.

**Scans** lists the scans newest first, a page at a time (`GET .../scans?limit=&offset=`; `limit` 1 to 100, default 20). The response has `total`, the count of all the organization's scans, with the `limit` and `offset` used.

## Source code scans

**1. The platform form.** On the add or edit page of a GitHub platform, enter the organization and the repositories, one per line, or tick **Scan every repository** (unticked at first). There is also **Include private repositories**. **Also read CI pipeline definitions** reads pipeline definitions only. A GitHub repository can be given as `owner/name` of the connection's owner; it is stored as the name. **How it works**, next to the platform name, opens the whole flow and the token guidance in a dialog.

**2. The Scan command panel.** Next to the form, the panel builds the command as you type, with the **AI-enhanced detection** and **Upload results directly** switches above it. AI-enhanced detection has the customer's LLM check the matches the rules cannot prove, and the command asks for an LLM API key.

The choices are stored with the scan (`options`). Without AI review, only the agents the rules prove are published.

**3. The command.** **Add platform and get command** (or **Save and get command** when editing) saves the platform and creates the scan (`POST .../connections/{connectionId}/runner-scans`). This creates a `pending` scan, and the console fills the scan ID and image into the command. With **Upload results directly** (off by default) it also creates a scan token valid for 1 hour, for this scan only, and the command carries the Agent Manager address (`AMP_URL`) and a bare `-e AMP_SCAN_TOKEN`, without the token. When that address is a `.localhost` name (a local install, such as the quick start's `api.amp.localhost`), the command also maps the name to the Docker host with `--add-host=<name>:host-gateway`: inside the container the name would otherwise be the container itself, and the upload would never arrive. The console shows the token under the command, in a **Scan token** field of its own, as dots; that field's copy button copies the real token, to paste when the scan asks for it with hidden input. The token is never part of the command, so it stays out of the shell history, the process list and `docker inspect`. If `AMP_SCAN_TOKEN` is already exported in the shell, the bare `-e` passes it and the scan uses it without asking, showing when it expires, so a token left from an earlier scan stands out. Without direct upload no token is created and the command has neither line. The command is shown once: the form locks, and **Done** leaves the page. The token is kept only in the page's memory, never in a URL, storage or the query cache. For a saved platform, **Generate command** on its row in **Platforms** does the same in a dialog. The command is available only where `AMP_SHADOW_RUNNER_ENABLED` is on (see [Configuration](#configuration)); otherwise the platform is saved and getting the command answers 503.

A source can have 5 scan commands generated a minute, and an organization 20. More are refused (429) until the minute is over. Each service replica keeps its own count.

The command has one option per line; values you entered are shell-quoted:

```bash
docker run --rm -it \
  --user "$(id -u):$(id -g)" \
  -v "$PWD:/out" \
  -e AMP_URL=<amp-url> \
  -e AMP_SCAN_TOKEN \
  <scanner-image> scan \
  --scan-id <scan-id> \
  --github-org <organization> \
  --repos=<repositories> \
  --include-private \
  --read-ci \
  --ai-review
```

| Platform | Options |
|---|---|
| GitHub | `--github-org <organization>`; `--all-repos` or `--repos=a,b`; `--include-private`; `--read-ci`. github.com only: the console never passes `--github-api-url` |
| Any | `--ai-review` with AI review |

The scan command's image (`AMP_SHADOW_RUNNER_IMAGE`) is `ghcr.io/wso2/amp-agent-discovery-scanner`, with a version of its own (`"agent-discovery-scanner"` in `.github/release-config.json`), published by its own workflow and always on the public registry, because the customer's machine pulls it with no sign-in. The Helm chart and a published service image both name that version and the digest it was published with, so the command runs that exact image (`...:0.1.1@sha256:...`) even if the tag is pushed again. Local Docker Compose builds the runner from the same checkout.

**4. On the customer's machine.** With direct upload the command asks for the scan token, with hidden input, unless `AMP_SCAN_TOKEN` is already exported in the shell (without a terminal it then stops). It then asks for the Git token (for GitHub, only when private repositories are included) and for the LLM API key (only with AI review). It lists the repositories it will scan and asks to confirm, scans them, deletes the code, and saves a results file (`results-<scanId>.json`, next to `report.json`) holding only the confirmed agents, with the names of the repositories it scanned and could not scan. With a scan token it then offers to publish the results itself. Otherwise, or later, **Upload results** on the scan in **Scans** uploads the file as the signed-in user. The agents appear in **Unregistered Agents** as code agents.

**Pending scans.** The scan worker never runs a pending scan, and it does not count as the organization's queued or running scan. A pending scan (*Waiting for results*) never expires: it ends when its results are published or uploaded, or when **Cancel scan** fails it with *cancelled: no results uploaded*. It also fails when it can no longer get results: with *superseded: a newer scan published results* when a newer scan of the same platform publishes (in the same transaction as that publish), and with *platform deleted: no results uploaded* when its platform is deleted (scans have no foreign key to their platform, so they are kept). Scans an earlier version failed with *expired: no results within 1 hour* keep that result. **Clear scans** keeps pending scans.

**Publish rules.** They apply alike to the scan command's publish and to a console upload.

- A publish is refused (409) when the scan was cancelled, superseded or expired, or a newer scan of the same platform has already published. A cancelled, superseded or expired newer scan published nothing, so it does not count. A newer scan is one created later that has finished.
- A repeat of the publish that finished the scan, with the scan's own token and the same request body (the command retries when the answer was lost), saves nothing and gets 200 with the saved status and agent count. The scan stores the SHA-256 of that body for this. Any other publish to a finished scan is refused (409): a different body, a publish to a scan whose results file was uploaded from the console, or a console upload. The save finishes even when the command goes away mid-request, so its retry gets the saved outcome.
- A publish with a scan token is also refused (409) for a scan created more than 1 hour ago, when its own token has expired. Its results file can still be uploaded from the console.
- The scan becomes **succeeded**, **partial** when some repositories failed or agents could not be marked as no longer present (see below), or **failed** when every repository failed.
- When a GitHub platform lists its repositories and the command scanned fewer (for example `--repos=a` on a platform that lists `a`, `b` and `c`), the result says so, for example *2 of 3 listed repositories were not in this scan; their agents were kept*. The scan stays **succeeded**: a narrower scan is the user's choice. A platform of every repository lists none, so it has no such note.
- An agent the command did not publish is marked as no longer present only in repositories the scan finished. The repositories it could not scan keep their agents and evidence. For a GitHub list of repositories, a configured repository the command did not report as scanned is kept too.
- Nothing is marked as no longer present when the command could not list every repository. New agents are still saved.
- Repository names are normalised like an agent's scope: cut to 256 characters, and for GitHub the `organization/` prefix is dropped and the name is lowercased.

The scan's API response (`GET .../scans/{scanId}`) lists the scanned and failed repositories, with each failure's reason.

## Unregistered agents

Each agent is keyed by its platform, its kind and the platform's own ID of it (an agent ID, a runtime ARN, an engine resource name, or the scan command's ID of a code agent). The kinds are **runtime** (an AgentCore runtime or a Google Agent Runtime engine), **platform agent** (any other agent object a platform lists) and **code agent** (`code_agent`, shown as *Agent in code*: an agent a source code scan found in a repository). A source code repository keeps only code agents, and an AI platform only runtimes and platform agents. Evidence about the same agent from two listings is one agent: an AWS Agent Registry record whose provenance names an AgentCore runtime is merged into the runtime, and a Google Agent Registry entry for an engine is merged into the engine.

**No duplicates.** The **Unregistered Agents** tab (`GET .../findings`) shows each agent once, however many connections found it (two connections to the same OpenAI organization, say): the row is the agent as the connection that saw it last reports it, and **Source** lists every connection. The list shows the most recently seen agents first. The summary counts each agent once too. Filter by platform or onboarding at the top right, or search by name, platform ID or scope.

**Onboarding as an external agent.** **Onboard as external agent** on an agent's page shows what onboarding does and the steps that follow, then registers the agent as an externally-hosted agent in a project (the same request as the console's Register an agent page) and links the unregistered agent to it (`POST .../findings/{findingId}/onboarding` with `projectName` and `agentName`; the registered agent must exist in that project). The link is the agent's: it holds for every connection that found it, a connection that finds it later inherits it, and an agent is onboarded once. The **Onboarding status** column shows Onboarded or Not onboarded, filter with `onboarded=true|false` (the tab shows Not onboarded by default), and the agent's page links to the registered agent. The workload keeps running where it is; set it up with `amp-instrument` and route its model calls through an organization LLM provider from the registered agent's pages.

**Deleting agents.** Each row has a delete button (`DELETE .../findings/{findingId}`): it deletes the agent and its evidence for every connection that found it. **Delete all**, at the top right (`DELETE .../findings`), deletes every agent of the organization, whatever the filters show, including the agents their platforms no longer list; it returns how many agents it deleted. Platforms and scan history are kept, and nothing changes on the platforms: a later scan lists an agent again if a platform still has it.

**Only agents that exist.** When every listing of a connection succeeds completely, an agent of that connection the scan did not return is marked as no longer listed (`present: false`): it was deleted at the platform, or is no longer in the connection's scope (a removed project key, region or service). The tab shows only agents that are still listed. A scan with a failed or incomplete listing (an error, a refused permission, a page limit) marks nothing, so a platform error never hides an agent. For source code scans, see the publish rules above.

**Evidence.** Each agent shows the listing that returned it, the exact condition in the platform's field names, and what was observed (such as a runtime's status). A Foundry *external* agent is also flagged as a *possible duplicate* of an agent from another platform with the same name (Foundry stores no endpoint for external agents, so they are never merged). Code agents are not matched by name against Foundry external agents.

Each piece of a code agent's evidence has one of twelve codes, `github.d1_agent_dependency` to `github.d12_developer_tooling`, with the file it was found in:

| Code | Evidence |
|---|---|
| `d1_agent_dependency` | A manifest or lockfile declares an agent framework (LangChain or LangGraph, CrewAI, AutoGen, Semantic Kernel, Microsoft Agent Framework, OpenAI Agents SDK, Google ADK, Spring AI) |
| `d2_agent_import` | A source file imports an agent framework |
| `d3_mcp_client_config` | An `.mcp.json` or `mcp.json` file, or an MCP client section in a Spring `application.yml` |
| `d4_mcp_client_code` | A source file creates an MCP client |
| `d5_a2a_artifact` | A `.well-known/agent-card.json` file, or a dependency on or import of the A2A SDK |
| `d6_agent_platform_iac` | Terraform, CloudFormation or Bicep declares an agent platform resource |
| `d7_tool_calling` | A source file passes tool definitions to a model SDK call |
| `d8_mcp_server_code` | A source file creates an MCP server |
| `d9_agent_definition` | A `*.prompty` or `agent.yaml` file |
| `d10_model_sdk` | A manifest or lockfile declares a model SDK and no agent framework |
| `d11_llm_env_var` | A model provider variable name (never its value) in a CI pipeline definition |
| `d12_developer_tooling` | A `.vscode/mcp.json`, `.cursor/mcp.json`, `AGENTS.md` or `CLAUDE.md` file; context only, not an agent on its own |

These are evidence codes only: an agent is published because the rules proved it or AI review confirmed it, never by a score.

**Details.** An agent shows what its listing reports, through an allow-list: model, framework, kind, version, status, tools and MCP servers (type and name; server label and URL origin), skills, image, source repository, region or location, project or workspace, execution role, protocol, labels and the platform's short description. Owner details are shown only when the agent listing reports who created the agent. A code agent also has the `reviewedBy` attribute in the API: who confirmed it (`rules` or `ai_review`). It can also have what deploying it needs: `branch` (the default branch scanned), `projectPath` (its project folder from the repository root, such as `/` or `/samples/support-agent`) and `language` (`python`, `typescript`, `javascript`, `csharp` or `ballerina`). The console shows it as **Confirmed by**: Rules or AI review. With AI review, the agent detail page notes that AI review can make mistakes.

## Data retention

| Data | Kept |
|---|---|
| Platform secrets | Never in plain text: stored AES-GCM encrypted with `ENCRYPTION_KEY`, never returned, logged or audited; the API shows only a redacted hint. A source code repository stores none |
| Git tokens, LLM API keys, source code | Never sent to or stored by Agent Manager: the scan command asks for the keys on the customer's machine. The code is never sent to Agent Manager; with AI review, it goes only to the customer's own LLM |
| Scan tokens | Never stored or audited: returned once, to the console. The scan keeps only the token's SHA-256, to bind it to the scan |
| Instructions, system prompts, tool schemas and definitions, environment variable values, MCP headers, descriptions marked sensitive | Never decoded, stored or logged |
| Agent details | The allow-listed attributes above; MCP and agent URLs reduced to scheme and host; a repository URL to scheme, host and path |
| Evidence | Evidence code, source (for a code agent, the file path) and observed flags, counts and short labels |
| Source code scans | The names of the scanned and failed repositories, and each failure's reason |
| Inventory files | Never stored: only the format's fields of each agent are kept; other columns and the file's name are dropped |

Error messages and failure reasons are scrubbed of anything that looks like a credential.

## API

All under `/api/v1/orgs/{orgName}/shadow-agents` (see `docs/api_v1_openapi.yaml`, tag *Shadow Agent Discovery*): `providers`, `summary`, `connections` (+ `/test`, `/{id}`, `/{id}/test`, `/{id}/runner-scans`, `/{id}/inventory`), `inventory/template`, `scans` (+ `/{id}`, `/{id}/results`, `/{id}/cancel`; `GET` takes `limit` and `offset` and returns `total`; `DELETE` clears the finished scans, and `DELETE /{id}` deletes one), `findings` (+ `/{id}`, `/{id}/onboarding`). A JSON request body is at most 1 MiB (413 above it), except a scan publish or results upload (8 MiB, below).

**`POST .../connections/{connectionId}/runner-scans`** (`amp:shadow-agent:manage`) creates a pending scan of a GitHub connection and, with `directUpload`, its scan token. Request: `{"aiReview": true, "directUpload": false}` (`directUpload` is optional and defaults to `false`, and is stored in the scan's `options`). Response (201, `Cache-Control: no-store`): `{scanId, token, expiresAt, ampUrl, image}`, the parts the console builds the command from; `token` and `expiresAt` only with `directUpload`. Without it no token is obtained, and the scan is recorded as `shadow-scan:create`, not `shadow-scan-token:issue`. 400 for any other platform, and for a GitHub connection still saved with a self-hosted server's URL; 404 for an unknown connection; 503 when source code scans are turned off or not set up (the message says what to set), when the identity provider is unavailable, or when the audit trail is unavailable.

**`POST .../connections/{connectionId}/inventory`** (`amp:shadow-agent:manage`) saves a Bring your own inventory file: `multipart/form-data` with the file in a part named `file`. Response (200): `{scan, agentsRead, agentsSaved, leftOut, problems: [{row, message, leftOut}], problemCount, ignoredColumns}`, where `scan` is the finished scan the upload created. 400 when the file cannot be used (its message is plain, for the user); 404 for an unknown connection or one that is not Bring your own inventory; 503 when the audit trail is unavailable (the upload is recorded fail-closed as `shadow-inventory:upload`), or with `Retry-After: 30` when Agent Manager is busy saving other uploads (see `SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS` in [Configuration](#configuration)). The route allows 2 minutes to read the request and 5 minutes to answer, longer than the server's `HTTP_READ_TIMEOUT_SECONDS` and `HTTP_WRITE_TIMEOUT_SECONDS`; behind the Helm chart's gateway, the HTTPRoute request timeout (`agentManagerService.ocIngress.requestTimeout`, 60 s by default, `templates/oc-ingress.yaml`) still caps the whole upload. **`GET .../inventory/template?format=json|csv|xlsx`** (`amp:shadow-agent:read`) downloads `agent-inventory-template.<format>`.

**`POST /api/v1/shadow-agent-publisher/scans/{scanId}/results`** is the scan command's publish endpoint. Like the build publisher, it is not in the OpenAPI spec. It admits only a scan token: one this service obtained with the scan client (`AMP_SHADOW_RUNNER_CLIENT_ID`) for one organization, holding `amp:shadow-agent:publish` and no other scope. A user token is refused (403), whatever its role, and so is a token of this service's own client (`IDP_CLIENT_ID`), even with that scope alone. The organization comes from the token, never from the request. The token publishes only to the scan it was issued for: the scan stores the token's SHA-256, and a publish whose token does not match it, or to a scan created without one, is refused (403). Cancelling a scan therefore also ends its token's use.

```json
{
  "complete": true,
  "scannedRepositories": ["support-bot"],
  "failedRepositories": [{ "name": "legacy-app", "reason": "clone failed" }],
  "agents": [{
    "externalId": "support-bot:src/agent.py:SupportAgent",
    "name": "SupportAgent",
    "repository": "support-bot",
    "attributes": { "framework": "langgraph", "reviewedBy": "rules", "branch": "main", "projectPath": "/", "language": "python" },
    "evidence": [{ "code": "github.d2_agent_import", "source": "src/agent.py", "observed": { "imports": 1 } }]
  }]
}
```

- `complete`: the command could list every repository the connection's settings name.
- Repository names are GitHub repository names.
- Limits: a body of at most 8 MiB (413 above it); at most 5000 agents, 10 pieces of evidence per agent, 5000 names in each repository list and 1,000,000 JSON values in all agents' attributes and evidence (400 above them). The most evidence rows one upload saves stays 50,000, and 5000 agents matches the inventory file limit. The body is read one agent, name and piece of evidence at a time: past a limit nothing more of that list is kept, but its items are still counted, so the refusal states the real count and what to do (for example *These results list 6000 agents. One scan can take at most 5000. Split the repositories across more than one GitHub source.*). Anything but white space after the object is refused (400).
- The whole publish is rejected (400) when one agent is invalid: no `externalId`, an `externalId` repeated, no `repository`, no evidence, an evidence code that is not one of the connection's platform's codes, or `attributes.reviewedBy` missing or not allowed (`ai_review` needs a scan created with AI review). Attributes outside the allow-list are dropped, and so is an attribute of the wrong shape: `tools` is a list of `{type, name}`, `mcpServers` a list of `{label, origin}`, `skills` and `protocolType` lists of strings, `labels` an object of strings, and every other attribute a single value. `branch`, `projectPath` and `language` are kept only when valid: `branch` at most 255 characters of `A-Z a-z 0-9 . _ / -`, with no `..`, no leading `-`, and no empty or dot-led part; `projectPath` `/` or a path of at most 1024 such characters that starts with `/`, with no `.`, `..` or empty segment and no trailing `/`; `language` one of `python`, `typescript`, `javascript`, `csharp` and `ballerina`. Unknown request fields are ignored.

Response (200): `{"scanId": "…", "status": "partial", "findingsCount": 1}`, the scan's new status and the number of agents saved. 403 when the token was not issued for this scan; 404 when the scan is not a source code scan of the token's organization or source code scans are turned off; 409 under the publish rules above; 503 when the audit trail is unavailable, or with `Retry-After: 30` when Agent Manager is busy saving other uploads (the scan command tries again, waiting at least as long as `Retry-After` asks). The route allows 2 minutes to read the request and 5 minutes to answer, as the inventory upload does, and so does the console upload below.

**`POST .../scans/{scanId}/results`** (`amp:shadow-agent:manage`) uploads the `results` object of a results file, as the signed-in user, for a pending source code scan of the organization in the path. The body, limits, checks, response and errors are those of the publish endpoint above; only the authentication differs, and there is no scan token time limit.

**`POST .../scans/{scanId}/cancel`** (`amp:shadow-agent:manage`) cancels a scan and returns it (200). A pending source code scan fails with *cancelled: no results uploaded*; a queued or running scan fails as described in [Scans](#scans). 404 for an unknown scan; 409 when it has already finished.

**`DELETE .../scans/{scanId}`** (`amp:shadow-agent:manage`) deletes a finished scan and its per-scan agent list (204). The agents and their evidence are kept. 404 for an unknown scan; 409 when the scan is pending, queued or running: cancel it first.

## Configuration

Shadow Agent Discovery and the Agent Registry are off until `SHADOW_AGENTS_ENABLED` (Helm `agentManagerService.config.shadowAgents.enabled`) is `true`. While off, their API answers 404 (including `view=registry` on the agent list and agent), no shadow scan runs, the shadow tables are never read (deleting an agent still clears its discovered-agent link, so nothing stale shows when it is turned back on), the Thunder sync adds none of their resources, scopes or scan client (and removes nothing), and the console hides both. Every other setting below takes effect only while it is on.

Source code scans need the settings below (the last row is for AI platform connections). While `AMP_SHADOW_RUNNER_ENABLED` is off, or without `SERVER_PUBLIC_URL`, the scan client or an image, `runner-scans` answers 503 with the reason, and the rest of Shadow Agent Discovery works. The service still starts.

The scan token is printed in the customer's terminal and is valid for an hour, so it comes from a client of its own: the scan client holds `amp:shadow-agent:publish` and nothing else, and no other service trusts it. This service's own client (`IDP_CLIENT_ID`) is never used, because other services trust it by client ID. There is no fallback: while the scan client is unset, is `IDP_CLIENT_ID`, or is the token's audience and `KEY_MANAGER_AUDIENCE` does not admit it, scan commands stay off.

| Setting | Helm value (`agentManagerService.config.`) | Use |
|---|---|---|
| `SHADOW_AGENTS_ENABLED` | `shadowAgents.enabled` (default `false`) | Turns on Shadow Agent Discovery and the Agent Registry together |
| `SERVER_PUBLIC_URL` | `serverPublicURL` | Required. The Agent Manager address in the command (`AMP_URL`) |
| `IDP_TOKEN_URL` | `oidc.tokenUrl` | Required. The token endpoint the scan token is obtained from |
| `AMP_SHADOW_RUNNER_CLIENT_ID` | `shadowRunner.clientId` (chart default `amp-shadow-scan-client`) | Required. The scan client the scan token is issued to. The identity provider must grant it `amp:shadow-agent:publish` and nothing else (the bundled Thunder chart creates `amp-shadow-scan-client` with a role of its own). It must not be `IDP_CLIENT_ID`. Without a resource, `KEY_MANAGER_AUDIENCE` must admit it; the chart's default `keyManager.audience` does |
| `AMP_SHADOW_RUNNER_CLIENT_SECRET` | Secret `amp-platform-oauth`, key `AMP_SHADOW_SCAN_CLIENT_SECRET` (optional) | Required. The scan client's secret. The installer generates it with the other client secrets. The reference is optional, so an install without the key starts with scan commands off |
| `AMP_SHADOW_RUNNER_ENABLED` | `shadowRunner.enabled` | Turns on scan commands and result publishing. The chart turns it on (`true`); without the chart the default is `false`. While off, Generate command (`runner-scans`) answers 503 and publishing answers 404 |
| `AMP_SHADOW_RUNNER_IMAGE` | `shadowRunner.image.repository`, `shadowRunner.image.tag`, `shadowRunner.image.digest` | The command's image. The chart gives `ghcr.io/wso2/amp-agent-discovery-scanner` with the runner's own version, pinned by its digest; `global.ampImageRegistry` does not apply. A mirror sets repository and tag, and a mirror that rebuilds the image sets its own digest, or `""` to use the tag alone. Without the chart a published service build (a release `v<version>`, or a `0.0.0-dev-`, `0.0.0-snapshot-` or `0.0.0-dryrun-` build) defaults to the same image and digest. A source build has no default, so scan commands stay off until it is set. Local Docker Compose sets `amp-agent-discovery-scanner:dev`, built from the same checkout |
| `AMP_SHADOW_RUNNER_AMP_URL` | (environment only) | Optional. The Agent Manager address in the command (`AMP_URL`) when the command's container reaches this service elsewhere than `SERVER_PUBLIC_URL`. Local Docker Compose sets `http://host.docker.internal:9000`, because `localhost` inside the container is not the host. Empty uses `SERVER_PUBLIC_URL` |
| `AMP_SHADOW_RUNNER_RESOURCE` | `shadowRunner.resource` | Optional RFC 8707 resource indicator the token is requested for. It becomes the token's audience, so `KEY_MANAGER_AUDIENCE` (`keyManager.audience`) must admit it; startup checks. Empty requests none, and the audience is `AMP_SHADOW_RUNNER_CLIENT_ID` |
| `AMP_SHADOW_RUNNER_ORG_TOKEN_ENDPOINT_ENABLED` | `shadowRunner.orgTokenEndpointEnabled` (chart default `false`) | Where the scan token is requested. It applies to the scan token only. Default `true`: from the organization token endpoint (`IDP_TOKEN_URL` with `/ou/<ouId>` inserted before `/oauth2/token`), for multi-org deployments such as WSO2 Cloud; the identity provider must serve it. The on-prem Helm chart sets `false`, since it runs a single organization and Thunder 1.x has no such endpoint: the token then comes from `IDP_TOKEN_URL` itself and names the scan client's own organization only |
| `SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS` | `shadowAgents.maxConcurrentUploads` (default `2`) | How many source code scan publishes, results uploads and inventory uploads one service process reads and saves at once. Each holds its agents in memory until they are saved, so with the chart's 512 MiB memory limit keep the default. One more is answered 503 with `Retry-After: 30`: its body is read past, up to its route's limit, but not kept or decoded, and the scan command tries again |
| `SHADOW_AGENTS_ALLOW_PRIVATE_ENDPOINTS` | `shadowAgents.allowPrivateEndpoints` | For AI platform connections, not source code scans. Lets their endpoints reach private, loopback or link-local addresses, and use plain `http://`. Default `false`, so an organization admin cannot point a connection at this service's own network. The connections' client also ignores `HTTPS_PROXY`, so turn it on where a platform is reached through a private gateway or an egress proxy |

## Upgrading an existing installation

For Shadow Agent Discovery and the Agent Registry, `helm upgrade` applies everything they need:

- The database migration (060) runs with the chart's migration job.
- The new Helm values (`shadowRunner`, including `shadowRunner.orgTokenEndpointEnabled`) have defaults.
- The Thunder sync job (`amp-thunder-sync`) runs after every install and upgrade of the `wso2-agent-manager` chart. Thunder's own setup runs only on a fresh install, so the job adds what an upgraded install lacks: the new scopes on **Agent Manager API** (`amp-resource-server`), their permissions on the **Agent Manager Admin** role, the scopes on the Agent Manager applications, and the scan client `amp-shadow-scan-client` with its role. The Shadow Agent Discovery and Agent Registry scopes and the scan client are added only while `SHADOW_AGENTS_ENABLED` (`shadowAgents.enabled`) is `true`; otherwise the job adds the rest, such as Events, and removes nothing. It adds only what is missing and changes nothing else. On a Thunder the Agent Manager bootstrap did not set up (no `urn:wso2:amp` resource server), it changes nothing and logs a warning, and the upgrade goes on. A refused sign-in, such as a wrong client secret, fails the job at once. `thunderSync.enabled=false` turns it off.

**The manual step: sign out of the console and sign in again**, so the new token carries the new scopes. Until then, Admins do not see Shadow Agent Discovery or the Agent Registry.

**Source code scans need the scan client's secret.** The quick-start installer adds the key `AMP_SHADOW_SCAN_CLIENT_SECRET` to the `amp-platform-oauth` Secret. With a plain `helm upgrade`, add that key with a random value to the Secret in the Thunder namespace (`amp-thunder`) and in the Agent Manager namespace, then run `helm upgrade` of the `wso2-agent-manager` chart again. The sync job then creates the scan client. Restart agent-manager-service so it reads the secret. Until then, the sync job logs that it skipped the scan client, and scan commands stay off.

If you set `keyManager.audience`, add `amp-shadow-scan-client` to it.

## Limits

- An agent is found only where the connection can list it: an OpenAI project or Anthropic workspace without a key, a region or location not configured, or an unticked service is not listed.
- Agent Manager cannot tell which OpenAI projects or Anthropic workspaces have no key: add a key for each one to scan.
- Some platform fields (such as the AWS Agent Registry provenance and the Google `RuntimeReference`) are not documented exhaustively; connectors parse them leniently and record a call as `unsupported_response` when a response no longer has the documented shape.
- A code agent is found only in the repositories the scan command scanned, and only when it runs: Agent Manager does not scan repositories on its own.
- A platform reply is read up to 32 MiB and 100,000 JSON values (each list, object and comma counts), the AWS and Azure SDKs' replies included. A larger reply fails that call with *response larger than the allowed size* or *the response holds more than 100000 items*; the scan is **partial** and no agent is marked gone. OpenAI, Anthropic, Microsoft Foundry and Google Agent Engine agents are listed 20 to a page, since each carries its tools' schemas.
- AI review can make mistakes.
- **Test connection** (`POST .../connections/{connectionId}/test`, and `POST .../connections/test` for the values on a form) can run 5 times a minute for a source and 20 times for an organization, counted apart from scan commands. Both routes share the count: a form test of a saved source counts for that source and the organization, and one of a new source for the organization only. More are refused (429) until the minute is over. Each service replica keeps its own count.
- The Agent Registry (`view=registry` on the agent list and agent, which read the Platform API and look up creators in Thunder) takes 60 requests a minute for an organization, the list and agent pages counted together. More are refused (429) until the minute is over; the views without `view=registry` are not limited. Each service replica keeps its own count.
- Memory: a scan publish or results upload is at most 8 MiB, an inventory file 5 MB and any other request body 1 MiB, and at most `SHADOW_AGENTS_MAX_CONCURRENT_UPLOADS` of the first two kinds are saved at once. The Helm chart also gives the service its memory limit (`AMP_MEMORY_LIMIT_BYTES`, from `resources.limits.memory`), and the service sets the Go runtime's soft memory limit to 90% of it unless `GOMEMLIMIT` is set.
- A scan token is valid for 1 hour, and each scan accepts one publish or upload: run each command once, and get a new one with **Generate command**.

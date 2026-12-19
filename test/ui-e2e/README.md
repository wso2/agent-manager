# Console browser journeys (Playwright)

Browser end-to-end tests for the ACP console, run with Playwright in Chromium against the Docker Compose stack (`deployments/compose`), where `acp` serves the console on the API's port. Each journey asserts what the user ends up seeing, and reads the result back through the API where the UI's word alone would not prove it.

This package has its own `package.json` and lockfile; it is not part of the console's pnpm workspace.

## Journeys

| Spec | Journey |
|---|---|
| `sign-in.spec.ts` | File sign-in: sign in through the form (and a wrong password refused), then the organization overview. Identity provider: a deep link while signed out goes to ThunderID's sign-in page and back, and a wrong password is refused there |
| `projects.spec.ts` | Create, edit and delete a project |
| `external-agent.spec.ts` | Register an external agent and copy its token from the setup drawer |
| `llm-provider.spec.ts` | Add an organization LLM provider and attach it to an agent; the LLM proxy that creates issues an API key and the provider lists the agent as a consumer |
| `event-subscriptions.spec.ts` | Add a Slack destination, then an organization event subscription whose events are picked from the Events list; both read back through the API |
| `gateways.spec.ts` | Register a self-hosted gateway, issue and revoke a registration token, remove the gateway |
| `members.spec.ts` | Invite a user by email; add a user, assign a role, see both in the member list. Identity provider only: with file sign-in there are no users, groups or roles |
| `subscription-plans.spec.ts` | Create a plan with a tool-call limit; edit its description and switch its status; an MCP server offers it but never a deprecated plan; deprecate it, after which it is read only and its offer stays; another plan is offered beside it, and removing the deprecated one asks first, then saves. The MCP server step is skipped when no active gateway serves the default environment |
| `portal-add.spec.ts` | Add an API portal with an access key made in the portal, refuse the same portal twice, replace the key through Edit |
| `portal-events.spec.ts` | Issue a portal's webhook secret (value shown once), rotate it, delete a version, and see how to add the webhook in the portal |
| `mcp-listing.spec.ts` | Publish an MCP server to a portal from its Publish tab: edit the draft (details, tools, landing page, thumbnail), publish, republish, deprecate, unpublish, then publish again |
| `agent-listing.spec.ts` | An external A2A agent whose card nobody can read: its Publish tab asks for a card URL, the listing page keeps Publish off, and the API refuses to publish a draft without a card. With `A2A_AGENT_CARD_URL`: route the agent through the gateway, load its card into the draft, publish from the listing page and unpublish |

The console has no page of its own that creates a project-level LLM proxy; attaching a provider to an agent creates one, so `llm-provider.spec.ts` covers it there.

## Run it

```bash
make up                       # at the repository root: the stack with the console, file sign-in
cd test/ui-e2e
npm ci
npx playwright install chromium
npx playwright test
```

The suite runs against a stack with file sign-in (`auth.mode: file`, the default), or with `ACP_AUTH_MODE=idp` against one signed in through ThunderID (`auth.mode: idp`, with the ThunderID overlay `.github/compose/thunder.yml`), the way CI runs it:

```bash
cd deployments/compose
bash ../../.github/scripts/compose-ci-settings.sh idp > ci-settings.yml
docker compose -f docker-compose.yml -f docker-compose.build.yml -f ../../.github/compose/thunder.yml -f ci-settings.yml up -d --build --wait
cd ../../test/ui-e2e
ACP_AUTH_MODE=idp ACP_ADMIN_PASSWORD=admin npx playwright test
```

With `ACP_AUTH_MODE=oidc` it runs against one signed in through an OpenID Connect provider that isn't ThunderID (`auth.mode: idp` with `idp.provider: oidc`): the mock provider of `.github/compose/oidc.yml`, as CI's `UI E2E (oidc)` lane does. Its login form takes any user name. Specs that need ThunderID's users, groups and roles skip.

```bash
cd deployments/compose
bash ../../.github/scripts/compose-ci-settings.sh oidc > ci-settings.yml
docker compose -f docker-compose.yml -f docker-compose.build.yml -f ../../.github/compose/oidc.yml -f ci-settings.yml up -d --build --wait
cd ../../test/ui-e2e
ACP_AUTH_MODE=oidc ACP_ADMIN_PASSWORD=admin npx playwright test
```

With an identity provider, global setup signs the admin in through the console's redirect to ThunderID (or the mock provider) in a browser and keeps the session the console stored, and the `api` fixture uses a token of the API's machine client (`acp-api-client`, client_credentials). Settings, all optional:

| Variable | Default | Meaning |
|---|---|---|
| `ACP_BASE_URL` | `http://localhost:$ACP_API_PORT` | Where the console and API are served |
| `ACP_API_PORT` | `9000` | Used when `ACP_BASE_URL` is unset |
| `ACP_ADMIN_PASSWORD` | read from the running `acp` container | The admin's password, found the way `deployments/compose/scripts/smoke.sh` finds it |
| `COMPOSE_PROJECT_NAME` | `acp` | The Compose project whose `acp` holds the generated password |
| `ACP_ORG` | `default` | The organization the journeys run in |
| `ACP_AUTH_MODE` | `file` | How the stack signs people in: `file`, `idp` or `oidc` |
| `ACP_THUNDER_URL` | `http://thunder.acp.localhost:8080` | ThunderID, with `idp` |
| `ACP_OIDC_URL` | `http://oidc.acp.localhost:8090/acp` | The mock provider's issuer, with `oidc` |
| `ACP_IDP_CLIENT_ID`, `ACP_IDP_CLIENT_SECRET` | `acp-api-client`, `acp-api-client-secret` | The API's machine client in ThunderID, with `idp`; the secret is the CI settings' |
| `PORTAL_URL` | `https://host.docker.internal:19543` | An API portal the stack can reach, for the portal specs |
| `PORTAL_PUBLIC_URL` | `https://localhost:19543/api-portal/default` | The same portal as the browser reaches it |
| `PORTAL_SHARED_KEY` | | An access key the portal accepts; without it the portal specs are skipped |
| `MCP_SERVER` | `deepwiki` | A deployed organization MCP server with tools, for `mcp-listing.spec.ts` |
| `A2A_AGENT_CARD_URL` | | A public A2A agent's card URL, for the publish journey of `agent-listing.spec.ts` (the portal must have agents turned on); without it that journey is skipped |

An organization can register a portal only once, so the portal specs are their own project, `portal`, which runs them one at a time. A new spec that registers `PORTAL_URL` belongs there too (`portalSpecs` in `playwright.config.ts`).

`npx playwright test --headed`, `--ui` and `--debug` help while writing a spec. After a failure, `npx playwright show-report` opens the report, with a trace and a screenshot for each failed test.

## Writing a spec

- One page object per page, in `pages/`. Find elements by role and accessible name (`getByRole`, `getByLabel`); no CSS or test-id selectors. A control the browser cannot name is an accessibility bug: give it an `aria-label` in the component.
- Import `test` and `expect` from `support/fixtures.ts`. It starts every test signed in as the admin (global setup signs in once and stores the console's session) and gives each worker its own project (`workerProject`) and an API client (`api`) for setting up, cleaning up and reading back.
- Name what you create with `uniqueName()` (prefix `uie2e-`), and remove it in `afterAll` through `api`, so a failed run leaves nothing a rerun trips over.
- Wait on what the user sees (`expect(...).toBeVisible()`, `expect.poll` for API read-back), never on time.
- Specs that sign in themselves import `test` from `@playwright/test` instead, so they start signed out.
- A journey that only makes sense with one sign-in mode skips the other with `test.skip(authMode !== ...)`.

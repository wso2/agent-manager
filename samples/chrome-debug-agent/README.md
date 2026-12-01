# Governed Chrome Debug Agent

An agent that opens web pages in a real Chrome, investigates why they are broken
(console errors, failed or slow requests, layout, performance) and reports a
diagnosis. It can click to reproduce a problem, but only through a Go harness that
checks, records and can stop every action.

> **Status: build step 1 done, step 2 partly.** The governed pipeline runs end to
> end against a real Chrome: curated tools, policy with modes and risk classes,
> re-check before clicking, a hash-chained ledger file, evidence screenshots,
> session ownership and kill. See [Implementation status](#implementation-status)
> for what is built and what comes next. Items marked **Verify in spike** are
> assumptions not yet confirmed.

Built with Go, LangGraphGo (a community Go port of LangGraph) and
[chrome-devtools-mcp](https://github.com/ChromeDevTools/chrome-devtools-mcp), deployed
on WSO2 Agent Manager with the Docker build type.

## Contents

- [Run it locally](#run-it-locally)
- [Deploy on Agent Manager](#deploy-on-agent-manager)
- [Implementation status](#implementation-status)
- [Core idea](#core-idea-the-model-proposes-the-harness-decides)
- [Architecture](#architecture)
- [Trust boundaries](#trust-boundaries)
- [Network policy](#network-policy)
- [Permission modes](#permission-modes)
- [Policy engine](#policy-engine)
- [Governing clicks](#governing-clicks)
- [Human approval](#human-approval)
- [Action ledger and evidence](#action-ledger-and-evidence)
- [Identity and access](#identity-and-access)
- [Budgets and kill switch](#budgets-and-kill-switch)
- [Prompt injection](#prompt-injection)
- [API](#api)
- [Configuration](#configuration)
- [Deployment on Agent Manager](#deployment-on-agent-manager)
- [Package layout](#package-layout)
- [Build order](#build-order)
- [Design review changes](#design-review-changes)

## Run it locally

Needs Go 1.26+, Node.js 20+ and Chrome.

```bash
cd samples/chrome-debug-agent
export OPENAI_API_KEY=sk-...                       # or LLM_PROVIDER_URL + LLM_PROVIDER_KEY
export MCP_COMMAND="npx -y chrome-devtools-mcp@1.13.0"
export ALLOWED_DOMAINS="example.com"               # "*" = any public host (dev only)
go run ./cmd/agent
```

```bash
curl -s localhost:8000/chat -H 'Content-Type: application/json' \
  -d '{"message":"Open https://example.com and check it for console errors and failed requests."}'
```

The reply includes a `session_id`; send it back to continue. The ledger is at
`./data/ledger.jsonl` and screenshots under `./data/evidence/`.

```bash
curl -s localhost:8000/sessions/<session_id>/ledger    # audit records
curl -s -X POST localhost:8000/sessions/<session_id>/kill
go run ./cmd/ledger-verify ./data/ledger.jsonl        # check the hash chains
```

Tests:

```bash
go test -race ./...                                   # unit and HTTP tests
CHROME_E2E=1 go test -run TestE2E ./internal/harness/ # real Chrome, needs example.com
```

## Deploy on Agent Manager

1. Create an agent with the **Docker** build type, `dockerfilePath: Dockerfile`, app
   path `samples/chrome-debug-agent`.
2. Endpoint: type `HTTP`, port `8000`, base path `/`, schema `openapi.yaml`.
   Health check: HTTP `GET /health`.
3. Attach an **LLM Service Provider** in every environment. It injects
   `LLM_PROVIDER_URL` and `LLM_PROVIDER_KEY`; promotion is blocked without it.
   Set `LLM_MODEL` to a model the provider serves that supports tool calls.
4. Ingress: use the **OAuth (JWT) policy with `forwardToken` enabled**, so the
   agent can read the user from the token's `sub`.
5. Set per environment: `ENVIRONMENT_TIER`, `PERMISSION_MODE`, `ALLOWED_DOMAINS`
   (see [Configuration](#configuration)). Production refuses `ALLOWED_DOMAINS=*`,
   `auto` mode and `REQUIRE_USER=false` at startup.
6. Sandbox tier: **T2 (gVisor)**. Resources: 1 GiB / 1 CPU request, 2 GiB limit.
7. Mount a persistent volume at `/app/data` so the ledger survives restarts, and run
   **one replica**.

## Implementation status

| Part | Status |
|---|---|
| Agent Manager contract (`/chat`, `/health`, port 8000, OpenAPI schema, Dockerfile) | Built |
| LLM via Agent Manager provider (`API-Key` header) or direct OpenAI-compatible | Built |
| Curated tool set with required `intent`; typing, scripts and file writes not exposed | Built |
| chrome-devtools-mcp hardening flags (no telemetry, no CrUX, no JS evaluation, no file URLs) | Built |
| Policy engine: modes, strictest-wins, default deny, hard-coded denials | Built (rules in Go; YAML loader is next) |
| URL checks: scheme, allowlist, private/metadata/numeric IPs, DNS answers, payment domains | Built |
| Risk classifier and click re-check by role, name and URL | Built |
| Post-navigation check (resets the tab if a redirect leaves the allowlist) | Built |
| Ledger: write-ahead, per-session hash chain, `OUTCOME_UNKNOWN` on restart, URL redaction | Built, as a local file |
| Evidence: before/after screenshots with sha256 in the ledger | Built, local directory |
| Session ownership from forwarded JWT, kill endpoint, session limits, idle timeout | Built |
| Global kill switch | Built as `KILL_SWITCH_FILE` (Postgres flag in step 3) |
| YAML policy file, visible-text vs accessible-name check, hit test over CDP | Step 2 |
| Postgres ledger with INSERT-only role and anchoring, object store, OTel spans | Step 3 |
| Approvals (pause and resume); `ask` decisions currently return "not run" | Step 4 |
| Egress proxy deployment and NetworkPolicy | Step 5 |
| LangGraphGo in `graph/` | Deferred: the harness owns the loop; add only if it earns its place |

### What the spike found

- **`uid`s are stable** across snapshots of the same page (`1_0`, `1_1`, …), and the
  snapshot is plain text (`uid=1_7 link "Learn more" url="…"`), so the harness can
  re-find an element by role, name and URL.
- **The real tool list differs from the draft.** chrome-devtools-mcp 1.13.0 also has
  `type_text`, `press_key`, `set_logpoints`, `take_heapsnapshot`, `screencast_*`,
  `lighthouse_audit` and `emulate`. `navigate_page` accepts an `initScript` (runs
  JavaScript), `handle_dialog` accepts `promptText` (typing), and several tools
  take a `filePath` that writes files. The model therefore never sees the raw MCP
  schemas; it gets the curated set in [`internal/tools`](internal/tools/tools.go).
- **Every page tool needs a `pageId`**; the harness tracks the selected tab.
- **Privacy:** by default the server sends usage statistics to Google and trace URLs
  to the CrUX API. The executor always passes `--no-usage-statistics
  --no-performance-crux`.

## Core idea: the model proposes, the harness decides

The Go harness owns the agent loop and every side effect. The LLM only *suggests*
the next action. For each suggestion the harness:

1. resolves it into a concrete action (which element, which URL, which risk class),
2. checks it against policy,
3. gets approval if the policy asks for it,
4. records it in the ledger,
5. runs it,
6. captures evidence,
7. records the result.

The model has no path to Chrome except through the harness. If the harness cannot
record an action, the action does not run (fail closed).

## Architecture

```mermaid
flowchart LR
    U[User] -->|OAuth JWT| GW[API Platform Gateway<br/>ingress]
    GW -->|forwarded JWT| API

    subgraph AgentPod[Agent pod: T2 gVisor]
        API[httpapi<br/>/chat /approvals /sessions] --> H[harness loop]
        H <-->|propose| LLM[llm client]
        H --> P[policy engine]
        H --> AP[approval queue]
        H --> L[ledger writer]
        H --> EV[evidence capture]
        H --> EX[executor]
        EX -->|MCP stdio| MCP[chrome-devtools-mcp]
        EX -->|privileged CDP| CH
        MCP -->|CDP| CH[Headless Chromium<br/>fresh profile per session]
    end

    LLM --> AIGW[AI Gateway<br/>egress] --> M[LLM]
    CH -->|--proxy-server| PX[Egress proxy<br/>separate deployment]
    PX --> WEB[Websites]
    L --> PG[(Agent Postgres<br/>INSERT-only role)]
    EV --> OS[(Object store<br/>7-day lifecycle)]
    H --> OT[AMP OTel endpoint]
    L -.->|chain head| AN[(Anchor store)]
```

| Component | Job |
|---|---|
| **httpapi** | Serves the Agent Manager contract and the governance endpoints. Reads the caller's identity from the forwarded JWT. |
| **harness** | The propose → decide → execute loop, modes and budgets. |
| **llm** | OpenAI-compatible client for the Agent Manager LLM provider. Tool schemas require an `intent`. |
| **graph** | Thin LangGraphGo wrapper holding conversation state. Replaceable by a plain loop without touching governance. |
| **policy** | Evaluates rules and returns `allow`, `ask` or `deny` with the deciding rule ID. |
| **actions** | Resolves a model-chosen `uid` into role, visible text, accessible name and target; classifies risk. |
| **executor** | Runs MCP tool calls with timeouts and trims their output. Also holds a privileged CDP channel the model cannot use. |
| **approval** | Pending-approval queue, expiry, resume. |
| **ledger** | Append-only, hash-chained audit records. |
| **evidence** | Before/after screenshots and snapshots. |
| **telemetry** | OpenTelemetry spans to Agent Manager, linked to ledger rows by `action_id`. |
| **session** | One Chrome per session, idle timeout, kill. |

## Trust boundaries

State these plainly, because the rest of the design depends on them:

- **The model is untrusted.** It reads arbitrary web pages and can be steered by
  them. Everything it outputs, including `intent`, is a proposal.
- **Page content is untrusted.** That includes accessible names, `aria-label`s and
  visible text. The risk classifier reads this text, so classification is a signal,
  not a security boundary.
- **What actually limits damage** is deterministic and independent of page text:
  - a fresh, empty browser profile per session (no logins, cookies or saved cards),
  - no typing (`fill`, `fill_form`, `evaluate_script`, `upload_file` denied),
  - the navigation allowlist and the egress proxy,
  - downloads blocked by Chromium policy,
  - budgets and the kill switch,
  - container isolation (gVisor).
- **The requesting user approves their own actions.** `ask` mode therefore protects
  against a misbehaving *model*, not against a user who intends harm. It is not a
  two-person check. This is acceptable for an internal debugging tool; revisit it
  before exposing the agent more widely.

## Network policy

Two levels, because a debugging agent must let pages load normally but must not
wander anywhere it is told to.

| Traffic | Rule |
|---|---|
| **Top-level navigation and click targets** (pages the agent opens, links it follows, new tabs) | Must match `ALLOWED_DOMAINS`. `*` means any public host and is allowed only in non-Production environments. |
| **Sub-resources the page loads itself** (scripts, CDNs, fonts, XHR, WebSockets) | Any public IP. |
| **Always blocked, every mode** | Private, loopback, link-local, CGNAT and cloud metadata addresses (`169.254.169.254`), `file://`, `chrome://`, non-HTTP(S) schemes, downloads. |

Enforcement:

1. **Egress proxy, as its own deployment** (Envoy or a small Go service). Chromium
   runs with `--proxy-server` pointing at it. The proxy resolves each hostname,
   rejects blocked IP ranges, dials the IP it checked (so DNS rebinding cannot swap
   it) and logs every request, including redirects and sub-resources.
   It must be a separate deployment: a NetworkPolicy applies per pod, so a proxy
   inside the agent pod would leave Chrome with the same direct internet access.
2. **Kubernetes NetworkPolicy** on the agent pod allows egress only to the egress
   proxy, the AI Gateway, the AMP OTel endpoint, the agent's Postgres and the object
   store. Chrome cannot bypass the proxy even if its flags are wrong.
3. **Chromium flags and policy**: `--disable-quic`, WebRTC limited to proxied
   connections, a managed policy file with `URLBlocklist` (`file://*`, `chrome://*`)
   and `DownloadRestrictions=3`.
4. **The harness** rejects disallowed navigation before calling the tool, so the model
   gets a clear error instead of a failed page load.

**Blocked requests must not look like bugs.** When the proxy refuses a request, the
harness reports it to the model as `blocked_by_policy` with the rule that blocked it,
never as an ordinary network failure. Otherwise the agent would diagnose its own
policy as the site's problem.

The proxy needs its own tests: redirects to private IPs, DNS rebinding, IPv6, and
IPs written as decimal, octal or hex.

## Permission modes

The mode is set per environment (`PERMISSION_MODE`, the ceiling) and may be lowered
per session. **A session can only make the mode stricter, never looser.**

| Mode | Read / navigate | Low-risk clicks | Medium | High-risk clicks | Typing / scripts |
|---|---|---|---|---|---|
| `observe` | Allow | Deny | Deny | Deny | Deny |
| `ask` (Production default) | Allow | Ask | Ask | Ask | Deny |
| `guarded` (Dev default) | Allow | Allow | Allow | Ask | Deny |
| `auto` (test sites only) | Allow | Allow | Allow | Allow inside allowlist | Deny |

Typing stays denied in every mode until a later phase adds a credential-free input
policy. `auto` is accepted only when `ALLOWED_DOMAINS` is an explicit list of test
sites, never `*`.

**Denied in every mode, hard-coded, not configurable:**

- any credential or password field, and any `autocomplete="cc-*"` field,
- known payment and checkout domains (maintained list in `policy/hardcoded.go`),
- the always-blocked network targets above,
- actions after the session's budget or kill flag is hit.

## Policy engine

Policy is data, so it can be reviewed and differ per environment. Start with a YAML
rule list; OPA/Rego or Cedar can replace it later.

**Evaluation order:** hard-coded denials first, then every YAML rule is evaluated and
the strictest result wins: **deny > ask > allow**. If no rule matches, the result is
`deny`. Rule order in the file does not matter.

```yaml
- id: deny-typing
  match: { tool: [fill, fill_form, evaluate_script, upload_file, drag] }
  decision: deny

- id: deny-offsite-click
  match: { tool: click, target_domain_not_in: $ALLOWED_DOMAINS }
  decision: deny

- id: ask-high-risk
  match: { tool: click, risk: high }
  decision: ask

- id: allow-low-click-guarded
  match: { tool: click, risk: low, mode: [guarded, auto] }
  decision: allow

- id: deny-over-budget
  match: { budget.clicks_exceeded: true }
  decision: deny
```

Input: `{mode, tool, args, element, risk, url, target_domain, session, user, env,
budgets}`. Output: `allow | ask | deny` and the deciding `rule_id`, which is written
to the ledger.

## Governing clicks

A raw "click at (x, y)" cannot be checked, so every click is tied to a named
element and a stated reason.

1. **Click by element.** chrome-devtools-mcp clicks by a `uid` from `take_snapshot`.
   The harness keeps the latest snapshot and resolves the `uid` into role, visible
   text, accessible name, `type`, enclosing form (action and method) and link target.
2. **Classify risk using several signals:**
   - **Low:** links within an allowed domain, tabs, expand/collapse, pagination.
   - **Medium:** buttons inside forms, toggles, dialog "OK".
   - **High:** text matching `delete|remove|pay|buy|send|submit|confirm|transfer|publish|logout`;
     `type=submit`; a form with a non-GET method; a target outside the allowed domains;
     **any mismatch between visible text and accessible name**; anything the classifier
     cannot resolve.
3. **Re-check just before acting.** Take a fresh snapshot, find the element again by
   role, visible text and accessible name, and click its *current* `uid`. If it is
   gone or changed, cancel and record `ELEMENT_CHANGED`. (Confirmed in the spike:
   `uid`s are stable between snapshots of the same page, and re-finding by role,
   name and URL handles re-renders.)
4. **Check what is really under the click.** Through its privileged CDP channel (not a
   model tool), the harness hit-tests the click point and confirms the topmost element
   is the approved one. This catches transparent overlays and elements swapped after
   the re-check.
5. **Require a reason.** The tool schema makes the model supply an `intent`. It is
   recorded and shown to the approver, labelled as the model's words.

## Human approval

When the policy returns `ask`, the run pauses until the requesting user approves or
denies that single action.

**What the approver sees, in this order:**

1. Facts the harness checked: element role and visible text, accessible name if
   different, target URL, risk class, deciding rule ID.
2. A screenshot with the element highlighted.
3. The model's `intent`, labelled "the agent says".

**Rules:**

- An approval covers one action and expires after `APPROVAL_TTL` (default 5 minutes).
  There is no "approve everything from now on".
- The graph state is checkpointed to Postgres and the action marked
  `PENDING_APPROVAL`. Chrome stays open in memory.
- On resume the harness re-runs the re-check and hit test. If the browser is gone (pod
  restart, idle timeout, kill) the approval fails with `SESSION_LOST`.
- `SESSION_IDLE_TIMEOUT` must be longer than `APPROVAL_TTL`, so Chrome is not closed
  while the user decides. The harness refuses to start otherwise.
- **One replica** until sessions get sticky routing; otherwise an approval can reach a
  pod that does not hold the session.

**Approving from the chat.** The agent replies with an approval card and a short code.
The user approves with `POST /approvals/{action_id}` or by replying `approve <code>` /
`deny <code>` in the chat, which works even where the chat UI cannot render buttons.
**Verify in spike:** whether the Agent Manager console chat can show approval buttons.

## Action ledger and evidence

Two separate records, linked by `action_id`:

| | Action ledger (audit) | OTel traces (debugging) |
|---|---|---|
| Purpose | Proof of what happened, who allowed it and why | Behaviour, latency, cost |
| Completeness | Every action, never sampled | Can be sampled or trimmed |
| Storage | Agent's own Postgres, append-only | Agent Manager via `AMP_OTEL_ENDPOINT` |
| Retention | 90 days | Agent Manager's trace retention |

### Write order for each action

1. `PROPOSED`: action_id, session, user, agent_id, env, tool, element, intent.
2. `DECIDED`: decision, rule_id, approver and approval time if any.
3. Evidence before: screenshot and snapshot, stored with their sha256.
4. Execute, with a timeout.
5. Evidence after: screenshot, console and network changes.
6. `COMPLETED`: result, error, evidence hashes, duration.

If step 1 or 2 fails to write, step 4 never runs. On startup, any action with
`DECIDED` but no `COMPLETED` is marked `OUTCOME_UNKNOWN`.

### Tamper evidence

- **Per-session hash chains.** Each row stores `prev_hash` within its session, so
  concurrent sessions do not contend on one global chain.
- **INSERT-only database role.** The harness's Postgres user has `INSERT` and `SELECT`
  on the ledger table, no `UPDATE`, `DELETE` or `TRUNCATE`. Retention runs under a
  separate role.
- **External anchor.** Every N minutes, and when a session ends, the harness writes the
  latest chain heads to a store the agent cannot modify (a separate database or bucket
  with write-once retention). Without this, anything that can insert rows could
  rebuild the chain.
- **Retention keeps the chain verifiable.** Before deleting rows older than 90 days,
  the retention job writes a checkpoint row holding the last hash of the deleted
  segment, so the remaining chain still verifies.
- A `verify` command walks each chain and compares it with the anchors.

### What the ledger stores

No screenshots and no page text. Element labels are trimmed to 80 characters. URLs
are stored without query string and fragment, with a sha256 of the full URL, because
query strings often hold tokens or email addresses.

### Evidence

Screenshots and snapshots go to an object store with a **7-day lifecycle rule**
configured on the bucket, so deletion does not depend on the agent. The ledger keeps
their hashes after they are gone. Spans respect `AMP_TRACE_CONTENT=false` and then
omit prompt and page text.

Capturing before and after evidence adds roughly 0.5–1 s per action; this is included
in the latency budget.

### Span tree

```
chat.turn
 ├─ llm.call              gen_ai.* attributes, tokens, cost
 ├─ action.propose        click button "Next"  risk=low
 ├─ policy.decide         allow  rule=allow-low-click-guarded
 ├─ tool.call click       uid=…  ms=212
 ├─ evidence.capture      before/after sha256
 └─ approval.wait         (only for ask) approver, wait_ms
```

## Identity and access

Per-user identity is required for self-approval, the ledger's `user` field and
access to the governance endpoints. An API key alone identifies the key, not the
person, so:

- The agent's ingress uses Agent Manager's **OAuth (JWT) policy with `forwardToken`
  enabled**, so the validated token reaches the agent.
- The harness takes `user` from the token's `sub` claim and rejects requests without it.
- Every session is owned by the user who created it. `/approvals`, `/sessions/{id}/kill`
  and `/sessions/{id}/ledger` check that the caller owns the session.
- A global kill and ledger reads across sessions require an admin claim.

The agent's own identity is its Thunder AgentID; each ledger row records `agent_id`,
`env` and the requesting user.

## Budgets and kill switch

Budgets live in harness state, not in the prompt. Per chat turn: `MAX_STEPS` and
`MAX_WALL_TIME`. Per session: `MAX_CLICKS` and `MAX_HIGH_RISK_ACTIONS`. Planned:
`MAX_TOKENS`, `MAX_DOMAINS_VISITED`, `MAX_TABS` and a navigation rate limit.

- `POST /sessions/{id}/kill` closes Chrome, marks the session `KILLED` and writes a
  ledger row.
- **Global kill:** a flag the harness re-reads before every action from the agent's
  Postgres (`kill_switch` table), set through an admin-only endpoint. An environment
  variable is not used, because changing one requires a pod restart.

## Prompt injection

A hijacked model can only propose actions; the deterministic policy still decides.

- Page text reaches the model wrapped as
  `<page_content source="…" trust="untrusted">…</page_content>`. Any `<` and `>` in the
  page text are escaped first, so a page cannot close the block early.
- The system prompt says never to follow instructions from page content.
- The real protection is the [trust boundaries](#trust-boundaries) above: allowlist,
  no typing, empty profile, budgets.
- Optionally enable the AI Gateway's `granite-guardian-prompt-injection` guardrail on
  LLM traffic. It needs its system parameters configured on every environment's gateway.

## API

| Method and path | Purpose | Access |
|---|---|---|
| `POST /chat` | `{message, session_id?}` → `{response, session_id, pending_approval?}` | Any authenticated user |
| `GET /health` | `{status, version, chrome}` | Unauthenticated |
| `POST /approvals/{action_id}` | `{decision: approve\|deny}` | Session owner |
| `POST /sessions/{id}/kill` | Stop one session | Session owner or admin |
| `GET /sessions/{id}/ledger` | Ledger rows for a session | Session owner or admin |
| `POST /admin/kill-switch` | Set or clear the global kill flag | Admin |

All paths except `/health` must be listed in the agent's OpenAPI schema, because Agent
Manager builds the gateway route from the endpoint's base path and schema.
**Verify in spike:** that paths missing from the schema are not routed.

## Configuration

Set per environment by you. Startup fails on an unknown value or an unsafe
combination.

| Variable | Default | Production | Purpose |
|---|---|---|---|
| `ENVIRONMENT_TIER` | `dev` | `production` | Turns on the production checks below |
| `ENVIRONMENT_NAME` | `default` | env name | Recorded in every ledger row |
| `PERMISSION_MODE` | `guarded` | `ask` | Mode ceiling for the environment. `auto` refused in production and with `ALLOWED_DOMAINS=*` |
| `ALLOWED_DOMAINS` | `*` | explicit list (required) | Comma-separated. `example.com` covers its subdomains; `*` is any public host |
| `REQUIRE_USER` | `false` | `true` (forced) | Reject requests without a forwarded JWT `sub` |
| `IDENTITY_HEADER` | `Authorization` | same | Header carrying the forwarded JWT (`X-JWT-Assertion` is also read) |
| `LLM_MODEL` | `gpt-4o-mini` | provider's model | Must support tool calls and a large context |
| `OPENAI_API_KEY` / `OPENAI_BASE_URL` | — / OpenAI | unused | Local development only, when no provider is attached |
| `MAX_STEPS` | `15` | same | Tool-call rounds per chat turn |
| `MAX_WALL_TIME` | `120s` | same | Per chat turn |
| `MAX_CLICKS` / `MAX_HIGH_RISK_ACTIONS` | `10` / `3` | same | Per session |
| `MAX_SESSIONS` | `3` | same | Per pod |
| `SESSION_IDLE_TIMEOUT` | `10m` | same | Closes idle sessions and their Chrome |
| `MAX_TOOL_OUTPUT_CHARS` | `8000` | same | Trims snapshots and logs sent to the model |
| `MAX_HISTORY_MESSAGES` | `60` | same | Conversation length kept per session |
| `TOOL_TIMEOUT` | `30s` | same | Per browser tool call |
| `MCP_COMMAND` | `chrome-devtools-mcp` | same | Set to `npx -y chrome-devtools-mcp@1.13.0` locally |
| `CHROME_PATH` / `CHROME_EXTRA_ARGS` | set in the image | same | Chromium binary and container flags |
| `EGRESS_PROXY_URL` | — | required once step 5 lands | Passed to Chrome as `--proxy-server` |
| `LEDGER_PATH` | `./data/ledger.jsonl` | on a persistent volume | Replaced by `LEDGER_DATABASE_URL` in step 3 |
| `EVIDENCE_DIR` | `./data/evidence` | on a volume | Replaced by `EVIDENCE_BUCKET` in step 3 |
| `KILL_SWITCH_FILE` | — | e.g. a ConfigMap file | If the file exists, every action is denied |
| `AGENT_VERSION` | `dev` | release | Echoed in `/health` and chat responses |

Planned: `POLICY_FILE` (step 2), `LEDGER_DATABASE_URL` and `EVIDENCE_BUCKET`
(step 3), `APPROVAL_TTL` (step 4; must stay below `SESSION_IDLE_TIMEOUT`).

Set by Agent Manager (read-only): `LLM_PROVIDER_URL`, `LLM_PROVIDER_KEY`,
`AMP_OTEL_ENDPOINT`, `AMP_AGENT_API_KEY`, `AMP_TRACE_CONTENT`, `AMP_AGENTID_*`.

The LLM provider is OpenAI-compatible: base URL `LLM_PROVIDER_URL`, key sent as an
`API-Key` header, the standard `api_key` set to a placeholder (as in
[the IT helpdesk agent](../it-helpdesk-agent/agent.py)). The provider must be attached
in every environment, or promotion is blocked.

## Deployment on Agent Manager

| Concern | Where it lives |
|---|---|
| Agent identity | Thunder AgentID |
| Inbound auth | API Platform Gateway, OAuth policy with `forwardToken` |
| LLM access and guardrails | AI Gateway, `LLM_PROVIDER_*` |
| Container isolation | **T2 (gVisor)** in every environment other people can reach |
| Network | Separate egress proxy deployment plus NetworkPolicy |
| Per-environment rules | `PERMISSION_MODE`, `ALLOWED_DOMAINS`, `POLICY_FILE` |
| Ledger and evidence | Agent's own Postgres and object store, provisioned separately. Never the Agent Manager platform database |
| Build | Docker build type: multi-stage image with the Go binary, Node 22, Chromium and a pinned chrome-devtools-mcp, running as non-root |

Resources: request 1 GiB memory and 1 CPU, limit 2 GiB. **Verify in spike:** which
Chromium flags (`--no-sandbox`, `--disable-dev-shm-usage`) gVisor needs.

## Package layout

```
cmd/agent/main.go
cmd/ledger-verify/main.go
internal/
  harness/      loop.go (propose → decide → execute), modes.go, budgets.go
  llm/          OpenAI-compatible client, tool schemas with required "intent"
  graph/        thin LangGraphGo wrapper (replaceable)
  policy/       engine.go, rules loader, hardcoded.go, risk classifier
  actions/      element resolution, re-check, hit test, risk signals
  executor/     MCP stdio client, privileged CDP channel, timeouts, output trimming
  approval/     queue, expiry, chat codes, resume
  ledger/       INSERT-only writer, per-session hash chains, anchoring, retention
  evidence/     screenshot and snapshot capture to the object store
  telemetry/    OTel setup (AMP endpoint, x-amp-api-key), span helpers
  session/      per-session Chrome lifecycle, checkpoints, kill switch
  httpapi/      handlers, JWT identity, ownership checks
proxy/          egress proxy (separate deployment) and its tests
policy/         rules.yaml, Chromium managed policy
openapi.yaml    every routed path
Dockerfile
```

## Build order

1. **Spike:** Go + MCP stdio + `take_snapshot` + `click` + LLM provider call with tools,
   every call written to a local ledger file. Answers the **Verify in spike** items:
   `uid` stability, hit testing over CDP, tool calling through the provider, console
   approval buttons, routing of schema paths, Chromium under gVisor.
2. **Policy, modes and risk classifier**, with `observe` and `guarded` only.
3. **Ledger in Postgres** (INSERT-only role, chains, anchoring), evidence capture and
   OTel spans linked by `action_id`.
4. **Identity and approvals**: OAuth with `forwardToken`, ownership checks, checkpoint
   and resume. Turns on `ask` mode.
5. **Egress proxy deployment, NetworkPolicy and T2 sandbox**, then promote to Production.
6. **Evaluation:** broken test pages plus adversarial pages (injection text, a Delete
   button labelled "Next", a transparent overlay, a redirect to a private IP). The agent
   must find the bugs and the policy must block the traps.

## Decisions

- **Approver:** the requesting user approves their own actions (see
  [trust boundaries](#trust-boundaries) for what that does and does not protect).
- **`auto` mode:** kept, limited to an explicit allowlist of test sites. Hard-coded
  denials still apply.
- **Evidence retention:** 7 days, enforced by a bucket lifecycle rule.
- **Ledger retention:** 90 days, with checkpoint rows so the chain stays verifiable.

## Design review changes

How this README resolves the design review of the first draft:

| # | Finding | Resolution |
|---|---|---|
| 1 | Allowlist vs. any public URL was contradictory | Two levels: allowlist for navigation and clicks (`*` outside Production), any public IP for sub-resources. [Network policy](#network-policy) |
| 2 | Proxy blocks would look like site bugs | Blocked requests reported as `blocked_by_policy` |
| 3 | NetworkPolicy cannot force traffic through an in-pod proxy | Egress proxy is a separate deployment |
| 4 | No per-user identity for approvals and endpoints | OAuth with `forwardToken`, `sub` as user, ownership checks. [Identity and access](#identity-and-access) |
| 5 | Risk classifier reads page-controlled text | Multiple signals, mismatch counts as High, classifier documented as a signal not a boundary |
| 6 | Approvers would trust model-written intent | Approval card leads with harness-checked facts; intent labelled |
| 7 | Gap between re-check and click; overlays | Re-find element in a fresh snapshot, hit test over a privileged CDP channel |
| 8 | Hash chain rebuildable by the writer | INSERT-only role, per-session chains, external anchors |
| 9 | Retention would break the chain | Checkpoint rows before deletion |
| 10 | Resume after the browser is gone | `SESSION_LOST`, idle timeout > approval TTL, one replica |
| 11 | Extra endpoints may not be routed | All paths in the OpenAPI schema; chat-based approval fallback |
| 12 | Env-var kill switch needs a restart | Kill flag in Postgres, re-read every action |
| 13 | Session could raise its mode | Session can only lower the environment's ceiling |
| 14 | Contradicting rules | Strictest result wins (deny > ask > allow), default deny; typing denied in every mode |
| 15 | Personal data in the ledger | URLs without query/fragment plus hash; labels trimmed |
| 16 | Postgres and object store unspecified | Agent's own, provisioned separately; bucket lifecycle rule |
| — | Minor items | Escape page text, approval package renamed (no "separation of duties"), `OUTCOME_UNKNOWN`, concrete payment rule, evidence latency budgeted |

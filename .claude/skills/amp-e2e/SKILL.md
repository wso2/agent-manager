---
name: amp-e2e
description: Install WSO2 Agent Manager (release or source build) on a colima profile, then run every end-user use case in the console with Claude in Chrome while ffmpeg records the screen, and produce an MP4 (chapters + captions per case) plus a report of every error. Use when asked to run, resume or report the Agent Manager full E2E / UI regression / release test, "amp-e2e", or "/amp-e2e run|resume|report".
---

# amp-e2e

Unattended, recorded, full end-user test of WSO2 Agent Manager. The person fills in an inputs file,
starts the run, and later watches the video and reads the report.

```
/amp-e2e run <inputs.yaml>     new run
/amp-e2e resume <run-dir>      continue after a crash, a usage-limit pause or a closed session
/amp-e2e report <run-dir>      rebuild report + video from what exists
```

Paths below: `SK=$(git rev-parse --show-toplevel)/.claude/skills/amp-e2e` (the skill can also be copied to
`~/.claude/skills/amp-e2e`), `PY="$SK/.venv/bin/python -I"`, `AMP="$PY $SK/scripts/amp.py"`,
`RD=<run dir>`. Run every shell step that is part of the test through `$SK/scripts/run.sh $RD "<label>" <cmd…>`
so it shows (masked) in the recorded terminal and in `logs/commands.log`.

## Hard rules

1. **Ask only in Phase 0.** After Phase 0 the person is away: never ask again. If something needs a
   decision, choose the safe option, record it in the report, and continue.
2. **Never print secrets.** Values live in `$RD/inputs.resolved.json` (mode 600) and are masked from
   every `run.sh` output. Read one with `$AMP get $RD <key>` only to type it into a field. Prefer the
   console's sensitive/masked fields. Never put a secret in a URL, file name, marker or verdict text.
3. **Facts live on disk, not in the conversation.** The case catalog, results, state and timeline are
   files. After context summarisation, `$AMP summary $RD` and `$AMP next $RD` tell you where you are.
4. **Every case gets exactly one verdict** via `$AMP result`. Never skip one silently.
5. **Do not destroy anything you did not create.** Stopping another colima profile is fine only per
   Phase 0. Never delete profiles, clusters or files that the inputs or Phase 0 did not name. Name
   everything you create `<pfx>-…` (`<pfx>` = `e2e` + the run id's HHMM, stored as `state.pfx`).
6. **Billing:** a full run is many hours of model use. Phase 0 checks for API-key billing and stops
   until the person confirms how the session is billed.

## Phase 0: preflight (interactive, about 2 minutes)

1. Bootstrap once: `[ -x $SK/.venv/bin/python ] || (python3 -m venv $SK/.venv && $SK/.venv/bin/pip -q install pyyaml)`.
2. `bash $SK/scripts/preflight.sh <dir of output.video_path>` → JSON. **If `billing_findings` is not
   empty: stop.** Tell the person which check found it (an API key would be billed per token for the
   whole run), how to unset or remove it, and to run `/status` to check the login. Continue only after
   they confirm.
3. `$AMP init <inputs.yaml>` → creates `$RD` and prints install mode, URLs and `will_skip_for_missing_input`.
   Then `$AMP validate`. Set `state.pfx`: `$AMP state $RD set pfx=e2e<HHMM>`.
4. From the preflight JSON, build **one AskUserQuestion round** (up to 4 questions) covering only what applies:
   - **Missing tools.** Always: `ffmpeg`. Source mode: `k3d kubectl helm` (pinned versions in
     `deployments/setup/cluster-tools.env`: kubectl v1.32.9, k3d v5.8.3, helm v3.19.4) plus `go pnpm`.
     With tunnels: `cloudflared`. P15: `amctl` (`curl -fsSL https://wso2.github.io/agent-manager/install.sh | sh`).
     Ask once whether to `brew install` them all.
   - **Other running colima profiles** (`colima.sh running-others <profile>`) when
     `existing_running: ask`: stop them (recommended), or keep them (only possible if
     `colima.sh ports-free` passes). Ports held by **host** processes (for example `node` on :3000 from
     an old `make console`, or `kubectl` port-forwards) are not freed by stopping colima. List them
     and ask whether to stop those processes.
   - **Target profile exists** with `if_profile_exists: ask`: reuse it (faster, but leftovers can
     cause false failures), or recreate it (**deletes** that profile's VM and data; say so plainly).
   - **Missing inputs:** show the skip list from `init` and ask whether to continue or stop and add keys.
   - If `network.allow_public_tunnels: true`, confirm that local fixtures will get public URLs for the run.
5. Tell the person, as plain text, what remains true for the whole run:
   - Claude in Chrome needs site access to the console host (`console.amp.localhost` /
     `localhost:3000`) and the Thunder host. Load the tools now (rule in §Browser) and open one tab to
     confirm the extension is connected.
   - **Unattended permissions:** allow `Bash($SK/scripts/*)`, `Bash(colima:*)`, `Bash(docker:*)`,
     `Bash(curl:*)`, `Bash(kubectl:*)`, `Bash(amctl:*)` (plus `Bash(claude:*)` when
     `features.assistant_mcp_client` is on) and the `mcp__claude-in-chrome__*` tools for this
     session (offer the settings.json snippet), or the run will stall on a prompt.
   - Screen Recording permission for the terminal app: run `record.sh probe $RD` (after ffmpeg is
     installed). If it exits 1, the person must grant the permission and restart the terminal.
   - The recorded display (input `record.display`) must be left alone. Other displays and Spaces are fine.
   - Keys typed into non-masked fields appear in the video and in Claude's context. Use test keys.
   - The estimate: about 10–16 h for the full scope; the usage limit may pause it (then use `resume`).
6. Record the Phase 0 answers: `$AMP state $RD set phase0.stopped_profiles='[...]' phase0.recreate=true …`.

## Phase 1: stage and record

1. Apply the colima decisions: `colima.sh stop <other>` for each, kill the agreed host processes, and
   `colima.sh delete <profile>` only if Phase 0 said recreate.
2. `colima.sh start <profile> <cpu> <memory> <disk>` (vz, rosetta, network-address), unless reusing a running profile.
3. `stage.sh $RD up`: caffeinate, Terminal tailing `logs/commands.log` on the right third, Chrome on the left.
4. `record.sh start $RD`. From now on every case gets markers (see Phase 5).

## Phase 2: install (`reference/install.md` has the details and gotchas)

- **release, `install.method: quick-start`** (default): `run.sh $RD "install" $SK/scripts/install-release.sh $RD` (~15–20 min).
- **release, `install.method: guided`** (the docs' step-by-step Helm install): `install-guided.sh $RD` fetches the
  versioned "On k3d" guide to `$RD/logs/install-guide.mdx` and starts the toolbox. Run every command of its
  **Guided Install** tab (Community distribution, `VERSION` = `install.version`) in order through
  `run.sh $RD "<step>" $SK/scripts/kube.sh $RD bash -lc 'cd ~/amp && . ./env.sh 2>/dev/null; <command>'`.
  Append each `export` to `~/amp/env.sh` (every kube.sh call is a new shell). Prefix the k3d cluster create
  with `K3D_FIX_DNS=0`. Skip steps marked optional unless a case needs them. The admin password is
  generated; `creds.sh` reads it from `amp-admin-credentials`.
- **source:** `install-source.sh $RD clone`, then read the cloned `Makefile` `setup:` recipe. If it
  differs from the steps in `install-source.sh setup`, follow the cloned recipe (still skipping
  `setup-colima`). Then `install-source.sh $RD setup`.
- **instructions:** fetch the page, write the extracted commands to `$RD/logs/install-plan.md`, run them
  through `run.sh`, substituting the colima profile and resources from the inputs.

Then `health.sh $RD --wait 900`. If it is not ready: `diagnostics.sh $RD install`, write the report,
and stop. Install failure is the result.

`creds.sh $RD` resolves the login. `refsrc.sh $RD` gives the installed source at `$RD/ref`.

## Phase 3: fixtures

`fixtures.sh $RD up`, which starts the webhook receiver, the insurance MCP server and the Hotel API,
plus tunnels if allowed, and writes `fixtures/fixtures.json`. Install amctl if Phase 0 agreed.

## Phase 4: coverage gate

`$AMP coverage $RD`. Gaps become exploratory cases (phase PX, before the destructive P16).
Mention new or stale routes in the final report.

## Phase 5: execute the catalog

Loop until `$AMP next $RD` prints `{"done": true}`:

1. `next` returns one case with its steps, expectations, routes and `deps_need_seeding`. Cases whose
   `needs` are missing are recorded as SKIPPED automatically.
2. `record.sh marker $RD <id> start "<title>"` and `run.sh $RD --banner "[<id>] <title>"`.
3. **Dependencies:** for each id in `deps_need_seeding`, make sure the resource it would have created
   exists (`state.resources`). If it doesn't, create the minimum through the API, amctl or the quickest
   UI path, and note "seeded <dep>". If seeding is impossible: verdict **BLOCKED** with the reason.
4. Do the steps (`reference/ui-playbook.md`). Substitute `<pfx>`, `<console>`, `<urls.*>`, `<fixtures.*>`,
   `R:<key>` (from `state.resources`), `<ref>` and `<hhmm>`. Save every resource you create:
   `$AMP state $RD set resources.<key>=<value>`.
5. Check every `expect` item against what the UI shows and, where possible, the API or CLI.
6. **Evidence:** after every case, read console errors and failed network requests and append them to
   `logs/console-errors.jsonl` and `logs/network-errors.jsonl` with the case id. On failure, save them
   to `evidence/<id>/` with a screenshot (`screencapture -x -D <display+1> evidence/<id>/fail.png`).
   For UI+CLI cases add `diagnostics.sh $RD <id> <namespace-regex>`.
7. On failure, retry the whole case **once** from a clean page load. A pass on retry is **FLAKY**.
8. `$AMP result $RD <id> <VERDICT> --step … --expected … --actual … --why … --evidence <paths>`
   (`reference/triage.md` explains how to classify).
9. Long-wait cases (`long_wait: true`) start their background work and move on. Their verification
   case runs later.
10. If `max_hours` has passed, stop at the next case boundary and go to Phase 7.

Before each phase starts (at the first case of a new `phase`), re-read that phase file's header comment.

## Phase 6: (folded into Phase 5)

The cross-cutting checks are catalog cases (N.39 console errors, 12.1 webhook events, N.30/9.11 guards).

## Phase 7: finish

1. `diagnostics.sh $RD final`.
2. `record.sh stop $RD`, then `$PY $SK/scripts/report.py $RD`. This joins every session into
   `output.video_path` with chapters and captions, and writes `report.md`, `report.html` and `junit.xml`.
3. Teardown: `fixtures.sh $RD down`, `stage.sh $RD down`, `kube.sh $RD --stop-toolbox`, then apply
   `teardown` (keep / `colima stop` / `colima delete` of **this** profile only). Restart the stopped
   profiles only if Phase 0 said so.
4. Final message: the video path, the report path, the totals line, and up to 8 problems with video
   timestamps (as `report.py` prints them). Nothing else is needed. The person will watch the video.

## Resume (`/amp-e2e resume <run-dir>`)

1. Billing check (Phase 0 step 2). `$AMP summary $RD` shows the cursor and counts.
2. `health.sh $RD`. If it is down: `colima.sh start` (same args); after a colima restart run
   `kube.sh $RD k3d cluster stop <cluster> && kube.sh $RD k3d cluster start <cluster>`; wait for health.
3. `stage.sh $RD up`, `record.sh start $RD` (new session), `fixtures.sh $RD up`, sign in again.
4. A case that has a `start` marker but no verdict is re-run from scratch. Check `state.resources`
   first so you don't create duplicates (reuse what exists).
5. Continue Phase 5.

## Browser (Claude in Chrome)

Load every tool in one ToolSearch call: `select:mcp__claude-in-chrome__tabs_context_mcp,mcp__claude-in-chrome__tabs_create_mcp,mcp__claude-in-chrome__tabs_close_mcp,mcp__claude-in-chrome__navigate,mcp__claude-in-chrome__computer,mcp__claude-in-chrome__read_page,mcp__claude-in-chrome__find,mcp__claude-in-chrome__form_input,mcp__claude-in-chrome__get_page_text,mcp__claude-in-chrome__javascript_tool,mcp__claude-in-chrome__read_console_messages,mcp__claude-in-chrome__read_network_requests,mcp__claude-in-chrome__file_upload`.
Then `tabs_context_mcp` and work in your own new tab. Everything else is in `reference/ui-playbook.md`.

## Files

- `reference/cases/P*.yaml`: the catalog (228 cases, P00–P16). `$AMP plan $RD` lists them with status.
- `reference/route-coverage.yaml`: every console route mapped to its cases. Regenerate with
  `$AMP routes-doc <console-dir> --source "<repo sha>"` after adding cases.
- `reference/install.md`, `reference/ui-playbook.md`, `reference/triage.md`.
- `scripts/`: `amp.py` (driver), `report.py`, `record.sh`, `stage.sh`, `run.sh`, `preflight.sh`,
  `colima.sh`, `install-*.sh`, `health.sh`, `creds.sh`, `kube.sh`, `refsrc.sh`, `fixtures.sh`,
  `tunnel.sh`, `webhook-receiver.py`, `diagnostics.sh`, `routes.mjs`.

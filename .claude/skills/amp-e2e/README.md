# amp-e2e: recorded full end-user regression run

A Claude Code skill that:
1. installs Agent Manager (a release, or a branch / PR / commit built from source) on a colima profile;
2. signs in to the console and runs every end-user use case with Claude in Chrome;
3. records the screen with ffmpeg;
4. hands back an MP4 (one chapter and caption per case) and a report with every error and its video
   timestamp.

The person running it fills in an inputs file, starts it, and comes back later.

## Run it

```bash
cp .claude/skills/amp-e2e/inputs.example.yaml ~/amp-e2e-inputs.yaml   # keep it outside the repo
chmod 600 ~/amp-e2e-inputs.yaml                                        # it holds keys
# fill in build_link, colima.profile, output.video_path, llm.openai_key (+ any optional keys)
```

Then, in Claude Code at the repo root:

```
/amp-e2e run ~/amp-e2e-inputs.yaml
/amp-e2e resume <run-dir>      # after a crash / usage-limit pause / closed session
/amp-e2e report <run-dir>      # rebuild report + video
```

All questions (tools to install, other colima profiles to stop, reuse or recreate the profile, missing
inputs) are asked at the start. After that the run is unattended. Leave the recorded display alone.

**Requirements:**
- macOS with colima, docker, Chrome with the Claude extension, and python3;
- the Screen Recording permission for the terminal app;
- ffmpeg (Phase 0 offers to install it).

Source builds also need k3d, kubectl, helm, go and pnpm.

## Output (`<run-dir>`)

| File | What |
|---|---|
| `output.video_path` (MP4) | all recording sessions joined; chapters + captions per case |
| `report.html` / `report.md` | totals, per-phase table, every problem with video timestamp + evidence, skipped cases and why, route coverage matrix, coverage-gate result |
| `junit.xml` | one testsuite per phase |
| `evidence/<case>/` | screenshot, console errors, failed requests, CLI output for failed cases |
| `logs/commands.log` | every shell step (secrets masked); it is also what the recorded terminal shows |
| `events.jsonl` | what the local webhook receiver got (alerting cases) |
| `diag/` | pods, events, helm releases, logs of unhealthy pods |

## What it covers

There are 228 cases in `reference/cases/P00…P16`, run in dependency order: platform and projects,
alert destinations, environments and pipelines, gateways and LLM providers (guardrails, rate limits,
API keys), MCP proxies, agents (Python, Ballerina, Docker, Custom API, A2A, external, samples), the
catalog and Agent Kinds, LLM/MCP bindings, promotion, A2A, observability, evaluators and monitors,
alerting, identities and RBAC, the agent registry and Shadow Agent Discovery, amctl and the platform
MCP servers, and finally destructive and negative cases.

`reference/route-coverage.yaml` maps every console route to its cases. At run time the skill reads
the routes of the **installed** version. Any page the catalog does not know becomes an exploratory
case and is reported as a catalog gap.

Every sample in `samples/` is built (or connected, for the external ones), deployed, invoked, traced
and evaluated by a monitor. The samples that can use the AI gateway or an MCP proxy (it-helpdesk,
insurance, dotnet) are also run through them.

Cases whose inputs are missing (for example no Anthropic key) are reported as SKIPPED with the reason,
never silently dropped. Some inputs only exist to widen coverage:
- `samples.ballerina_v14_repo`: a Ballerina 2201.14 build;
- `samples.old_mcp_repo`: a platform-hosted agent on an older `mcp` library;
- `features.assistant_mcp_client`: a real assistant driving the platform MCP servers;
- `install_method: guided`: the step-by-step Helm install instead of the one-command install. Case 6.1
  wants both, so run once with each.

## Maintaining it

- Add or change a case: edit `reference/cases/P*.yaml`, then
  `.venv/bin/python -I scripts/amp.py validate`.
- After adding routes to cases:
  `.venv/bin/python -I scripts/amp.py routes-doc console --source "<sha>"` (from the repo root,
  with `scripts/…` paths adjusted).
- How to drive the UI: `reference/ui-playbook.md`. Install recipes: `reference/install.md`.
  Verdict rules: `reference/triage.md`.

# UI playbook (Claude in Chrome)

The console is React + Oxygen UI (on MUI 7). It has only ~10 `data-testid` attributes, so work by
**role + accessible name**, then by placeholder or visible text.

## Placeholders used in the catalog

| Token | Meaning |
|---|---|
| `<pfx>` | `state.pfx` (e.g. `e2e1734`): prefix every resource you create |
| `<hhmm>` | the 4 digits of `<pfx>` (short env names: `stg<hhmm>`) |
| `<console>`, `<urls.api>`, `<urls.idp>` | from `inputs.resolved.json` `urls.*` |
| `<fixtures.webhook.base_url>`, `<fixtures.mcp.url>`, … | from `fixtures/fixtures.json` |
| `R:<key>` | `state.resources.<key>`; "R:key=<x>" in a step means **save** it |
| `<ref>` | git ref to build sample agents from: release → `main` (samples are stable) unless the form accepts the tag `amp/v<version>`; source → `install.ref` (PR → its head branch) |
| `CLI - …` | a terminal step: run it through `run.sh` so it appears in the recorded terminal |

## Session

- One ToolSearch for all `mcp__claude-in-chrome__*` tools (list in SKILL.md), then `tabs_context_mcp`,
  then `tabs_create_mcp`. Work only in tabs you created. Keep the window in the left two-thirds of the
  recorded display (stage.sh placed it there; don't move it).
- **Sign in:** go to `<console>`. The console sends you to the Thunder sign-in page; its form is not
  console code. Find the username/password fields by label (fallback: `input[name=username]`,
  `input[name=password]`, `input[type=password]`), then the Sign in / Continue button. Assert you are
  back on the console host. Get the API token for CLI steps from
  `localStorage["session_data-instance_0-amp-console-client"].access_token` (javascript_tool). Add it
  to `$RD/.secrets` before using it in any command.

## Finding and using controls

- `find` / `read_page` (filter interactive), then click by ref. Take a fresh `read_page` after every
  navigation or dialog; never reuse stale refs or pixel coordinates.
- Labels drift between versions. If the label in a step is missing, look for the same intent (e.g.
  "Add Agent" vs "Add Agent or AI Service"). Record a FAIL-step only when the **feature** is missing,
  not just the wording, and note the label you used.
- Text fields: `form_input` or click + type. Oxygen `Form.ElementWrapper` labels may not be linked to
  their inputs, so if `getByLabel`-style lookups fail, locate the input under the visible label text.
- Selects and autocompletes are MUI: click to open, then click the option (role `option`). Chip inputs
  ("Add origin and press Enter"): type, then press Enter.
- Drawers and dialogs have role `dialog`. Confirmations are **in-app** MUI dialogs
  (`ConfirmationDialogProvider`); there are no native `confirm()`/`alert()` in the console.
- File inputs: `file_upload` with a file you wrote under `$RD/fixtures/` (e.g. the inventory CSV, the `.env`).
- Copy buttons use `navigator.clipboard`: check them with `pbpaste` in a CLI step, masked through `run.sh`.
- New tabs (View agent, Open in ThunderID console, footer links): `tabs_context_mcp`, switch, assert,
  close, return.

## The one native dialog: "Leave site?"

About 65 forms register `beforeunload` (`useUnsavedChangesGuard`, `MCPProxySecurityTab`). A native
prompt appears on **reload, tab close or typing a URL** while such a form is dirty, and it freezes the
extension. So:

- Never reload or navigate by URL while a form is dirty. Save or discard first, or use in-app
  navigation (which shows the in-app Leave/Stay dialog that the guard cases check).
- Before a deliberate reload: `javascript_tool` →
  `window.addEventListener('beforeunload', e => e.stopImmediatePropagation(), true)`.
- If the browser does freeze anyway, record the case as FAIL-env ("native dialog froze the
  extension"), then `tabs_create_mcp` a fresh tab and sign in again. If that fails too, stop the run
  cleanly (Phase 7) so `resume` can continue after a person dismisses the dialog.

## Waiting for slow operations

| Operation | Poll | Timeout |
|---|---|---|
| Build | build status chip / Details logs, every 20 s | 20 min |
| Deploy / promote / redeploy | deployment status per env, every 15 s | 10 min |
| LLM provider / MCP deploy | Deployment tab status | 5 min |
| Monitor run | Run History status | 15 min |
| Traces to show up | Traces list Refresh | 3 min |
| Scan | Scans tab progress | 20 min |

While a build runs, keep its **Details (logs)** open, so the video shows real progress and not an idle page.

## Evidence (after every case, and more on failure)

- `read_console_messages` (pattern `error|Error|Uncaught`) → append to `logs/console-errors.jsonl` as
  `{"id","url","message"}`.
- `read_network_requests` → keep status ≥ 400 on the API host → `logs/network-errors.jsonl`
  `{"id","method","url","status"}`. Strip query strings that carry tokens.
- On failure also `evidence/<id>/`: `fail.png` (`screencapture -x -D <record.display+1>`), the two
  JSON files above filtered to the case, `get_page_text` of the error state (masked), and for CLI steps
  the relevant `logs/commands.log` excerpt.

## CLI-from-UI glue

- Invoke URLs, API keys and cURL snippets come from the console (Consumer Configuration drawer,
  Credentials, LLM provider API Keys). Put every key into `.secrets` before using it.
- `kubectl`/`helm`/`k3d`: always via `kube.sh $RD …` (it picks the host or the toolbox container).
- Agent pods: `kube.sh $RD kubectl get pods -A -l <label>` or grep the agent handle. Each environment
  has its own namespace.

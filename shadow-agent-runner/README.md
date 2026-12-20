# Shadow Agent Runner

`amp-shadow-runner` is the source code scan of Shadow Agent Discovery in WSO2 Agent Manager. It finds AI agents in GitHub repositories on github.com and saves the confirmed agents in a results file for Agent Manager.

It runs on the customer's machine, as the `docker run` command that the Agent Manager console builds for a source code platform. The command asks for the Git token only for private repositories, and for the LLM key only with AI-enhanced detection. It then fetches the repositories, scans them, deletes the code and saves the results. You upload the results file in Agent Manager, or, when the console's **Upload results directly** switch was on, the command offers to upload it for you. Agent Manager never stores the Git token and never pulls the code.

The package has two parts:

- `amp_shadow_runner`: the command line.
- `amp_shadow_runner.engine`: the scan engine, a pure library that parses a local source tree with tree-sitter. It never opens a network connection or starts a process (`tests/engine/test_purity.py` enforces this).

> `scan` works for GitHub with the rules for Python, TypeScript, JavaScript, C# and Ballerina agents (Ballerina matches are always Not sure). Jupyter notebooks (`.ipynb`, up to 16 MiB) are scanned as Python: only their code cells, never outputs, and their code must fit the usual 1 MiB. IPython magics and shell lines are left out, except that `%%time`, `%%timeit`, `%%capture`, `%%prun` and `%%debug` keep their Python body, and a finding's line is the line of the `.ipynb` file. A CrewAI crew also links the agents it uses from another file of the same repository (an imported agent, or an agent method of an imported class), so those agents get the crew's label and the crew is not reported as an agent of its own; crews and agents in test code are linked only with each other. With `--ai-review` (AI-enhanced detection) an LLM checks the Not sure agents.

## Command line

```bash
amp-shadow-runner --version
amp-shadow-runner version --json
amp-shadow-runner scan --scan-id <id> --github-org <org> --all-repos
amp-shadow-runner upload --scan-id <id> [/out/results-<id>.json | /out/results-<id>-part-<n>-of-<N>.json ... | /out/report.json]
```

Agent Manager builds the `scan` command, so its options match what the console shows. With **Upload results directly** on, the command also sets `AMP_URL` (the Agent Manager address) and passes a bare `-e AMP_SCAN_TOKEN`, never the token itself, so the token stays out of the shell history, the process list and `docker inspect`. The console shows the scan token (valid for 1 hour, and only for this scan) under the command, as dots, with its own copy button. The scan asks for the token, with hidden input, when `AMP_SCAN_TOKEN` is empty; without a terminal it then stops before listing anything. A token already exported in `AMP_SCAN_TOKEN` is used without asking, and the scan shows when it expires. Without `AMP_URL` the scan only saves the results. The token must be the one Agent Manager issued, but it may expire during the scan (see [Results](#results)).

| Option | Meaning |
|---|---|
| `--scan-id <id>` | The scan that Agent Manager issued. Required. |
| `--github-org <org>` | Scan a GitHub organization or user account. Required. |
| `--all-repos` or `--repos a,b` | GitHub: every repository, or the named ones. |
| `--include-private` | GitHub: also scan private repositories. |
| `--github-api-url <url>` | GitHub: the GitHub API address. It must be `https://`. The default is `https://api.github.com`. |
| `--read-ci` | Also read CI pipeline definitions. |
| `--ai-review` | Use AI-enhanced detection: an LLM checks the agents the rules are not sure of. The command asks for the LLM settings (see below). |
| `--max-ai-checks <n>` | The most AI checks in the scan, from 1 to 10,000 (default 1,000; also `AMP_AI_MAX_CHECKS`, which the option wins over). Needs `--ai-review`. |
| `--yes` | Scan without asking to confirm the repository list, and with a scan token upload without asking (also `AMP_SHADOW_YES=1`; the older `AMP_SCAN_YES=1` still works). Needed without a terminal. |

`--repos` takes at most 5000 names, given as `name` or `<org>/name`. `--github-api-url` accepts only `https://` addresses, so the GitHub token is never sent unencrypted. `AMP_URL` accepts `http://` or `https://` (local Docker Compose uses `http://host.docker.internal:9000`). When it is plain `http://`, `scan` and `upload` warn that the scan token will be sent to it unencrypted, before they use the token.

The command asks in the terminal for the secrets Agent Manager never receives. In a terminal it shows one dot for each character typed or pasted (at most 24, then the count), never the characters, and then only how many it received; without key-by-key input it reads them like a password prompt. It asks for a GitHub token only with `--include-private` (a fine-grained token with read-only Contents access). `docker run -it` gives the command the terminal it needs. To skip the question, or to run without a terminal, export `GITHUB_TOKEN` in your shell and pass it to the container with `-e GITHUB_TOKEN`, which copies an exported variable into the container. A GitHub scan of public repositories also uses `GITHUB_TOKEN` when it is passed, for a higher API rate limit, but never asks for it.

With `--ai-review`, the command then asks for the LLM it reviews with. In a terminal the provider is chosen from a menu (arrow keys, or `j`/`k`, and Enter); the other settings are typed, and Enter takes the default shown. Agent Manager never receives these settings or the key, and nothing is saved.

| Question | Variable | Default |
|---|---|---|
| LLM provider: `openai` (any OpenAI-compatible API) or `anthropic` | `AMP_LLM_PROVIDER` | None |
| LLM address | `AMP_LLM_URL` | At the prompt, `https://api.openai.com/v1` or `https://api.anthropic.com` |
| LLM model | `AMP_LLM_MODEL` | None |
| LLM API key, shown as dots | `AMP_LLM_API_KEY` | None |

A set variable skips its question. Without a terminal, each one needs its variable, and `AMP_LLM_URL` has no default there, so a gateway's key is never sent to the public API by mistake. Before the key is asked for, the command shows the provider, the address, the model and the scan's limit of AI checks; for the key it shows only where it came from (`✓ from AMP_LLM_API_KEY`) or how many characters it received. The address is the API base: requests go to `<address>/chat/completions` for `openai`, and to `<address>/v1/messages` for `anthropic` (or `<address>/messages` when the address already ends in `/v1`). It accepts `http://` or `https://`, with no user name, query or fragment, and the command warns before sending the key over plain `http://`. The key must be ASCII. Requests use temperature 0 and send the answer limit as `max_tokens`, which OpenAI-compatible servers (vLLM, Ollama, LiteLLM and others) accept. OpenAI's reasoning models (the gpt-5 family and the o-series) refuse both, so for them the command sends `max_completion_tokens` and no temperature instead. Azure OpenAI works only through its `/openai/v1` address with a key it accepts as a Bearer token; classic deployments (an `api-key` header and an `api-version` query) do not. A busy or rate-limited LLM (HTTP 429, 5xx, or Anthropic's 529) is tried up to 3 times; a timed-out request is not sent again.

AI-enhanced detection sends the LLM each Not sure agent outside test code, one request each, while the repository is still on disk: the file's import lines and the function or class around the match, about 200 lines at most, marked as untrusted data. The code is never saved or sent to Agent Manager. The LLM answers whether it is an agent, with a short reason. Confirmed agents go into the results, shown as "Confirmed by: AI"; the others do not. The report records each outcome (`confirmed`, `rejected`, `failed` or `not_reviewed`) and reason. A scan makes at most 1,000 AI checks. To change the limit, add `--max-ai-checks <n>` to the command or pass `-e AMP_AI_MAX_CHECKS=<n>`, from 1 to 10,000; the option wins when both are set, and the variable is read only with `--ai-review`. Each check is one LLM request with up to about 200 lines of code, so a higher limit costs more time and usage on your LLM key. When the limit leaves Not sure agents unchecked, the command says so once; the results then show how many Not sure agents in each repository were not checked, and the report records them as `not_reviewed`. AI-enhanced detection stops for the rest of the scan when the LLM refuses the key (HTTP 401 or 403), does not know the model or address (404), or fails or answers in the wrong format 5 times in a row. Any other LLM error fails only that check. The scan goes on either way.

The command lists the repositories it will scan, with those not found (counted as scanned, with no agents) and those it cannot scan shown apart, and asks to confirm. Declining scans nothing and exits 0; the scan in Agent Manager waits for results until you cancel it there (Shadow Agent Discovery, Scans, Cancel scan), or until a newer scan of the platform publishes results. Ctrl-C cancels with exit 1. `docker stop` (SIGTERM) or closing the terminal (SIGHUP) also stops the scan, with exit 143 or 129, and the downloaded code is deleted first. Each repository is downloaded as an archive into a private temporary folder, scanned, and deleted before the next. Files a repository's `.gitattributes` marks `export-ignore` are not in the archive, so they are not scanned. Folders of dependencies, vendored copies of other projects and build output (`node_modules`, `vendor`, `third_party`, `dist`, ...) and hidden folders are not scanned either. Archive entries that are links or devices, or whose paths hold control characters or Unicode bidirectional controls, are not written or scanned; they are counted as skipped files. Each request has an overall time limit, from connecting to the last byte: 5 minutes for an API call, 2 minutes for each LLM answer, and for a repository archive 5 minutes plus the time to download 1 GiB at 4 Mbit/s (about 39 minutes). A slower request fails as timed out. The time to look up the host name counts too, but a lookup that hangs ends only when the system's DNS resolver gives up. A repository that fails is reported as failed and the scan goes on. In a terminal, each repository has one status line, redrawn in place, that shows the download (size and speed), the files scanned and the AI checks done, and is then replaced by its result and how long it took.

### Results

Every scan saves two files in the folder the command runs in (`/out` in the container), also when it found no agent:

- `report.json`: what the scan did, repository by repository, with every finding, proven or not sure, and the AI-enhanced detection outcomes. It stays on your machine.
- `results-<scan id>.json`: what Agent Manager receives, and nothing else: the confirmed agents with their evidence, and the lists of scanned and failed repositories. It holds no Not sure findings, review reasons, code or secrets. Its `results` object is exactly the body a direct upload sends; its `summary` (organization and counts) is for display only.

All files are written atomically, so a failed write never leaves half a file. One upload (one file) holds at most 5,000 agents and 8 MiB. When the results are larger, they are split into parts, up to 8, in scan order (one repository's agents may span two parts), and each part is a file of its own, `results-<scan id>-part-<n>-of-<N>.json` (version 2 of the format), instead of `results-<scan id>.json`. Every part repeats the repository lists, and holds `part`, `parts` and a `resultsId` shared by the parts of one scan and derived from their content, so building the parts again from the same `report.json` gives identical parts. The Done section then says how many agents went into how many files, for example `12,400 agents in 3 files: results-<id>-part-1-of-3.json … part-3-of-3.json`. Saving the results also removes earlier results files of the same scan ID from the folder.

Only when the agents do not fit in 8 parts of 5,000 agents and 8 MiB each do whole repositories go into the results in scan order while they fit, and each one that does not is sent as failed: Agent Manager keeps the agents it already has of a failed repository, so none is marked gone. The command names those repositories and exits 5. After a scan of named repositories it also prints the `--repos=` to scan them again; after a scan of every repository it does not, since a `--repos` scan of such a platform would mark the agents of the repositories it leaves out as gone: list fewer repositories in each platform instead. A repository with more than 40,000 agents, or more than 8 parts of 8 MiB of them, on its own cannot be uploaded in any scan. Results over the other limit (5000 names in each repository list) are not cut down, since a cut list would tell Agent Manager that agents were gone: the command says so, saves only `report.json`, and exits 1. Evidence past the 10th of an agent is left out.

Without a scan token, the command ends by naming the files and the next step: in Agent Manager, open Shadow Agent Discovery, then Scans, choose **Upload results** on the scan and pick `results-<scan id>.json`, or select all the part files at once. You upload them signed in as yourself, at any time: the scan waits for results until they arrive or you cancel it.

With a scan token, the command then asks `Upload the results to Agent Manager now? (Y/n)`; Enter uploads. Only what you type after the question answers it, so a key pressed during the scan cannot. `--yes` (or `AMP_SHADOW_YES=1`) uploads without asking. Without a terminal and without `--yes` nothing is uploaded and the command exits 0. If you decline, the token has expired (the scan does not stop for it, and an hour that runs out while the question waits counts too), or the upload fails, the files stay and the command says to upload the results file in Agent Manager instead, unless the console could not help either (the scan already has results, for example). Parts are uploaded one by one, in order; Agent Manager completes the scan when the last arrives. If a part fails, the command stops, says which parts were uploaded, and names the part files still to upload. A 409 on a part shows Agent Manager's reason first: for example, the scan no longer waits for results, that part was already uploaded with different results, or the organization stores as many discovered agents as it may. An Agent Manager older than this scanner does not take results in parts (HTTP 404, exit 2): update Agent Manager, or scan fewer repositories in each platform so the results fit in one file.

A scan in a terminal, with a scan token, looks like this:

```text
AMP shadow agent scan · wso2 on github.com

◆ Agent Manager
  Scan token  ✓ from AMP_SCAN_TOKEN, expires at 16:29 UTC

◆ AI-enhanced detection
  Provider   openai · https://api.openai.com/v1
  Model      gpt-4o-mini
  AI checks  at most 1,000 in this scan
  API key    ✓ received (164 characters)

◆ Repositories (1)
  agent-manager
  ! No GitHub token: about 25 repositories an hour.
    Pass -e GITHUB_TOKEN for more.

? Scan 1 repository? (y/N) y

◆ Scanning
  ✓ agent-manager   6 agents · 4 in test code · 1,194 files · 11s

◆ Results
  Agents     6: 5 proven, 1 confirmed by AI
  Test code  4 more, not published
  Files      1,194 scanned

◆ Done
  Report     report.json in this folder
  Results    results-3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f.json in this folder

? Upload the results to Agent Manager now? (Y/n) y

✓ Uploaded to Agent Manager: 6 agents saved.
  Files marked export-ignore in .gitattributes were not scanned.
```

Without a scan token, the Done section ends with the next step instead:

```text
◆ Done
  Report     report.json in this folder
  Results    results-3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f.json in this folder
  Next       Upload results-3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f.json
             in Agent Manager: Shadow Agent Discovery, Scans, Upload results.
  Files marked export-ignore in .gitattributes were not scanned.
```

Colour is used only in a terminal, and not when `NO_COLOR` is set; the symbols become ASCII (`*`, `v`, `!`, `x`, `?`) when the terminal is not UTF-8. Without a terminal (`docker run` without `-t`, or CI), the output has the same sections in plain lines, with no colour, cursor movement or times, and each step of a repository (downloading, scanning, AI check) on a line of its own.

`upload` uploads a saved `results-<scan id>.json`, one or more part files (sent in part order; they must be parts of the same results), or a `report.json` (from which it builds the same body, or byte-identical parts), with a scan token, such as after a network failure. After a direct upload stopped part-way, upload the part files it names, or `report.json` again: Agent Manager accepts a part it already has when it is identical. When the files given are only some of the parts, the command says how many parts Agent Manager has, and the scan stays pending until the rest are uploaded. It needs `AMP_URL`. After it checks the files, it asks for the scan token as `scan` does: with hidden input, shown as dots, so the token stays out of the shell history. A token already exported in `AMP_SCAN_TOKEN` and passed with `-e AMP_SCAN_TOKEN` is used without asking. Without a terminal, and on a terminal that would show the input, it stops and says to pass `-e AMP_SCAN_TOKEN`. The token needs at least a minute left, and the file must be for the scan ID given. Without a usable token, upload the results file in Agent Manager instead. In the folder that holds the file:

```bash
docker run --rm -it --user "$(id -u):$(id -g)" -v "$PWD:/out" -e AMP_URL=… <image> upload --scan-id <id> /out/results-<id>.json
```

The question shows a dot for each character, and is then replaced by what it received:

```text
◆ Agent Manager
  Scan token  ✓ received (846 characters)
Uploaded to Agent Manager: scan succeeded, 6 agents saved.
```

Only certain agents are in the results: those the rules prove, and, with AI-enhanced detection, those it confirms. Agents in test code never are. Each scan accepts results once.

| Exit code | Meaning |
|---|---|
| 0 | Success: the results were saved (and uploaded, when the command uploaded them), or you chose not to upload them, or the scan outlived its token (upload the results file in Agent Manager) |
| 1 | Runtime error, including results over Agent Manager's limits, and an upload Agent Manager refused with HTTP 409, such as a scan no longer waiting for results |
| 2 | Configuration or usage error, including a scan Agent Manager does not know for the token's organization, or an Agent Manager that does not take results in parts (HTTP 404) |
| 3 | Authentication error: the scan token expired before `upload` ran, or Agent Manager refused it |
| 4 | Agent Manager requires a newer runner |
| 5 | Partial failure: the results were saved, but some repositories failed, the repository list was incomplete, or the scan stopped early (the Git host refused the token or its rate limit was used up) |

## Development

Python 3.12 is required. From this folder:

```bash
uv venv --python 3.12 .venv && . .venv/bin/activate
make install-dev
make lint format-check type-check test
make help        # every target
```

### Dependencies and licences

Runtime dependencies must be MIT or Apache-2.0, and `tree-sitter-language-pack` must never be added.

1. Edit the exact pins in both `requirements.in` and `[project].dependencies` in `pyproject.toml`.
2. Run `make lock` to regenerate `locks/requirements-linux-py312.txt` (hash-pinned, needs PyPI access and `uv`).
3. Run `make install-dev licenses` to regenerate `licenses/THIRD_PARTY_LICENSES.md`.
4. Run `make check-lock check-deps check-wheels`.

A package whose licence is not MIT or Apache-2.0 can be accepted only after review, by adding its exact `name==version` to `licenses/exceptions.txt`. GPL-family licences cannot be excepted.

### Container image

```bash
make docker-build VERSION=0.0.0-dev
make docker-smoke VERSION=0.0.0-dev
```

The image runs as user 10001 by default, and as the caller's user with `--user`. It is built for a read-only root file system: the only writable paths it needs are `/tmp` (also `HOME`) and the `/out` mount.

### Releasing

The runner has its own version, separate from Agent Manager's, and is published only to `ghcr.io/wso2/amp-agent-discovery-scanner:<version>`. The scan command runs on the customer's machine, which pulls the image with no sign-in, so it stays public for every release, including builds whose other images go to a private registry. Every Agent Manager release pins a runner version, and older versions stay published.

To release a change to the runner, use two PRs. The image is built only from `main`, and its digest is known only once it is published:

1. Bump `"agent-discovery-scanner".version` in `.github/release-config.json`. After it merges, run the **AMP Agent Discovery Scanner Image Release** workflow (`agent_discovery_scanner_image_release.yaml`) from `main`.
2. Pin the published version and its digest in `shadowRunnerVersion` and `shadowRunnerDigest` in `agent-manager-service/config/config_loader.go`, and in `agentManagerService.config.shadowRunner.image.tag` and `.digest` in the `wso2-agent-manager` chart's `values.yaml` (and their defaults in `values.schema.json`). Tests keep these equal, and never newer than `release-config.json`.

Merge the second PR before the next Agent Manager release, which also runs the workflow, so the release pins the new version. The workflow builds `linux/amd64` and `linux/arm64` and stamps the version into the image. It builds only from `main` or an `amp-patch-*` branch, only in `wso2/agent-manager`, and never rebuilds or overwrites a published version, so a release that did not bump the runner leaves it as it is. The first run creates the `amp-agent-discovery-scanner` package, which ghcr makes private: a `wso2` organization admin makes it public once, or customers cannot pull it.

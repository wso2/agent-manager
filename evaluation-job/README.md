# AMP evaluation runner

`evaluation-runner` scores agent traces. It asks observability-controller for work, gets a batch of
traces and the evaluators of a monitor run, scores it and sends the scores back. It scores one
batch at a time; more runners score more batches at once. The runner holds no database login and
keeps nothing between batches. The judge key it receives lives only while that batch is scored.

One image, on Python 3.13.

It runs three kinds of evaluator:

- **built-in**: from `libs/amp-evaluation`
- **custom judge**: a prompt an LLM answers, through the judge connection in the request
- **custom code**: Python a user wrote, run in a locked-down sandbox

## How it gets work

The runner calls the server at `EVALUATION_CONTROLLER_URL`, observability-controller's runner port, and
sends the runner token (`EVALUATION_RUNNER_TOKEN`, or the file `EVALUATION_RUNNER_TOKEN_FILE` names) as
a bearer token. The server never calls the runner. [PROTOCOL.md](PROTOCOL.md) states the calls and
the bodies in full.

| Call | What it does |
|---|---|
| `POST {url}/runner/v1/jobs/request` | Asks for a batch. The server holds the call up to 50 seconds, then answers `204` (no work) or `200` with a job. |
| `POST {url}/runner/v1/jobs/{job_id}/renew` | Every 30 seconds while the batch is scored. `409` means the batch was given to another runner: the runner stops it and sends no result. |
| `POST {url}/runner/v1/jobs/{job_id}/result` | Sends `{"answer": {...}}`, or `{"error": "..."}` when the whole batch could not be scored. While the server is away the runner sends it again, until it is taken or the job is lost. |

- No work, or the server is away: the runner waits a little longer each time (up to 5 seconds
  after "no work", up to 30 when the server can't be reached) and asks again. It never exits
  because the server is away.
- A refused token (`401`): one log line that names `EVALUATION_RUNNER_TOKEN`, without the token, and a new
  try every 30 seconds.
- A job that can't be renewed before its lease ends is stopped, and no result is sent.
- On SIGTERM the runner stops asking. A batch being scored has `EVALUATION_RUNNER_STOP_SECONDS`
  to finish and send its result; after that it is killed, and the server hands it out again when
  its lease ends.

The runner has one route of its own, for the container's health check:

| Route | What it does |
|---|---|
| `GET /healthz` | Says the work loop is alive, and whether custom code can run: `{"status": "ok", "customCode": "on"}`, or `"off"` with a `reason`. `503 {"status": "stalled"}` when the loop shows no sign of life for 3 minutes, and `503 {"status": "broken"}` while the runner stops after a failed cleanup. |

A batch:

```json
{
  "evaluators": [
    {"name": "Speed", "identifier": "latency_performance", "builtin": true, "config": {"max_latency_ms": 30000}},
    {"name": "Polite", "identifier": "polite", "builtin": false, "kind": "llm_judge", "level": "trace",
     "source": "Rate how polite this answer is: {trace.output}", "config": {"model": "gpt-4o-mini"}},
    {"name": "Short", "identifier": "short", "builtin": false, "kind": "code", "level": "trace",
     "source": "def short(trace: Trace) -> EvalResult: ...", "config": {}}
  ],
  "judge": {"baseUrl": "https://gateway.example.com/openai/v1", "model": "gpt-4o-mini", "apiKey": "...", "apiKeyHeader": "api-key"},
  "traces": [{"traceId": "...", "spans": [...]}]
}
```

`evaluators` take the shape of the run's evaluators. `traces` are what observability-controller returns
for one trace with its spans, at most 20. `judge` is needed only when a judge runs:

- `baseUrl`: an OpenAI- or Anthropic-style address. A judge model without a provider gets `openai/`.
- `apiKey`: the judge key, required. The runner passes no key of its own environment to a judge.
- `apiKeyHeader`: the header that carries the key. `api-key` (the default) suits an AI Gateway proxy.
  `Authorization` sends the key as a bearer token, for OpenAI's own address; `x-api-key`, for
  Anthropic's own address, sends it in that header alone.

The answer has a score, a skip reason or an error for each evaluator and each trace or span, and
one error for each evaluator that could not run at all:

```json
{
  "scores": [
    {"evaluator": "Speed", "level": "trace", "traceId": "...", "score": 1.0, "explanation": "Latency: 2000ms (max: 30000ms)"},
    {"evaluator": "Agent", "level": "agent", "traceId": "...", "spanId": "...", "spanLabel": "planner", "skipReason": "..."}
  ],
  "errors": [{"evaluator": "Short", "error": "the code ran longer than 30 s"}]
}
```

## Custom judge prompts

A prompt is text with `{field}` placeholders from a fixed list:
`{trace.input}`, `{trace.output}`, `{trace.format_spans()}`, `{agent_trace.format_steps()}`,
`{llm_span.model}`, `{len(trace.spans)}`, and so on, or a setting of the evaluator such as `{domain}`.
Write `{{` and `}}` for braces. Nothing in a prompt is evaluated, and any other placeholder is
refused. Trace content goes into the prompt between `<untrusted>` tags.

## The sandbox

Each custom code evaluator in a batch runs in one child process, as the user `sandbox` (ID 47110),
with none of the runner's environment, `/sandbox` as its folder, no new privileges, a seccomp filter that
refuses sockets, tracing, namespaces, memfd files and running another program, and limits on
memory, processes, CPU time, file size, open files and wall time. Its `oom_score_adj` is 1000 and
it is not dumpable, so it can't lower that, and the kernel kills it first when the container runs
out of memory. After each call the runner, as root, stops and kills every process of that user; then a
cleaner, run as that user, empties `/sandbox`. If a process won't die or the folder can't be
emptied, the runner sends the batch's result, `/healthz` answers 503 and the runner exits with status 1.
Run it with a restart policy (`restart: unless-stopped` in Compose) so it comes back clean.

At start the runner checks that all of this holds. If it doesn't, custom code is off and
`/healthz` says why. Built-ins and judges still run.

## Settings

| Variable | Default | Meaning |
|---|---|---|
| `EVALUATION_CONTROLLER_URL` | none, required | Where the runner asks for work: observability-controller's runner port, `http://` or `https://`. A runner on another machine needs `https://` |
| `EVALUATION_RUNNER_TOKEN` | none | The runner token, sent as a bearer token with every call |
| `EVALUATION_RUNNER_TOKEN_FILE` | none | The path of a file that holds the runner token, mode 0600 and owned by the runner's user. Set this or `EVALUATION_RUNNER_TOKEN`: both, neither, or a blank file stops the runner at start |
| `EVALUATION_RUNNER_ID` | the host name | The runner's name in its job requests |
| `EVALUATION_RUNNER_PORT` | `8080` | Port of `/healthz` |
| `EVALUATION_RUNNER_CUSTOM_CODE` | `on` | `off` turns custom code off |
| `EVALUATION_RUNNER_MAX_TRACES` | `20` | Traces in one batch |
| `EVALUATION_RUNNER_MAX_BODY_MB` | `8` | Size of the batch in one job |
| `EVALUATION_RUNNER_BATCH_SECONDS` | `600` | Time for one batch. Nothing new starts after 80% of it, and the scorer is killed after it |
| `EVALUATION_RUNNER_STOP_SECONDS` | `8` | Time a batch has to finish after SIGTERM. Keep it under the container's stop timeout |
| `EVALUATION_RUNNER_JUDGE_TIMEOUT_SECONDS` | `60` | Wait for one judge answer, and never past the batch's time |
| `EVALUATION_RUNNER_SANDBOX_MEMORY_MB` | `512` | Address space of each sandbox process |
| `EVALUATION_RUNNER_SANDBOX_PROCESSES` | `32` | Processes and threads of the sandbox user |
| `EVALUATION_RUNNER_SANDBOX_CPU_SECONDS` | `20` | CPU time of each sandbox process. One process runs one evaluator on every item of a batch |
| `EVALUATION_RUNNER_SANDBOX_FILE_MB` | `16` | Size of a file the sandbox writes |
| `EVALUATION_RUNNER_SANDBOX_WALL_SECONDS` | `30` | Time for one custom code evaluator to score every item of a batch |
| `EVALUATION_RUNNER_SANDBOX_OPEN_FILES` | `64` | Open files of each sandbox process |
| `LOG_LEVEL` | `INFO` | Log level: `DEBUG`, `INFO`, `WARN` or `ERROR` |

Any bad setting stops the runner at start. A limit the kernel refuses turns custom code off.

## Running it

Run the container with these settings. At start the runner turns custom code off, and `/healthz`
says why, unless all of these hold: cgroup v2 memory and process limits are set; the root file
system is read-only; the runner has no capability beyond SETUID, SETGID and KILL, and can start a
process as the sandbox user and kill it; `/sandbox` is a mount of its own, owned by that user; the
child's lock-down holds and it can write nowhere but `/sandbox`. The network can't be checked, since
the runner needs a way out to the server and the judge; the seccomp filter refuses sockets to the
child. The other settings (`--cpus`, `--ipc none`, the tmpfs sizes, `no-new-privileges`) are not checked.

```bash
docker run -d --name evaluation-runner \
  --memory 1g --memory-swap 1g --pids-limit 256 --cpus 1 \
  --cap-drop ALL --cap-add SETUID --cap-add SETGID --cap-add KILL \
  --security-opt no-new-privileges:true --read-only --ipc none \
  --tmpfs /tmp:size=16m,mode=0700 \
  --tmpfs /sandbox:size=64m,mode=0755,uid=47110,gid=47110,nr_inodes=4096 \
  --tmpfs /dev/mqueue:ro,size=4k,mode=0755 \
  -e EVALUATION_CONTROLLER_URL=http://observability-controller:8081 \
  -e EVALUATION_RUNNER_TOKEN \
  evaluation-runner:0.0.0-dev
```

`-e EVALUATION_RUNNER_TOKEN` takes the token from your shell, so it is not written in the command.
Agent Manager's Compose files mount the token as a file instead and set `EVALUATION_RUNNER_TOKEN_FILE`.
The file is the runner's own, mode 0600, so custom code, which runs as another user, can't read it;
the runner refuses a file that others can read.

Put the runner on a network that reaches observability-controller's runner port and the judge
connection's host, an LLM provider or an AI Gateway proxy, and nothing else. Nothing needs to reach the runner but the health check. To score
more batches at once, run more runners with the same settings.

Judge calls don't use `HTTPS_PROXY`: the process that calls the judge starts with only `PATH`,
`LOG_LEVEL` and the `EVALUATION_RUNNER_*` settings, so proxy variables never reach it. The calls to
observability-controller use no proxy either.

Judge calls follow no redirect: a judge address that answers with a redirect fails that item, so the
key is sent to no other address.

The `http` address above is for a runner beside the server on a private network. A runner on
another machine needs an `https` address, or the token travels unencrypted.

## Make targets

```bash
make test          # unit tests, against a fake server; run them on Python 3.13
make lint format-check type-check
make docker-build  # evaluation-runner:$(TAG), from the local libs/amp-evaluation
make sandbox-test  # attacks the sandbox in the built image: containers named amp-eval-sandbox-*, 1 GB, no network
```

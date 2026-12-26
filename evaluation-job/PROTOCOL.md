# The runner protocol

How `evaluation-runner` gets work from observability-controller. The runner calls out, asks for work and
waits. The server never calls the runner. `main.py` is the runner's side of this file.

## What the runner is given

| Variable | Meaning |
|---|---|
| `EVALUATION_CONTROLLER_URL` | The server's address, `http://` or `https://`: observability-controller's runner port. It may end in a path. |
| `EVALUATION_RUNNER_TOKEN` | The runner token. |
| `EVALUATION_RUNNER_TOKEN_FILE` | Instead of `EVALUATION_RUNNER_TOKEN`: the path of a file that holds the runner token. |

Every call is a `POST` under `{EVALUATION_CONTROLLER_URL}/runner/v1/jobs` and sends
`Authorization: Bearer <token>`. Bodies are JSON. The runner follows no redirect and uses no proxy.

## 1. Ask for a job

`POST {url}/runner/v1/jobs/request`

```json
{"runner_id": "runner-1", "python": "3.13", "custom_code": true}
```

| Field | Meaning |
|---|---|
| `runner_id` | A name for this runner: `EVALUATION_RUNNER_ID`, or the container's host name. At most 128 characters. It is a label, not a credential. |
| `python` | The runner's Python version. |
| `custom_code` | `false` when this runner can't run custom code; left out, it can. Such a runner gets a batch with a custom code evaluator only when no runner that can run custom code asked for work or renewed a job in the last 60 seconds, and that evaluator then gets an error. |

The server holds the call for up to 50 seconds. The runner waits 65 seconds for the answer.

| Answer | Meaning |
|---|---|
| `204` | No work. |
| `200` | A job: `{"job_id": "...", "lease_seconds": 60, "batch": {...}}` |
| `401` | The token is refused. |

- `job_id`: 1 to 128 letters, digits, `-` or `_`.
- `lease_seconds`: a number above 0, at most 3600. The job is the runner's for that long.
- `batch`: see [The batch](#the-batch). Its JSON, as the server writes it, may be up to
  `EVALUATION_RUNNER_MAX_BODY_MB` (8 MiB) long. The limit covers the batch only: the runner reads
  64 KiB more than that, for the rest of the answer.

An answer that is larger, is not this JSON, or has another status is not a job. The runner logs it
once and asks again later. It can't send an error for it, so the job comes back when its lease ends.

## 2. Renew the job

`POST {url}/runner/v1/jobs/{job_id}/renew`, with no body, every 30 seconds while the batch is
scored and until its result is taken. If the lease is shorter than 60 seconds, every half lease.

| Answer | What the runner does |
|---|---|
| `2xx` | The lease starts again from now. |
| `409` | The job was given to another runner. The runner stops the batch and sends no result. |
| Anything else, or no answer | Tries again every 5 seconds. If no renewal is taken before the lease ends, it stops the batch and sends no result. |

## 3. Send the result

`POST {url}/runner/v1/jobs/{job_id}/result`, with one of:

```json
{"answer": {"scores": [], "errors": []}}
```

```json
{"error": "the batch took longer than 600 s"}
```

`answer` is [The answer](#the-answer). `error` is why the whole batch could not be scored: the
batch is not a batch (for example `evaluators must be a list of 1 to 50`), it ran past
`EVALUATION_RUNNER_BATCH_SECONDS`, or the scorer failed. The server hands such a batch out again,
to the next runner that asks, 3 tries in all.

| Answer | What the runner does |
|---|---|
| `2xx` | Done. It asks for the next job. |
| `409` | The job was given to another runner. The result is dropped. |
| Any other `4xx`, except `408` and `429` | The result is refused. It is dropped. |
| `408`, `429`, `5xx`, or no answer | Tries again after 1 second, doubling up to 30, and keeps renewing. It stops only when the job is lost (a `409`, or a lease that ran out because no renewal was taken) or the runner's stop time is over. |

## The batch

What one job carries: the evaluators of a monitor run, the judge connection and the traces to score.

```json
{
  "evaluators": [
    {"name": "Speed", "identifier": "latency_performance", "builtin": true, "config": {"max_latency_ms": 30000}},
    {"name": "Polite", "identifier": "polite", "builtin": false, "kind": "llm_judge", "level": "trace",
     "source": "Rate how polite this answer is: {trace.output}", "config": {"model": "gpt-4o-mini"}},
    {"name": "Short", "identifier": "short", "builtin": false, "kind": "code", "level": "trace",
     "source": "def short(trace: Trace) -> EvalResult: ...", "config": {}}
  ],
  "judge": {"baseUrl": "https://gateway.example.com/openai/v1", "model": "gpt-4o-mini", "apiKey": "..."},
  "traces": [{"traceId": "...", "spans": []}]
}
```

| Field | Meaning |
|---|---|
| `evaluators` | 1 to 50, with different names. |
| `evaluators[].name` | The evaluator's name in the monitor. The answer uses it. |
| `evaluators[].identifier` | A built-in's name in `amp-evaluation`, or a custom evaluator's identifier. |
| `evaluators[].builtin` | `true` for a built-in. |
| `evaluators[].kind` | `code` or `llm_judge`. Needed for a custom evaluator. |
| `evaluators[].level` | `trace`, `agent` or `llm`. Needed for a custom evaluator. |
| `evaluators[].source` | A custom evaluator's Python code or judge prompt, at most 256 KiB. |
| `evaluators[].config` | The evaluator's settings, an object. |
| `judge` | The judge connection. Needed only when a judge runs. |
| `judge.baseUrl` | An OpenAI- or Anthropic-style address, `http://` or `https://`. Judge calls follow no redirect: a redirect answer fails the item. |
| `judge.model` | The model for a judge that names none. |
| `judge.apiKey` | The judge key. It lives only while the batch is scored and never reaches custom code. |
| `judge.apiKeyHeader` | The header that carries the key. `api-key` when left out. |
| `traces` | 1 to `EVALUATION_RUNNER_MAX_TRACES` (20), with different `traceId`s. Each is a trace with its spans, as observability-controller returns it. |

## The answer

What the runner sends back for a batch it scored.

```json
{
  "scores": [
    {"evaluator": "Speed", "level": "trace", "traceId": "...", "score": 1.0, "explanation": "Latency: 2000ms (max: 30000ms)"},
    {"evaluator": "Agent", "level": "agent", "traceId": "...", "spanId": "...", "spanLabel": "planner", "skipReason": "..."},
    {"evaluator": "Polite", "level": "trace", "traceId": "...", "error": "..."}
  ],
  "errors": [{"evaluator": "Short", "error": "the code ran longer than 30 s"}]
}
```

| Field | Meaning |
|---|---|
| `scores[]` | One row for each evaluator and each trace or span it scored. |
| `scores[].evaluator`, `level`, `traceId` | Always there. |
| `scores[].spanId` | The scored span, for an `agent` or `llm` score. |
| `scores[].spanLabel` | The agent's name or the model, when the span has one. |
| `scores[].score`, `explanation` | A score from 0 to 1 and its reason. |
| `scores[].skipReason` | Instead of a score: why this one was skipped. |
| `scores[].error` | Instead of a score: why this one failed. |
| `errors[]` | One row for each evaluator that could not run at all: `evaluator` and `error`. |

A row has exactly one of `score`, `skipReason` and `error`. Text is cut to 10,000 characters.

## What the server can count on

- A runner scores one batch at a time. It asks for the next job only after the result is taken or
  the batch is given up.
- A runner holds nothing between jobs. A job ID it is handed again is scored again.
- `job_id` is all that ties a renewal or a result to a hand-out. So that `409` can tell a late
  runner from the one that has the batch now, each hand-out of a batch needs a job ID of its own.
- When the runner is told to stop (SIGTERM), it closes a job request that is waiting. A batch being
  scored has `EVALUATION_RUNNER_STOP_SECONDS` (8) to finish and send its result. After that the
  runner kills it and sends nothing, and the job comes back when its lease ends.
- A job request whose connection was closed while the server held it should be given no job.
- A result can come twice: the runner sends it again when the first answer was lost. The server
  should answer `409` to a result for a job that is no longer on lease, and change nothing. The
  runner then drops it.

## How long the runner waits before it asks again

| What happened | Wait |
|---|---|
| A job was scored | None. |
| No work (`204`) | 1 second, doubling up to 5. |
| The server can't be reached, or its answer is not a job | 1 second, doubling up to 30. |
| The token is refused | 30 seconds. One log line, without the token. |

The runner never exits because the server is away.

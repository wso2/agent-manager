# evaluation-job — agent guide

The folder holds **evaluation-runner** (image `amp-evaluation-runner`, Python 3.13). It asks
observability-query for work, scores a batch of traces with built-in, custom judge and custom code
evaluators, and sends the result back. See [README.md](README.md) for the settings and
[PROTOCOL.md](PROTOCOL.md) for the three calls and their JSON.

## Files

| File | Role |
|---|---|
| `main.py` | The front: the work loop (ask for a job, renew it, send the result), the start-up check, one scorer process per batch, cleanup after it, `/healthz`. |
| `scorer.py` | Scores one batch in its own process: checks the request, runs built-ins and judges with `amp-evaluation`, sends custom code to the sandbox. |
| `sandbox.py` | `Sandbox`: runs custom code as the sandbox user and reads its results; `clean()` and `check()`. |
| `sandbox_child.py` | The child's code: locks itself down, loads the custom code as main's job did, writes one JSON line per item. |
| `prompts.py` | Fills custom judge prompts from a fixed list of fields. |
| `settings.py` | `EVALUATION_RUNNER_*` settings, the server address and token, and JSON logging. |
| `PROTOCOL.md` | The calls between the runner and observability-query. Change it with `main.py`, and the server's side with both. |
| `sandbox_checks.py`, `test_sandbox_image.py` | Attacks on the sandbox, run in the real image by `make sandbox-test`. `sandbox_checks.py` also holds the fake server and fake LLM the unit tests use. |

## Rules that must keep holding

- Custom code runs only in `sandbox_child.py`, as user 47110, never in a process that holds the judge key.
- The harness takes only `score`, `explanation`, `skipReason` or `error` from the child, by position, and refuses an answer with the wrong count. It never unpickles or imports anything the child wrote.
- Prompts are never evaluated: no `eval`, `exec`, `compile` or `str.format` on user text. Trace content is fenced with `fence_untrusted`.
- Logs carry only the runner's own records (`settings.configure_logging`): never the runner token, the judge key, custom code source or trace content. Errors from calls to the server are logged by type or status only.
- The runner token is read once at start and taken out of the environment, so the scorer and the sandbox never get it.
- The runner never exits because the server is away or refuses it: it waits and asks again.
- If the lock-down can't be applied, custom code is off and `/healthz` says why; built-ins still run.
- After each call the harness kills the sandbox user's processes as root before the cleaner runs as that user. If the sandbox can't be cleaned, the runner sends the batch's result and exits with status 1; it never takes another batch with processes left.

## Commands

```bash
make test           # unit tests, against a fake server; the image tests skip without EVALUATION_RUNNER_IMAGE
make lint           # ruff check .
make format-check   # ruff format --check .
make type-check     # mypy on the runner's files
make docker-build TAG=eval
make sandbox-test TAG=eval
```

Config: ruff/mypy target **py313**, line-length 120. `pyproject.toml` holds tool settings only;
the image installs `../libs/amp-evaluation` with `requirements.txt` and the pins in `constraints.txt`.

## Gotchas

- The image builds from the repository root (`Dockerfile.dockerignore` keeps the context small).
- `sandbox_child.py` is passed to the child with `python3 -I -c`, because `/app` is root's only.
- Kubernetes on cgroup v2 sets `memory.oom.group` unless the kubelet has `singleProcessOOMKill`, so an out-of-memory event there kills the whole container. Under Compose only sandbox processes are killed.

Depends on `../libs/amp-evaluation/AGENTS.md` (evaluators, trace parsing, judges).

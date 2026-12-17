"""Run a sample as an external agent against a running Agent Manager.

The sample runs on this machine from the checkout, under `amp-instrument` from
libs/amp-instrumentation (so the PR's instrumentation is what gets exercised),
against a local model stub. Agent Manager registers it as an external agent and
issues its API key; the run passes once the model stub has seen this
invocation's full round trip and the sample has exported spans with that key.
Agent Manager stores no traces, so the spans go to a local sink that checks the
key header and drops them.

Each sample's platform_smoke.py describes how to start it (an ExternalSample)
and calls run().
"""
from __future__ import annotations

import argparse
import contextlib
from dataclasses import dataclass, field
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
from typing import Callable, ContextManager
import urllib.error
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "test/instrumentation-matrix"))
from heavy.amp_client import AmpClient, DeployedAgent, IdpCredentials  # noqa: E402

INSTRUMENTATION = ROOT / "libs/amp-instrumentation"


@dataclass
class ExternalSample:
    """How to install, start and drive one sample on this machine."""

    # Project and agent name prefix; with the 12-character suffix it must stay
    # within Agent Manager's 25-character project name limit.
    name_prefix: str
    app_dir: Path
    requirements: Path
    # Arguments after the venv's python; "{port}" is replaced with the app port.
    command: list[str]
    # GET path that returns JSON once the app is ready.
    health: str
    # Context manager yielding the model stub's base URL (no /v1).
    model: Callable[[], ContextManager[str]]
    # Sample environment for a given model URL and app port.
    env: Callable[[str, int], dict[str, str]]
    invoke: Callable[[str, str], object]
    check_evidence: Callable[[dict, str], None]
    # Optional extra services; given an ExitStack and the reports dir, returns
    # environment entries the app needs to reach them.
    services: Callable[[contextlib.ExitStack, Path], dict[str, str]] | None = None
    extra_env: dict[str, str] = field(default_factory=dict)
    # Prefix of the per-invocation marker the model stub looks for.
    marker_prefix: str = "smoke-"
    # False for a sample that configures its own exporter (init_otel) and so
    # runs without the amp-instrument wrapper.
    auto_instrument: bool = True


def request(url, body=None, headers=None, timeout=30):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(url, data=data, headers={"Content-Type": "application/json", **(headers or {})})
    with urllib.request.urlopen(req, timeout=timeout) as response:
        return json.load(response)


def wait_ready(url, process=None, timeout=120):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        if process is not None and process.poll() is not None:
            raise RuntimeError(f"Process exited before readiness (exit={process.returncode})")
        try:
            return request(url, timeout=3)
        except urllib.error.HTTPError as exc:
            if exc.code not in (404, 502, 503, 504):
                raise
            last = str(exc)
        except (OSError, ValueError) as exc:
            last = str(exc)
        time.sleep(1)
    raise TimeoutError(f"Readiness timed out for {url}: {last}")


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def signal_group(pgid, sig):
    """Signal a process group; False once nothing signalable is left in it.

    macOS answers EPERM for a group whose remaining members are zombies or
    belong to someone else, so that counts as gone too.
    """
    try:
        os.killpg(pgid, sig)
    except (ProcessLookupError, PermissionError):
        return False
    return True


def stop_process(process):
    # The group id is the leader's pid. It is probed while the leader is
    # still unreaped where possible, and only for a few seconds after, so a
    # recycled pid is not a practical concern.
    pgid = process.pid
    if process.poll() is None:
        signal_group(pgid, signal.SIGTERM)
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            signal_group(pgid, signal.SIGKILL)
            process.wait(timeout=5)
    # A wrapper such as amp-instrument can exit before the app it started,
    # which is still flushing spans; wait for the whole group.
    deadline = time.monotonic() + 10
    while signal_group(pgid, 0) and time.monotonic() < deadline:
        time.sleep(0.2)
    signal_group(pgid, signal.SIGKILL)


@contextlib.contextmanager
def started(command, cwd, env, log_path):
    """Start a process in its own session and stop it on exit."""
    with log_path.open("w") as log:
        process = subprocess.Popen(command, cwd=cwd, env=env, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
        try:
            yield process
        finally:
            stop_process(process)


def without_instrumentation_pin(requirements, work):
    # A sample's own amp-instrumentation pin would conflict with the checkout's copy.
    lines = Path(requirements).read_text().splitlines()
    kept = [line for line in lines if not re.match(r"\s*amp[-_]instrumentation\b", line, re.I)]
    if kept == lines:
        return Path(requirements)
    filtered = Path(work) / "requirements.txt"
    filtered.write_text("\n".join(kept) + "\n")
    return filtered


def make_venv(python, work, requirements, log_path, *extra):
    venv = Path(work)
    subprocess.run([python, "-m", "venv", str(venv)], check=True)
    executable = str(venv / "bin/python")
    requirements = without_instrumentation_pin(requirements, venv)
    with log_path.open("a") as log:
        subprocess.run([executable, "-m", "pip", "install", "--disable-pip-version-check", "-r", str(requirements), *extra],
                       stdout=log, stderr=subprocess.STDOUT, check=True)
        subprocess.run([executable, "-m", "pip", "check"], stdout=log, stderr=subprocess.STDOUT, check=True)
    return venv


def base_env():
    # Only what a process needs to run; never the caller's model or telemetry settings.
    return {k: os.environ[k] for k in ("PATH", "HOME", "LANG", "SYSTEMROOT", "LD_LIBRARY_PATH") if k in os.environ}


class _SpanSink(BaseHTTPRequestHandler):
    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length", 0)))
        self.server.exports += 1
        if self.server.key and self.headers.get("x-amp-api-key") == self.server.key:
            self.server.keyed_exports += 1
        self.send_response(200)
        self.send_header("Content-Type", "application/x-protobuf")
        self.send_header("Content-Length", "0")
        self.end_headers()

    def log_message(self, *_):
        pass


@contextlib.contextmanager
def span_sink(key=""):
    """An OTLP/HTTP endpoint that accepts spans and drops them, yielding the server.

    It counts every export, and in keyed_exports those that carried key in
    the x-amp-api-key header, as the instrumentation sends it.
    """
    server = ThreadingHTTPServer(("127.0.0.1", 0), _SpanSink)
    server.key = key
    server.exports = 0
    server.keyed_exports = 0
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield server
    finally:
        server.shutdown()
        server.server_close()


def run(args, sample: ExternalSample):
    reports = args.reports.resolve()
    reports.mkdir(parents=True, exist_ok=True)
    name = sample.name_prefix + uuid.uuid4().hex[:12]
    if len(name) > 25:
        raise ValueError(f"name prefix {sample.name_prefix!r} leaves {name!r} over 25 characters")
    marker = sample.marker_prefix + uuid.uuid4().hex
    client = AmpClient(args.api, IdpCredentials(args.token_url, args.client_id, args.client_secret),
                       org=args.org, environment=args.environment)
    deployed = DeployedAgent(args.org, name, name, args.environment, "", "")
    registered = False
    phase = "dependency installation"
    try:
        with tempfile.TemporaryDirectory(prefix=sample.name_prefix) as work, contextlib.ExitStack() as stack:
            print(f"==> {phase}", flush=True)
            venv = make_venv(args.python, Path(work) / "venv", sample.requirements, reports / "install.log",
                             str(INSTRUMENTATION))

            phase = "external agent registration"
            print(f"==> {phase}", flush=True)
            registered = True
            client.register_external_agent(args.org, name)
            # The sink only checks that the instrumentation sends the key it was given.
            token = "smoke-" + uuid.uuid4().hex

            phase = "model stub and services"
            print(f"==> {phase}", flush=True)
            model_url = stack.enter_context(sample.model())
            service_env = sample.services(stack, reports) if sample.services else {}
            sink = stack.enter_context(span_sink(token))

            phase = "application startup"
            print(f"==> {phase}", flush=True)
            port = free_port()
            env = base_env()
            env.update(sample.extra_env)
            env.update(service_env)
            env.update(sample.env(model_url, port))
            env.update(AMP_OTEL_ENDPOINT=f"http://127.0.0.1:{sink.server_port}/otel", AMP_AGENT_API_KEY=token,
                       AMP_TRACE_CONTENT="true", OTEL_BSP_SCHEDULE_DELAY="100", PYTHONUNBUFFERED="1")
            wrapper = [str(venv / "bin/amp-instrument")] if sample.auto_instrument else []
            command = [*wrapper, str(venv / "bin/python"),
                       *[part.replace("{port}", str(port)) for part in sample.command]]
            app = stack.enter_context(started(command, sample.app_dir, env, reports / "application.log"))
            endpoint = f"http://127.0.0.1:{port}"
            wait_ready(endpoint + sample.health, app)

            phase = "model round trip"
            print(f"==> {phase}", flush=True)
            result = sample.invoke(endpoint, marker)
            evidence = request(model_url + "/evidence")
            (reports / "model-evidence.json").write_text(json.dumps(evidence, indent=2) + "\n")
            sample.check_evidence(evidence, marker)
        # The app has stopped and flushed by now, and the sink was still
        # listening while it did.
        phase = "span export"
        (reports / "result.json").write_text(json.dumps(
            {"response": result, "spanExports": sink.exports, "keyedSpanExports": sink.keyed_exports},
            indent=2, default=str) + "\n")
        if not sink.keyed_exports:
            raise AssertionError(f"the sample exported no spans with its API key "
                                 f"({sink.exports} exports without it)")
        how = "under amp-instrument" if sample.auto_instrument else "with its own exporter"
        print(f"PASS: external agent registered; local app {how} → model round trip → "
              f"{sink.keyed_exports} span exports with the agent's key")
    except BaseException:
        print(f"FAIL: {phase}; reports: {reports}", file=sys.stderr)
        for log in ("install.log", "application.log"):
            path = reports / log
            if path.exists():
                print(f"--- {log} (last 60 lines) ---\n" + "\n".join(path.read_text().splitlines()[-60:]), file=sys.stderr)
        raise
    finally:
        if registered:
            client.teardown_agent(deployed)


def parse_args(description):
    parser = argparse.ArgumentParser(description=description)
    parser.add_argument("--python", default=sys.executable)
    parser.add_argument("--reports", type=Path, default=Path(tempfile.mkdtemp(prefix="external-smoke-")))
    for name, env, default in [("api", "AMP_API_BASE_URL", "http://localhost:9000"),
                               ("token-url", "IDP_TOKEN_URL", "http://thunder.amp.localhost:8080/oauth2/token"),
                               ("client-id", "IDP_CLIENT_ID", "amp-api-client"),
                               ("org", "DEFAULT_ORG", "default"), ("environment", "DEFAULT_ENV", "default")]:
        parser.add_argument("--" + name, default=os.getenv(env, default))
    args = parser.parse_args()
    args.client_secret = os.environ.get("IDP_CLIENT_SECRET", "")
    if not args.client_secret:
        parser.error("Set IDP_CLIENT_SECRET to the Agent Manager API client secret")
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
    return args

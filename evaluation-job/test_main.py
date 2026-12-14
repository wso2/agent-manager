# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs LLC licenses this file to you under the Apache License,
# Version 2.0 (the "License"); you may not use this file except
# in compliance with the License.
# You may obtain a copy of the License at
#
# http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.


"""Tests for the runner's HTTP front."""

import http.client
import json
import logging
import threading

import pytest

import main
import settings
from sandbox_checks import small_trace

SPEED = {"name": "Speed", "identifier": "latency_performance", "builtin": True, "config": {"max_latency_ms": 30000}}
LOGGER = logging.getLogger(settings.LOGGER_NAME)


def runner(env=None, off="off in unit tests") -> main.Runner:
    r = main.Runner(settings.load(env or {}), LOGGER)
    r.custom_code_off = off
    return r


@pytest.fixture
def serve():
    servers = []

    def start(r: main.Runner):
        handler = type("TestHandler", (main.Handler,), {"runner": r})
        server = main.Server(("127.0.0.1", 0), handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        servers.append(server)
        return server.server_address[1]

    yield start
    for server in servers:
        server.shutdown()
        server.server_close()


def call(port, method, path, body=None, headers=None):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=60)
    conn.request(method, path, body=body, headers=headers or {})
    res = conn.getresponse()
    return res.status, json.loads(res.read() or b"{}")


def test_health_says_whether_custom_code_runs_and_why_not(serve):
    assert call(serve(runner(off="")), "GET", "/healthz") == (200, {"status": "ok", "customCode": "on"})
    off = call(serve(runner(off="the sandbox user can't be used")), "GET", "/healthz")[1]
    assert off == {"status": "ok", "customCode": "off", "reason": "the sandbox user can't be used"}


def test_a_batch_is_scored_by_the_scorer_process(serve):
    request = json.dumps({"evaluators": [SPEED], "traces": [small_trace("t1")]})
    status, out = call(serve(runner()), "POST", "/v1/score", request)
    assert status == 200 and out["scores"][0]["score"] == 1.0 and out["errors"] == []


def test_the_scorer_gets_only_the_runner_settings_from_the_environment(tmp_path, monkeypatch):
    fake = tmp_path / "env.py"
    fake.write_text(
        "import json, os, sys\nsys.stdin.read()\nprint(json.dumps({'status': 200, 'body': dict(os.environ)}))\n"
    )
    monkeypatch.setattr(main, "SCORER", str(fake))
    monkeypatch.setenv("OPENAI_API_KEY", "sk-from-the-container")
    monkeypatch.setenv("ANTHROPIC_API_KEY", "sk-ant-from-the-container")
    monkeypatch.setenv("EVALUATION_RUNNER_MAX_TRACES", "7")
    status, env = runner().score(b"{}")
    assert status == 200 and env["EVALUATION_RUNNER_MAX_TRACES"] == "7" and "PATH" in env
    assert not [name for name in env if "KEY" in name]


def test_a_bad_batch_is_400(serve):
    assert call(serve(runner()), "POST", "/v1/score", "{}")[0] == 400


def test_a_second_request_while_one_runs_gets_busy(serve, monkeypatch):
    r = runner()
    started, release = threading.Event(), threading.Event()

    def slow(body):
        started.set()
        release.wait(10)
        return 200, {"scores": [], "errors": []}

    monkeypatch.setattr(r, "score", slow)
    port = serve(r)
    first = {}
    thread = threading.Thread(target=lambda: first.update(answer=call(port, "POST", "/v1/score", "{}")))
    thread.start()
    assert started.wait(10)
    assert call(port, "POST", "/v1/score", "{}") == (503, {"error": "busy"})
    assert call(port, "GET", "/healthz")[0] == 200
    release.set()
    thread.join()
    assert first["answer"] == (200, {"scores": [], "errors": []})


def test_body_limits(serve):
    port = serve(runner({"EVALUATION_RUNNER_MAX_BODY_MB": "1"}))
    assert call(port, "POST", "/v1/nope", "{}")[0] == 404
    for length, status in ((None, 411), (str((1 << 20) + 1), 413)):
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=10)
        conn.putrequest("POST", "/v1/score")
        if length:
            conn.putheader("Content-Length", length)
        conn.endheaders()
        assert conn.getresponse().status == status


def test_a_batch_past_its_time_is_killed(tmp_path, monkeypatch):
    slow = tmp_path / "slow.py"
    slow.write_text("import time\ntime.sleep(60)\n")
    monkeypatch.setattr(main, "SCORER", str(slow))
    r = runner({"EVALUATION_RUNNER_BATCH_SECONDS": "1"})
    assert r.score(b"{}") == (504, {"error": "the batch took longer than 1 s"})


def test_a_sandbox_that_cannot_be_cleaned_stops_the_runner(tmp_path, monkeypatch):
    fake = tmp_path / "fake.py"
    fake.write_text('import sys\nsys.stdin.read()\nprint(\'{"status": 200, "body": {"scores": []}}\')\n')
    monkeypatch.setattr(main, "SCORER", str(fake))
    r = runner(off="")
    monkeypatch.setattr(r.sandbox, "clean", lambda: "1 sandbox processes are still running")
    handler = type("TestHandler", (main.Handler,), {"runner": r})
    server = main.Server(("127.0.0.1", 0), handler)
    serving = threading.Thread(target=server.serve_forever, daemon=True)
    serving.start()
    port = server.server_address[1]
    assert call(port, "POST", "/v1/score", "{}") == (200, {"scores": []})
    serving.join(10)
    server.server_close()
    assert not serving.is_alive()
    assert r.health() == (503, {"status": "broken", "reason": "1 sandbox processes are still running"})


@pytest.mark.parametrize(
    "env, check, reason",
    [
        ({"EVALUATION_RUNNER_CUSTOM_CODE": "off"}, "", "turned off by EVALUATION_RUNNER_CUSTOM_CODE"),
        ({}, "the lock-down could not be applied", "the lock-down could not be applied"),
        ({}, "", ""),
    ],
)
def test_start_up_turns_custom_code_off_when_the_sandbox_cannot_be_locked_down(env, check, reason, monkeypatch):
    r = runner(env, off="")
    monkeypatch.setattr(r.sandbox, "check", lambda: check)
    monkeypatch.setattr(settings, "hide_memory", lambda: True)
    r.start_up()
    assert r.custom_code_off.startswith(reason) and bool(r.custom_code_off) == bool(reason)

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


"""Tests for the runner's work loop, against a fake server."""

import http.client
import io
import json
import logging
import os
import secrets
import signal
import socket
import subprocess
import sys
import threading
import time
from pathlib import Path

import pytest

import main
import scorer
import settings
from sandbox_checks import FakeController, FakeLLM, custom_judge, small_trace

TOKEN = "rt-" + secrets.token_hex(16)
KEY = "judge-" + secrets.token_hex(12)
OFF = "off in unit tests"
SPEED = {"name": "Speed", "identifier": "latency_performance", "builtin": True, "config": {"max_latency_ms": 30000}}
BATCH = {"evaluators": [SPEED], "traces": [small_trace("t1")]}
LOGGER = logging.getLogger(settings.LOGGER_NAME)
# The loop's waits, cut to fractions of a second.
FAST = main.Pace(
    connect=2,
    request=10,
    call=2,
    renew=0.2,
    renew_retry=0.05,
    no_work=(0.05, 0.2),
    away=(0.05, 0.2),
    refused=0.15,
)


@pytest.fixture(autouse=True)
def logs(capfd):
    """The runner's log lines of a test. After each test, neither the runner token nor the judge key is in them."""
    stream = io.StringIO()
    root = logging.getLogger()
    handlers, level = root.handlers[:], root.level
    settings.configure_logging(stream)
    yield lambda: [json.loads(line) for line in stream.getvalue().splitlines()]
    root.handlers[:] = handlers
    root.setLevel(level)
    text = stream.getvalue() + "".join(capfd.readouterr())
    assert TOKEN not in text and KEY not in text


@pytest.fixture(autouse=True)
def interpreter_libraries(monkeypatch):
    """Lets the scorer start under a Python that finds its own library through LD_LIBRARY_PATH."""
    path = os.environ.get("LD_LIBRARY_PATH")
    if path:
        strict = main.scorer_env
        monkeypatch.setattr(main, "scorer_env", lambda: {**strict(), "LD_LIBRARY_PATH": path})


@pytest.fixture
def controller():
    fake = FakeController(TOKEN, hold=5)
    yield fake
    fake.close()


@pytest.fixture
def start():
    """Starts a work loop against a server address; every loop is stopped after the test."""
    loops = []

    def run(url, env=None, off=OFF, pace=FAST):
        r = main.Runner(settings.load({"EVALUATION_RUNNER_STOP_SECONDS": "1", **(env or {})}), LOGGER)
        r.custom_code_off = off
        conn = settings.Connection(url=url, token=TOKEN, runner_id="runner-1")
        loop = main.Loop(r, main.Jobs(conn, pace), conn.runner_id, pace)
        thread = threading.Thread(target=loop.run, daemon=True)
        thread.start()
        loops.append((loop, thread))
        return loop, thread

    yield run
    for loop, thread in loops:
        loop.stop()
        thread.join(10)


@pytest.fixture
def fake_scorer(tmp_path, monkeypatch):
    """Replaces the scorer with one that writes its process ID, waits, then gives an empty answer."""

    def install(seconds: float) -> Path:
        pid = tmp_path / "scorer.pid"
        script = tmp_path / "scorer.py"
        script.write_text(
            "import os, sys, time\n"
            "sys.stdin.read()\n"
            f"open({str(pid)!r}, 'w').write(str(os.getpid()))\n"
            f"time.sleep({seconds})\n"
            'print(\'{"status": 200, "body": {"scores": [], "errors": []}}\')\n'
        )
        monkeypatch.setattr(main, "SCORER", str(script))
        return pid

    return install


def messages(lines) -> list:
    return [line["msg"] for line in lines]


def gaps(calls) -> list:
    return [later[3] - earlier[3] for earlier, later in zip(calls, calls[1:])]


def gone(pid_file: Path) -> bool:
    """Whether the scorer that wrote the file has ended."""
    try:
        os.kill(int(pid_file.read_text()), 0)
    except (ProcessLookupError, PermissionError):
        return True
    return False


def running(pid_file: Path, seconds: float = 1.5) -> None:
    """Waits, for less than a renewal call's time, until the scorer has written its process ID."""
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline and not (pid_file.exists() and pid_file.read_text()):
        time.sleep(0.01)


def wait_for(ready, seconds: float = 20) -> None:
    deadline = time.monotonic() + seconds
    while not ready():
        assert time.monotonic() < deadline
        time.sleep(0.02)


def scored(batch) -> tuple:
    """The status and body the scorer gives for a batch when it is called here, without the loop."""
    options = {"customCodeOff": OFF, "seconds": settings.load({}).batch_seconds}
    status, body, _ = scorer.answer(options, json.dumps(batch).encode(), settings.load({}))
    return status, json.loads(json.dumps(body))


def test_a_job_is_scored_and_its_answer_is_what_the_scorer_gives(controller, start):
    llm = FakeLLM(score=0.75)
    try:
        batch = {
            "evaluators": [SPEED, custom_judge("Polite", "Rate: {trace.output}")],
            "judge": {"baseUrl": llm.url, "model": "gpt-4o-mini", "apiKey": KEY},
            "traces": [small_trace("t1"), small_trace("t2")],
        }
        start(controller.url)
        result = controller.result(controller.add(batch), 60)
        status, expected = scored(batch)
    finally:
        llm.close()
    assert status == 200 and result == {"answer": expected}
    assert [e["score"] for e in expected["scores"]] == [1.0, 1.0, 0.75, 0.75] and expected["errors"] == []
    asked = controller.of("asked")[0][2]
    assert asked == {"runner_id": "runner-1", "python": "3.13", "custom_code": False}
    assert not controller.of("refused")


def test_a_batch_the_scorer_refuses_is_sent_as_its_error(controller, start):
    start(controller.url)
    result = controller.result(controller.add({"traces": [small_trace("t1")]}), 60)
    status, expected = scored({"traces": [small_trace("t1")]})
    assert status == 400 and result == {"error": expected["error"]} and "evaluators" in result["error"]


def test_a_long_batch_is_renewed_at_the_renewal_pace(controller, start, fake_scorer):
    fake_scorer(1.0)
    start(controller.url)
    job = controller.add(BATCH)
    assert controller.result(job, 30) == {"answer": {"scores": [], "errors": []}}
    renewals = [call for call in controller.of("renew") if call[1] == job]
    assert len(renewals) >= 3 and all(0.19 <= gap < 2 for gap in gaps(renewals))
    time.sleep(0.5)
    assert len(controller.of("renew")) == len(renewals) and not controller.of("refused")


def test_renewals_are_30_seconds_apart_or_half_a_shorter_lease():
    assert main.Pace().renew == 30
    assert main.renew_every(main.Pace(), 60) == 30
    assert main.renew_every(main.Pace(), 600) == 30
    assert main.renew_every(main.Pace(), 20) == 10


@pytest.mark.parametrize("body", [{}, b"x" * (main.SMALL_ANSWER + 1)])
def test_409_on_a_renewal_stops_the_batch_and_no_result_is_sent(controller, start, fake_scorer, logs, body):
    pid = fake_scorer(60)
    controller.renew_status["job-taken"] = 409
    controller.renew_body = body
    controller.on_renew = lambda job_id: running(pid)
    started = time.monotonic()
    start(controller.url)
    controller.add(BATCH, job_id="job-taken")
    assert controller.wait(lambda: len(controller.of("asked")) >= 2, 20)
    assert time.monotonic() - started < 15 and gone(pid)
    assert len(controller.of("renew")) == 1 and not controller.of("result")
    given_up = [line for line in logs() if line["msg"] == "gave up a job"]
    assert [(line["job"], line["reason"]) for line in given_up] == [
        ("job-taken", "the server gave the job to another runner")
    ]


def test_a_job_that_cannot_be_renewed_is_given_up_when_its_lease_runs_out(controller, start, fake_scorer, logs):
    pid = fake_scorer(60)
    controller.renew_status["job-lapsed"] = 500
    start(controller.url)
    controller.add(BATCH, lease_seconds=0.6, job_id="job-lapsed")
    assert controller.wait(lambda: len(controller.of("asked")) >= 2, 20)
    assert gone(pid) and len(controller.of("renew")) >= 2 and not controller.of("result")
    lines = logs()
    assert messages(lines).count("a renewal failed") == 1
    reasons = [line["reason"] for line in lines if line["msg"] == "gave up a job"]
    assert reasons == ["the job could not be renewed before its lease ran out"]


def test_no_work_is_asked_for_again_after_a_wait_that_grows_to_a_limit(start):
    idle = FakeController(TOKEN, hold=0)
    try:
        start(idle.url)
        assert idle.wait(lambda: len(idle.of("asked")) >= 7, 20)
        waits = gaps(idle.of("asked"))
        assert waits[0] >= 0.05 and waits[1] >= 0.1 and all(0.2 <= wait < 2 for wait in waits[2:6])
        assert idle.result(idle.add(BATCH), 60) == {"answer": scored(BATCH)[1]}
    finally:
        idle.close()


def test_the_calls_go_under_the_server_address_with_its_path():
    conn = settings.Connection(url="http://controller.example.com:8443/observability", token=TOKEN, runner_id="r")
    jobs = main.Jobs(conn, FAST)
    assert (jobs.host, jobs.port, jobs.base) == ("controller.example.com", 8443, "/observability/runner/v1/jobs")
    assert jobs.headers["Authorization"] == f"Bearer {TOKEN}"


def test_the_waits_double_up_to_their_limits():
    assert (main.Pace().no_work, main.Pace().away, main.Pace().refused) == ((1, 5), (1, 30), 30)
    wait = main.Wait(1, 30)
    assert [wait.next() for _ in range(7)] == [1, 2, 4, 8, 16, 30, 30]
    wait.reset()
    assert wait.next() == 1


def test_a_server_that_refuses_the_connection_is_asked_again(start, logs):
    gone_away = FakeController(TOKEN)
    port = gone_away.port
    gone_away.close()
    _, thread = start(f"http://127.0.0.1:{port}")
    time.sleep(0.6)
    assert thread.is_alive()
    away = [line for line in logs() if line["msg"] == "the server can't be reached"]
    assert len(away) == 1 and away[0]["level"] == "WARN" and away[0]["error"] == "ConnectionRefusedError"
    back = FakeController(TOKEN, port=port, hold=5)
    try:
        assert back.result(back.add(BATCH), 60) == {"answer": scored(BATCH)[1]}
    finally:
        back.close()
    assert "the server answers again" in messages(logs())


def test_a_wrong_token_logs_one_clear_line_and_keeps_trying_slowly(start, logs):
    other = FakeController(secrets.token_hex(16), hold=0)
    try:
        _, thread = start(other.url)
        assert other.wait(lambda: len(other.of("refused")) >= 4, 20)
        assert thread.is_alive() and not other.of("asked")
        assert all(gap >= FAST.refused for gap in gaps(other.of("refused")))
    finally:
        other.close()
    refused = [line for line in logs() if "token" in line["msg"]]
    assert len(refused) == 1 and refused[0]["level"] == "ERROR"
    assert refused[0]["msg"] == "the server refused the runner token; check EVALUATION_RUNNER_TOKEN"


def test_answers_that_hold_no_job_are_logged_once_and_the_runner_asks_again(controller, start, logs):
    job = {"lease_seconds": 60, "batch": BATCH}
    controller.raw = [
        (200, b"not json"),
        (200, b'["job"]'),
        (200, b"[" * 100_000),
        (200, json.dumps({**job, "job_id": "../../admin"}).encode()),
        (200, json.dumps({**job, "job_id": "j1", "lease_seconds": 0}).encode()),
        (200, json.dumps({**job, "job_id": "j1", "lease_seconds": "60"}).encode()),
        (200, json.dumps({"batch": BATCH}).encode()),
        (500, b"oops"),
        (302, b""),
    ]
    _, thread = start(controller.url)
    assert controller.result(controller.add(BATCH), 60) == {"answer": scored(BATCH)[1]}
    kinds = [call[0] for call in controller.calls]
    assert thread.is_alive() and kinds[:11] == ["asked"] * 10 + ["job"] and len(controller.of("result")) == 1
    said = messages(logs())
    assert said.count("the server's answer to a job request was not a job") == 1
    assert said.count("the server answered a job request with an unexpected status") == 1


@pytest.mark.parametrize("send_length", [True, False])
def test_an_answer_larger_than_a_batch_can_be_is_not_kept(controller, start, logs, send_length):
    controller.send_length = send_length
    controller.raw = [(200, b" " * ((1 << 20) + main.SMALL_ANSWER + 1))]
    start(controller.url, {"EVALUATION_RUNNER_MAX_BODY_MB": "1"})
    assert controller.wait(lambda: len(controller.of("asked")) >= 2, 20)
    assert "the server's answer to a job request was larger than a batch can be" in messages(logs())
    controller.send_length = True
    assert controller.result(controller.add(BATCH), 60) == {"answer": scored(BATCH)[1]}


def test_a_batch_that_fills_the_size_limit_is_scored(controller, start, fake_scorer):
    fake_scorer(0)
    room = (1 << 20) - len(json.dumps({**BATCH, "pad": ""}).encode())
    batch = {**BATCH, "pad": "x" * room}
    assert len(json.dumps(batch).encode()) == 1 << 20
    start(controller.url, {"EVALUATION_RUNNER_MAX_BODY_MB": "1"})
    assert controller.result(controller.add(batch), 30) == {"answer": {"scores": [], "errors": []}}


def test_a_job_handed_out_twice_is_scored_twice(controller, start, fake_scorer):
    fake_scorer(0)
    start(controller.url)
    controller.add(BATCH, job_id="job-again")
    controller.add(BATCH, job_id="job-again")
    assert controller.wait(lambda: len(controller.of("result")) == 2, 30)
    assert [call[1:3] for call in controller.of("result")] == [
        ("job-again", {"answer": {"scores": [], "errors": []}})
    ] * 2


def test_a_result_the_server_fails_to_take_is_sent_until_it_is_taken(controller, start, fake_scorer):
    fake_scorer(0)
    controller.result_status = [500, 503, 429, 408, 500, 502, 500]
    start(controller.url)
    job = controller.add(BATCH)
    assert controller.result(job, 30) == {"answer": {"scores": [], "errors": []}}
    assert len(controller.of("result")) == 8


def test_a_result_is_no_longer_sent_once_the_lease_ran_out(controller, start, fake_scorer, logs):
    fake_scorer(0)
    controller.renew_status["job-lapsed"] = 500
    controller.result_status = [500] * 1000
    start(controller.url)
    controller.add(BATCH, lease_seconds=0.6, job_id="job-lapsed")
    assert controller.wait(lambda: len(controller.of("asked")) >= 2, 20)
    tries = len(controller.of("result"))
    time.sleep(0.5)
    assert 2 <= tries == len(controller.of("result")) and not controller.results
    reasons = [line["reason"] for line in logs() if line["msg"] == "gave up a job"]
    assert reasons == ["the job could not be renewed before its lease ran out"]


@pytest.mark.parametrize(
    "status, reason",
    [
        (409, "the server gave the job to another runner"),
        (400, "the server refused the result with status 400"),
    ],
)
def test_a_result_the_server_refuses_is_dropped_and_the_runner_asks_again(
    controller, start, fake_scorer, logs, status, reason
):
    fake_scorer(0)
    controller.result_status = [status]
    start(controller.url)
    controller.add(BATCH, job_id="job-refused")
    assert controller.wait(lambda: len(controller.of("asked")) >= 2, 20)
    assert len(controller.of("result")) == 1 and not controller.results
    given_up = [line for line in logs() if line["msg"] == "gave up a job"]
    assert [(line["job"], line["reason"]) for line in given_up] == [("job-refused", reason)]


def test_a_renewal_refused_after_the_result_was_taken_is_not_a_job_given_up(controller, start, fake_scorer, logs):
    fake_scorer(0)

    def give_it_to_another_runner(job_id):
        """Holds the answer to the result until one more renewal has met a 409."""
        seen = len(controller.of("renew"))
        controller.renew_status[job_id] = 409
        controller.wait(lambda: len(controller.of("renew")) > seen, 5)
        time.sleep(0.2)

    controller.after_result = give_it_to_another_runner
    start(controller.url)
    job = controller.add(BATCH)
    assert controller.wait(lambda: len(controller.of("asked")) >= 2, 20)
    said = messages(logs())
    assert controller.results[job] == {"answer": {"scores": [], "errors": []}} and controller.of("renew")
    assert "sent a result" in said and "gave up a job" not in said


def test_a_renewal_answered_with_another_2xx_keeps_the_job(controller, start, fake_scorer, logs):
    fake_scorer(1.5)
    controller.renew_status["job-kept"] = 204
    start(controller.url)
    controller.add(BATCH, lease_seconds=0.6, job_id="job-kept")
    assert controller.result("job-kept", 30) == {"answer": {"scores": [], "errors": []}}
    said = messages(logs())
    assert "a renewal failed" not in said and "gave up a job" not in said


def test_a_batch_past_its_time_is_killed_and_sent_as_an_error(controller, start, fake_scorer):
    pid = fake_scorer(60)
    start(controller.url, {"EVALUATION_RUNNER_BATCH_SECONDS": "1"})
    assert controller.result(controller.add(BATCH), 30) == {"error": "the batch took longer than 1 s"}
    assert gone(pid)


def test_stop_ends_a_waiting_job_request_at_once(start):
    holding = FakeController(TOKEN, hold=30)
    try:
        loop, thread = start(holding.url)
        assert holding.wait(lambda: len(holding.of("asked")) == 1, 20)
        started = time.monotonic()
        loop.stop()
        thread.join(10)
        assert not thread.is_alive() and time.monotonic() - started < 3
        assert len(holding.of("asked")) == 1 and not loop.failed
    finally:
        holding.close()


def test_stop_lets_a_batch_finish_within_the_stop_time(controller, start, fake_scorer):
    pid = fake_scorer(0.7)
    loop, thread = start(controller.url, {"EVALUATION_RUNNER_STOP_SECONDS": "20"})
    job = controller.add(BATCH)
    wait_for(pid.exists)
    loop.stop()
    thread.join(15)
    assert not thread.is_alive() and controller.results[job] == {"answer": {"scores": [], "errors": []}}
    assert len(controller.of("asked")) == 1


def test_stop_gives_up_a_batch_that_runs_past_the_stop_time(controller, start, fake_scorer, logs):
    pid = fake_scorer(60)
    loop, thread = start(controller.url, {"EVALUATION_RUNNER_STOP_SECONDS": "1"})
    controller.add(BATCH)
    wait_for(pid.exists)
    started = time.monotonic()
    loop.stop()
    thread.join(15)
    assert not thread.is_alive() and 0.9 <= time.monotonic() - started < 8
    assert gone(pid) and not controller.of("result") and not loop.failed
    assert [line["reason"] for line in logs() if line["msg"] == "gave up a job"] == ["the runner is stopping"]


def test_the_runner_process_asks_for_work_answers_healthz_and_exits_cleanly_on_sigterm(tmp_path):
    holding = FakeController(TOKEN, hold=30)
    with socket.socket() as free:
        free.bind(("127.0.0.1", 0))
        port = free.getsockname()[1]
    env = {
        **os.environ,
        "EVALUATION_CONTROLLER_URL": holding.url,
        "EVALUATION_RUNNER_TOKEN": TOKEN,
        "EVALUATION_RUNNER_ID": "runner-9",
        "EVALUATION_RUNNER_PORT": str(port),
        "EVALUATION_RUNNER_CUSTOM_CODE": "off",
    }
    errors = tmp_path / "stderr"
    with errors.open("wb") as stderr:
        runner = subprocess.Popen([sys.executable, main.__file__], env=env, stderr=stderr)
        try:
            assert holding.wait(lambda: len(holding.of("asked")) == 1, 60)
            conn = http.client.HTTPConnection("127.0.0.1", port, timeout=10)
            conn.request("GET", "/healthz")
            health = conn.getresponse()
            assert health.status == 200 and json.loads(health.read())["customCode"] == "off"
            runner.send_signal(signal.SIGTERM)
            assert runner.wait(20) == 0
        finally:
            runner.kill()
            holding.close()
    assert holding.of("asked")[0][2]["runner_id"] == "runner-9"
    printed = errors.read_text()
    assert messages(json.loads(line) for line in printed.splitlines())[-2:] == ["stopping", "stopped"]
    assert TOKEN not in printed


def test_the_runner_starts_with_its_token_in_a_file_and_stops_with_both_forms_or_a_blank_file(tmp_path):
    holding = FakeController(TOKEN, hold=30)
    with socket.socket() as free:
        free.bind(("127.0.0.1", 0))
        port = free.getsockname()[1]
    token_file, blank = tmp_path / "runner-token", tmp_path / "blank"
    token_file.write_text(TOKEN + "\n")
    blank.write_text("\n")
    for path in (token_file, blank):
        path.chmod(0o600)
    env = {k: v for k, v in os.environ.items() if not k.startswith("EVALUATION_")}
    env["EVALUATION_CONTROLLER_URL"] = holding.url
    env["EVALUATION_RUNNER_PORT"] = str(port)
    for extra, error in (
        ({"EVALUATION_RUNNER_TOKEN_FILE": str(blank)}, "the file EVALUATION_RUNNER_TOKEN_FILE names is blank"),
        (
            {"EVALUATION_RUNNER_TOKEN_FILE": str(token_file), "EVALUATION_RUNNER_TOKEN": TOKEN},
            "set EVALUATION_RUNNER_TOKEN or EVALUATION_RUNNER_TOKEN_FILE, not both",
        ),
    ):
        done = subprocess.run([sys.executable, main.__file__], env={**env, **extra}, capture_output=True, timeout=60)
        lines = done.stderr.decode().splitlines()
        assert done.returncode == 1 and len(lines) == 1, done.stderr
        line = json.loads(lines[0])
        assert line["msg"] == "bad setting" and line["error"] == error and TOKEN not in lines[0]
    errors = tmp_path / "stderr"
    with errors.open("wb") as stderr:
        started = {**env, "EVALUATION_RUNNER_TOKEN_FILE": str(token_file)}
        runner = subprocess.Popen([sys.executable, main.__file__], env=started, stderr=stderr)
        try:
            # The fake server answers only a call that carries the token.
            assert holding.wait(lambda: len(holding.of("asked")) == 1, 60)
            runner.send_signal(signal.SIGTERM)
            assert runner.wait(20) == 0
        finally:
            runner.kill()
            holding.close()
    assert TOKEN not in errors.read_text()


def test_a_missing_token_stops_the_runner_at_start(tmp_path):
    env = {k: v for k, v in os.environ.items() if k != "EVALUATION_RUNNER_TOKEN"}
    env["EVALUATION_CONTROLLER_URL"] = "http://127.0.0.1:9"
    done = subprocess.run([sys.executable, main.__file__], env=env, capture_output=True, timeout=60)
    line = json.loads(done.stderr)
    assert (
        done.returncode == 1 and line["msg"] == "bad setting" and "EVALUATION_RUNNER_TOKEN must be set" in line["error"]
    )


@pytest.fixture
def serve():
    servers = []

    def run(r: main.Runner):
        handler = type("TestHandler", (main.Handler,), {"runner": r})
        server = main.HealthServer(("127.0.0.1", 0), handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        servers.append(server)
        return server.server_address[1]

    yield run
    for server in servers:
        server.shutdown()
        server.server_close()


def runner(env=None, off=OFF) -> main.Runner:
    r = main.Runner(settings.load(env or {}), LOGGER)
    r.custom_code_off = off
    return r


def call(port, method, path):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=60)
    conn.request(method, path)
    res = conn.getresponse()
    return res.status, json.loads(res.read() or b"{}")


def test_health_says_whether_custom_code_runs_and_why_not(serve):
    assert call(serve(runner(off="")), "GET", "/healthz") == (200, {"status": "ok", "customCode": "on"})
    off = call(serve(runner(off="the sandbox user can't be used")), "GET", "/healthz")[1]
    assert off == {"status": "ok", "customCode": "off", "reason": "the sandbox user can't be used"}
    assert call(serve(runner()), "GET", "/jobs")[0] == 404


def test_health_is_503_when_the_work_loop_shows_no_sign_of_life(controller, start):
    r = runner()
    r.beat_at -= main.STALE_SECONDS + 1
    assert r.health() == (503, {"status": "stalled", "reason": "the work loop shows no sign of life"})
    loop, _ = start(controller.url)
    loop.runner.beat_at -= main.STALE_SECONDS + 1
    controller.result(controller.add(BATCH), 60)
    assert loop.runner.health()[0] == 200


def test_the_scorer_gets_only_the_runner_settings_from_the_environment(tmp_path, monkeypatch):
    fake = tmp_path / "env.py"
    fake.write_text(
        "import json, os, sys\nsys.stdin.read()\nprint(json.dumps({'status': 200, 'body': dict(os.environ)}))\n"
    )
    monkeypatch.setattr(main, "SCORER", str(fake))
    monkeypatch.setenv("OPENAI_API_KEY", KEY)
    monkeypatch.setenv("ANTHROPIC_API_KEY", KEY)
    monkeypatch.setenv("EVALUATION_RUNNER_TOKEN", TOKEN)
    monkeypatch.setenv("EVALUATION_RUNNER_TOKEN_FILE", str(tmp_path / "runner-token"))
    monkeypatch.setenv("EVALUATION_RUNNER_MAX_TRACES", "7")
    # The judge is called from the scorer, so a proxy set for the runner is not used for judge calls.
    for name in ("HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY"):
        monkeypatch.setenv(name, "http://proxy.invalid:3128")
    status, env = runner().score(b"{}", threading.Event())
    assert status == 200 and env["EVALUATION_RUNNER_MAX_TRACES"] == "7" and "PATH" in env
    assert not [name for name in env if "KEY" in name or "TOKEN" in name or "PROXY" in name.upper()]


def test_a_batch_given_up_before_it_starts_is_not_scored(fake_scorer):
    pid = fake_scorer(0)
    r, lost = runner(), threading.Event()
    r.give_up(lost)
    assert r.score(b"{}", lost)[0] == 500 and not pid.exists()


def test_a_sandbox_that_cannot_be_cleaned_stops_the_runner_after_its_result_is_sent(controller, start, fake_scorer):
    fake_scorer(0)
    loop, thread = start(controller.url, off="")
    loop.runner.sandbox.clean = lambda: "1 sandbox processes are still running"
    assert controller.result(controller.add(BATCH), 30) == {"answer": {"scores": [], "errors": []}}
    thread.join(10)
    assert not thread.is_alive() and len(controller.of("asked")) == 1
    assert loop.runner.health() == (503, {"status": "broken", "reason": "1 sandbox processes are still running"})


def test_a_sandbox_that_cannot_be_cleaned_stops_the_runner_when_its_result_is_never_taken(
    controller, start, fake_scorer, logs
):
    fake_scorer(0)
    controller.result_status = [503] * 1000
    loop, thread = start(controller.url, off="")
    loop.runner.sandbox.clean = lambda: "1 sandbox processes are still running"
    controller.add(BATCH)
    thread.join(10)
    assert not thread.is_alive() and controller.of("result") and not controller.results
    assert loop.runner.health()[0] == 503
    reasons = [line["reason"] for line in logs() if line["msg"] == "gave up a job"]
    assert reasons == ["the runner is stopping"]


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

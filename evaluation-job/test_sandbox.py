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


"""Tests for the sandbox's protocol, run without a user switch; test_sandbox_image.py checks the lock-down itself."""

import io
import signal
import subprocess
import sys
import time

import pytest

import sandbox
import sandbox_child
from sandbox import Outcome, Sandbox, exchange, read_results
from settings import Limits

OK = b'{"score": 0.5, "explanation": "fine"}\n'


def start(code: str) -> subprocess.Popen:
    return subprocess.Popen(
        [sys.executable, "-c", code], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE
    )


class LocalSandbox(Sandbox):
    """Starts the child as this user, with the given code in place of the real child."""

    def __init__(self, code: str = sandbox.CHILD_CODE):
        super().__init__(Limits(wall_seconds=5))
        self.code = code

    def _start(self, args, code=sandbox.CHILD_CODE, cwd=""):
        return start(self.code)

    def clean(self) -> str:
        return ""


def test_one_result_for_each_item():
    out = OK + b'{"skipReason": "no output"}\n{"error": "ValueError: bad"}\n'
    assert read_results(out, 3) == Outcome(
        results=[{"score": 0.5, "explanation": "fine"}, {"skipReason": "no output"}, {"error": "ValueError: bad"}]
    )


@pytest.mark.parametrize(
    "out, error",
    [
        (OK * 3, "gave 3 results for 2 items"),
        (OK, "gave 1 results for 2 items"),
        (OK + OK.rstrip(b"\n"), "cut off"),
        (OK + b"not json\n", "could not be read"),
        (OK + b'{"score": 0.5, "explanation": "x", "traceId": "t9"}\n', "could not be read"),
        (OK + b'{"evaluator": "Other", "score": 0.1}\n', "could not be read"),
        (OK + b'{"score": true, "explanation": "x"}\n', "could not be read"),
        (OK + b"[" * 100000 + b"\n", "could not be read"),
        (OK + b'{"score": 0.5, "explanation": "' + b"x" * 300_000 + b'"}\n', "too long"),
    ],
)
def test_a_wrong_answer_is_refused_whole(out, error):
    outcome = read_results(out, 2)
    assert outcome.results is None and error in outcome.error


@pytest.mark.parametrize("score", [b"7.5", b"-0.1", b"NaN", b"Infinity", b"1e999", b"1" + b"0" * 400])
def test_a_score_outside_0_to_1_is_an_error_for_that_item(score):
    outcome = read_results(b'{"score": ' + score + b', "explanation": "x"}\n', 1)
    assert outcome.results == [{"error": "the score is not a number from 0 to 1"}]


def test_text_is_cut():
    long = "x" * 20_000
    outcome = read_results(('{"skipReason": "' + long + '"}\n').encode(), 1)
    assert outcome.results and len(outcome.results[0]["skipReason"]) == sandbox.TEXT_LIMIT


def test_exchange_feeds_stdin_and_reads_stdout():
    child = start("import sys; data = sys.stdin.buffer.read(); print(len(data))")
    out, _, why = exchange(child, b"x" * 300_000, 100, 100, 10)
    assert (out, why) == (b"300000\n", "")


@pytest.mark.parametrize(
    "code, why",
    [
        ("import sys; sys.stderr.write('x' * 3_000_000)", "printed more than"),
        ("import sys; sys.stdout.write('x' * 3_000_000)", "answer was too long"),
        ("import time; time.sleep(30)", "ran longer than 1 s"),
        ("import os, time; os.close(1); os.close(2); time.sleep(30)", "ran longer than 1 s"),
    ],
)
def test_exchange_stops_at_its_limits(code, why):
    child = start(code)
    _, _, stopped = exchange(child, b"", 1 << 20, 1 << 20, 1)
    child.kill()
    child.wait()
    assert why in stopped


def test_exchange_does_not_wait_for_a_process_left_behind():
    child = start("import os, sys, time\nif os.fork() == 0:\n    time.sleep(30)\nprint('done')")
    started = time.monotonic()
    out, _, why = exchange(child, b"", 100, 100, 20)
    assert (out, why) == (b"done\n", "") and time.monotonic() - started < 5


def test_no_process_left_at_the_last_look_is_not_an_error(monkeypatch):
    monkeypatch.setattr(sandbox, "STOP_SECONDS", 0)
    box = Sandbox(Limits())
    monkeypatch.setattr(box, "processes", lambda: [])
    assert box.stop_processes() == ""
    monkeypatch.setattr(box, "processes", lambda: [7, 8])
    assert box.stop_processes() == "2 sandbox processes are still running"


def test_a_lock_down_that_fails_runs_no_code():
    outcome = LocalSandbox().run("x", "raise SystemExit('ran')", {}, "trace", [1])
    assert outcome.results is None and "lock-down could not be applied" in outcome.error


@pytest.mark.parametrize(
    "code, error",
    [
        (
            'import os; os.write(1, b\'{"setupError": "SyntaxError: bad"}\\n\'); os._exit(3)',
            "could not be loaded: SyntaxError",
        ),
        ("import os; os._exit(9)", "exited with status 9"),
        ("import os, signal; os.kill(os.getpid(), signal.SIGKILL)", "killed"),
        ("import os, signal; os.kill(os.getpid(), signal.SIGXCPU)", "CPU time"),
    ],
)
def test_a_child_that_fails_is_one_error(code, error):
    outcome = LocalSandbox(code).run("x", "", {}, "trace", [1, 2])
    assert outcome.results is None and error in outcome.error


def test_results_are_read_when_the_harness_may_not_kill_the_child(monkeypatch):
    def refused(child):
        raise PermissionError(1, "Operation not permitted")

    monkeypatch.setattr(subprocess.Popen, "kill", refused)
    box = LocalSandbox("import sys; sys.stdout.write('" + OK.decode().strip() + "\\n')")
    assert box.run("x", "", {}, "trace", [1]) == Outcome(results=[{"score": 0.5, "explanation": "fine"}])


@pytest.mark.parametrize(
    "memory, pids, read_only, caps, why",
    [
        ("1073741824", "256", True, sandbox.ALLOWED_CAPS, ""),
        ("1073741824", "256", True, 1 << 5, ""),
        ("max", "256", True, sandbox.ALLOWED_CAPS, "no memory limit"),
        ("", "256", True, sandbox.ALLOWED_CAPS, "no memory limit"),
        ("1073741824", "max", True, sandbox.ALLOWED_CAPS, "no process limit"),
        ("1073741824", "256", False, sandbox.ALLOWED_CAPS, "not read-only"),
        ("1073741824", "256", True, sandbox.ALLOWED_CAPS | 1 << 0, "capabilities beyond"),
        ("1073741824", "256", True, 1 << 21, "capabilities beyond"),
    ],
)
def test_container_settings_that_would_let_the_sandbox_out(memory, pids, read_only, caps, why):
    found = sandbox.container_problem(memory, pids, read_only, caps)
    assert why in found and bool(found) == bool(why)


def test_a_signal_with_no_name_is_reported_by_its_number():
    assert sandbox._stopped(-signal.SIGTERM) == "the code was stopped by signal SIGTERM"
    assert sandbox._stopped(-63) == "the code was stopped by signal 63"


@pytest.mark.parametrize(
    "state, threads, live", [("S (sleeping)", 1, True), ("Z (zombie)", 1, False), ("Z (zombie)", 2, True)]
)
def test_a_zombie_is_gone_unless_some_of_its_threads_still_run(state, threads, live, monkeypatch):
    box = LocalSandbox()
    status = f"Name:\tpython\nState:\t{state}\nUid:\t{box.uid}\t{box.uid}\nThreads:\t{threads}\n"
    monkeypatch.setattr(sandbox, "open", lambda *args, **kwargs: io.StringIO(status), raising=False)
    assert box._owns(4242) == live


def test_the_child_gets_one_numpy_thread_and_none_of_the_runners_environment(monkeypatch):
    seen: dict = {}
    monkeypatch.setattr(sandbox.subprocess, "Popen", lambda *args, **kwargs: seen.update(kwargs))
    Sandbox(Limits())._start(["run"])
    assert seen["env"] == {"OPENBLAS_NUM_THREADS": "1"}


def test_a_failed_cleanup_stops_custom_code():
    box = LocalSandbox("import sys; sys.stdout.write('" + OK.decode().strip() + "\\n')")
    box.clean = lambda: "2 sandbox processes are still running"  # type: ignore[method-assign]
    assert box.run("x", "", {}, "trace", [1]).error == "2 sandbox processes are still running"
    assert box.run("x", "", {}, "trace", [1]).error.startswith("custom code is off")


FUNCTION = """
from amp_evaluation import EvalResult, Param
from amp_evaluation.trace.models import Trace

def short(trace: Trace, limit: int = Param(default=10, description="limit")) -> EvalResult:
    return EvalResult(score=1.0 if len(trace) <= limit else 0.0, explanation=f"limit {limit}")
"""
DECORATED = """
from amp_evaluation import EvalResult, evaluator
from amp_evaluation.trace.models import Trace

@evaluator("short")
def short(trace: Trace) -> float:
    return 0.25
"""
CLASS = """
import amp_evaluation
from amp_evaluation import BaseEvaluator, EvalResult
from amp_evaluation.trace.models import AgentTrace

class Short(BaseEvaluator):
    limit = amp_evaluation.Param(default=10, description="limit")

    def evaluate(self, agent_trace: AgentTrace) -> EvalResult:
        return EvalResult.skip(f"skipped at {self.limit}")
"""


def test_custom_code_from_the_guide_loads():
    function = sandbox_child.load_evaluator("short", FUNCTION, {"limit": 3})
    assert sandbox_child.score(function, "abc") == {"score": 1.0, "explanation": "limit 3"}
    decorated = sandbox_child.load_evaluator("short", DECORATED, {})
    assert sandbox_child.score(decorated, "abc") == {"score": 0.25, "explanation": ""}
    cls = sandbox_child.load_evaluator("short", CLASS, {"limit": 4})
    sandbox_child._check_fit(cls, "agent")
    assert sandbox_child.score(cls, object()) == {"skipReason": "skipped at 4"}


HELPER = """
def helper(text):
    return text.strip()
"""


@pytest.mark.parametrize("extra", ["from os.path import join\nfrom math import sqrt\n", HELPER])
def test_an_imported_function_or_a_helper_is_not_taken_for_the_evaluator(extra):
    cls = sandbox_child.load_evaluator("short", extra + CLASS + extra, {"limit": 4})
    assert sandbox_child.score(cls, object()) == {"skipReason": "skipped at 4"}
    function = sandbox_child.load_evaluator("short", extra + FUNCTION + extra, {"limit": 3})
    assert sandbox_child.score(function, "abc") == {"score": 1.0, "explanation": "limit 3"}


def test_a_function_that_takes_no_trace_says_what_is_missing():
    function = sandbox_child.load_evaluator("short", "def short(trace):\n    return 1.0\n", {})
    with pytest.raises(TypeError, match="must have a type hint"):
        sandbox_child._check_fit(function, "trace")


@pytest.mark.parametrize(
    "source, error",
    [("", "empty source"), ("x = 1", "must define a plain function"), ("def broken(:", "invalid syntax")],
)
def test_bad_custom_code_is_an_error(source, error):
    with pytest.raises((ValueError, SyntaxError), match=error):
        sandbox_child.load_evaluator("bad", source, {})


def test_code_that_does_not_fit_the_evaluator_is_an_error():
    with pytest.raises(ValueError, match="trace level"):
        sandbox_child._check_fit(sandbox_child.load_evaluator("short", FUNCTION, {}), "llm")
    two = FUNCTION.replace("trace: Trace,", "trace: Trace, task,")
    with pytest.raises(ValueError, match="needs a task"):
        sandbox_child._check_fit(sandbox_child.load_evaluator("short", two, {}), "trace")


def test_whatever_the_code_raises_is_an_error_for_that_item():
    raises = sandbox_child.load_evaluator(
        "x", FUNCTION.replace("return EvalResult", "raise SystemExit(3)\n    return EvalResult"), {}
    )
    assert sandbox_child.score(raises, "abc") == {"error": "SystemExit: 3"}
    wrong = sandbox_child.load_evaluator(
        "x", FUNCTION.replace("return EvalResult(", "return 'text' or EvalResult("), {}
    )
    assert "TypeError" in sandbox_child.score(wrong, "abc")["error"]

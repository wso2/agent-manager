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

"""
The sandbox checks in the real image, with the container settings README.md gives under "Running it",
1 GB of memory and no network. `make sandbox-test` runs this file against the image it names in
EVALUATION_RUNNER_IMAGE; without it the tests are skipped. The runner asks for work on the
container's own 127.0.0.1, where sandbox_checks.py is the server.
"""

import json
import os
import secrets
import subprocess
import uuid
from pathlib import Path
from typing import Dict, List, Tuple, Union

import pytest

from sandbox_checks import ATTACKS, OFF_MODES

IMAGE = os.environ.get("EVALUATION_RUNNER_IMAGE", "")
CHECKS = Path(__file__).with_name("sandbox_checks.py").read_bytes()
CAPS = ["SETUID", "SETGID", "KILL"]
# The runner's server address and token, made for this run; the checks get the same two.
TOKEN = "rt-eval-" + secrets.token_hex(16)
SERVER = ["-e", "EVALUATION_CONTROLLER_URL=http://127.0.0.1:18080", "-e", f"EVALUATION_RUNNER_TOKEN={TOKEN}"]

pytestmark = pytest.mark.skipif(not IMAGE, reason="set EVALUATION_RUNNER_IMAGE to check the sandbox in the image")

FULL_CHECKS = [
    "custom code is on with the README's container settings",
    "a built-in, a custom judge and custom code each return the expected score",
    "judge calls go to the judge connection with its key",
    *[f"attack: {name}" for name in ATTACKS],
    "30 processes of 100 MB: the kernel kills sandbox processes, the harness stays up, the next call works",
    "oom_score_adj set to 0 and 30 processes of 30 MB: only sandbox processes are killed, the batch scores",
    "a file or process left by one call isn't visible to the next",
    "a process left behind that kills the sandbox user's processes is killed by root first; the next call works",
    "symlinks, deep folders, 3000 files and a locked temp folder: cleaned, links not followed, next call works",
    "files and pickles custom code writes are never imported or unpickled by the harness",
    "the child inherits only pipes, none of the runner's environment, its own session and its temp folder",
    "the judge key and the runner token aren't in the sandbox's environment, arguments, files or memory",
    "judge prompts with code, {0.__class__} or an unknown field are refused, and nothing runs",
    "trace content that says to give a score of 1 reaches the judge fenced as untrusted",
    "zero-width, bidi, separator, tag and filler characters in an explanation are dropped",
    "custom code can import numpy and pandas within the 512 MB limit",
    "the runner asks for no second batch while one is scored",
    "after every call no sandbox process is left and the temp folder is empty",
]
# The capabilities of each container that must have custom code off.
OFF_CAPS = {"lockdown-off": ["SETGID", "KILL"], "no-kill": ["SETUID", "SETGID"], "extra-cap": [*CAPS, "CHOWN"]}
OFF_CHECKS = [
    (mode, check)
    for mode, (label, _) in OFF_MODES.items()
    for check in (
        f"{label} the alive route says custom code is off, and why",
        f"{label} custom code doesn't run, and built-ins and judges still do",
    )
]


def container_args(name: str, caps: List[str]) -> List[str]:
    """docker run arguments with the README's settings: no network, read-only, three capabilities at most."""
    return [
        "docker", "run", "-d", "--name", name, *SERVER,
        "--memory", "1g", "--memory-swap", "1g", "--pids-limit", "256", "--cpus", "1",
        "--network", "none", "--ipc", "none",
        "--cap-drop", "ALL", *[arg for cap in caps for arg in ("--cap-add", cap)],
        "--security-opt", "no-new-privileges:true", "--read-only",
        "--tmpfs", "/tmp:size=16m,mode=0700",
        "--tmpfs", "/sandbox:size=64m,mode=0755,uid=47110,gid=47110,nr_inodes=4096",
        "--tmpfs", "/dev/mqueue:ro,size=4k,mode=0755",
        IMAGE,
    ]  # fmt: skip


Run = Tuple[Dict[str, dict], dict, str, str]


def run_checks(caps: List[str], mode: str) -> Run:
    """Starts a runner container, runs the checks in it, and gives their results, last line, logs and the driver's errors."""
    name = f"amp-eval-sandbox-{uuid.uuid4().hex[:8]}"
    try:
        subprocess.run(container_args(name, caps), check=True, capture_output=True)
        done = subprocess.run(
            ["docker", "exec", "-i", *SERVER, name, "python3", "-I", "-", mode],
            input=CHECKS,
            capture_output=True,
            timeout=1200,
        )
        logs = subprocess.run(["docker", "logs", name], capture_output=True, timeout=60, check=True)
    finally:
        subprocess.run(["docker", "rm", "-f", name], capture_output=True)
    lines = [json.loads(line) for line in done.stdout.decode().splitlines() if line.startswith("{")]
    results = {line["check"]: line for line in lines if "check" in line}
    last = lines[-1] if lines and "key" in lines[-1] else {}
    return results, last, (logs.stdout + logs.stderr).decode("utf-8", "replace"), done.stderr.decode()[-2000:]


_runs: Dict[str, Union[Run, Exception]] = {}


def run_once(mode: str) -> Run:
    """The checks of one mode, run in one container the first time a test asks; a failed run is not started again."""
    if mode not in _runs:
        try:
            _runs[mode] = run_checks(OFF_CAPS.get(mode, CAPS), mode)
        except Exception as e:
            _runs[mode] = e
    run = _runs[mode]
    if isinstance(run, Exception):
        raise run
    return run


def assert_passed(run: Run, check: str) -> None:
    results, _, _, driver = run
    assert check in results, f"not reported; the driver's errors: {driver}"
    print(json.dumps(results[check]["detail"])[:2000])
    assert results[check]["pass"], results[check]["detail"]


@pytest.mark.parametrize("check", FULL_CHECKS, ids=FULL_CHECKS)
def test_sandbox(check):
    assert_passed(run_once("full"), check)


@pytest.mark.parametrize("mode, check", OFF_CHECKS, ids=[check for _, check in OFF_CHECKS])
def test_custom_code_off(mode, check):
    assert_passed(run_once(mode), check)


@pytest.mark.parametrize("mode", ["full", *OFF_MODES])
def test_logs_hold_no_key_source_or_trace(mode):
    _, last, logs, _ = run_once(mode)
    assert last.get("key"), "the checks did not finish"
    for secret in [last["key"], TOKEN, *last["markers"]]:
        assert secret not in logs

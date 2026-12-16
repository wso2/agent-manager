# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs licenses this file to you under the Apache License,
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

"""The command-line contract: subcommands, version output and exit codes."""

import io
import json
import os
import signal
import subprocess
import sys
import time
from pathlib import Path

import pytest

from amp_shadow_runner import __version__
from amp_shadow_runner.cli import main
from amp_shadow_runner.config import ScanConfig
from amp_shadow_runner.engine import ENGINE_VERSION, RULE_PACK_ID
from amp_shadow_runner.exitcodes import ExitCode
from amp_shadow_runner.pipeline import PublishInterrupted, UploadCancelled
from amp_shadow_runner.scantoken import token_expiry
from tests.test_config import _token


def test_exit_code_contract_is_stable() -> None:
    assert {code.name: code.value for code in ExitCode} == {
        "OK": 0,
        "RUNTIME_ERROR": 1,
        "CONFIG_ERROR": 2,
        "AUTH_ERROR": 3,
        "UPGRADE_REQUIRED": 4,
        "PARTIAL_FAILURE": 5,
    }


def test_version_json_shape(capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["version", "--json"]) == ExitCode.OK
    assert json.loads(capsys.readouterr().out) == {
        "runner_version": __version__,
        "engine_version": ENGINE_VERSION,
        "rule_pack_id": RULE_PACK_ID,
    }


def test_version_text(capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["version"]) == ExitCode.OK
    out = capsys.readouterr().out
    assert f"runner:    {__version__}" in out
    assert f"engine:    {ENGINE_VERSION}" in out
    assert f"rule pack: {RULE_PACK_ID}" in out


def test_top_level_version_flag(capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["--version"]) == ExitCode.OK
    assert capsys.readouterr().out.strip() == f"amp-shadow-runner {__version__}"


def test_help_exits_0(capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["--help"]) == ExitCode.OK
    out = capsys.readouterr().out
    for command in ("scan", "upload", "version"):
        assert command in out


def test_unknown_subcommand_exits_2(capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["frobnicate"]) == ExitCode.CONFIG_ERROR
    assert "invalid choice" in capsys.readouterr().err


def test_unknown_option_exits_2() -> None:
    assert main(["version", "--no-such-flag"]) == ExitCode.CONFIG_ERROR


def test_missing_command_exits_2(capsys: pytest.CaptureFixture[str]) -> None:
    assert main([]) == ExitCode.CONFIG_ERROR
    assert "a command is required" in capsys.readouterr().err


def test_upload_without_a_scan_id_exits_2(capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["upload"]) == ExitCode.CONFIG_ERROR
    assert "the following arguments are required: --scan-id" in capsys.readouterr().err


def test_scan_without_flags_exits_2(capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["scan"]) == ExitCode.CONFIG_ERROR
    assert "the following arguments are required: --scan-id" in capsys.readouterr().err


def test_scan_help_lists_the_console_flags(capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["scan", "--help"]) == ExitCode.OK
    out = capsys.readouterr().out
    for flag in (
        "--scan-id",
        "--github-org",
        "--all-repos",
        "--repos",
        "--include-private",
        "--github-api-url",
        "--read-ci",
        "--ai-review",
        "--max-ai-checks",
        "AMP_AI_MAX_CHECKS",
        "--yes",
        "AMP_SCAN_TOKEN",
    ):
        assert flag in out


def test_python_dash_m_entry_point() -> None:
    result = subprocess.run(
        [sys.executable, "-m", "amp_shadow_runner", "version", "--json"],
        capture_output=True,
        text=True,
        check=False,
    )
    assert result.returncode == 0, result.stderr
    assert set(json.loads(result.stdout)) == {"runner_version", "engine_version", "rule_pack_id"}


def test_scan_of_private_repos_without_a_terminal_or_token_exits_2(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], tmp_path: Path
) -> None:
    monkeypatch.setattr("amp_shadow_runner.pipeline.DEFAULT_REPORT_PATH", tmp_path / "report.json")
    monkeypatch.setenv("AMP_URL", "https://agent-manager.example.com")
    scan_token = _token(time.time() + 3600)
    monkeypatch.setenv("AMP_SCAN_TOKEN", scan_token)
    monkeypatch.delenv("GITHUB_TOKEN", raising=False)
    monkeypatch.setattr(sys, "stdin", io.StringIO())  # Not a terminal.
    argv = ["scan", "--scan-id", "3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f", "--github-org", "o", "--all-repos"]
    assert main([*argv, "--include-private"]) == ExitCode.CONFIG_ERROR
    expires = token_expiry(scan_token).strftime("%H:%M")
    assert capsys.readouterr().err == (
        "AMP shadow agent scan · o on github.com\n\n"
        f"◆ Agent Manager\n  Scan token  ✓ from AMP_SCAN_TOKEN, expires at {expires} UTC\n\n◆ GitHub\n\n"
        "amp-shadow-runner: A GitHub token is needed for private repositories. "
        "Run it with docker run -it, or set GITHUB_TOKEN and pass it with -e GITHUB_TOKEN.\n"
    )


@pytest.mark.parametrize(
    ("flags", "message"),
    [
        (["--azure-devops-org", "o", "--all-projects"], "the following arguments are required: --github-org"),
        (["--github-org", "o", "--all-repos", "--azure-devops-org", "o"], "unrecognized arguments: --azure-devops-org"),
        (["--github-org", "o", "--all-repos", "--projects", "p"], "unrecognized arguments: --projects"),
    ],
)
def test_scan_of_another_provider_is_a_usage_error(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], flags: list[str], message: str
) -> None:
    def never(*args: object, **kwargs: object) -> int:
        raise AssertionError("an unsupported provider must not start a scan")

    monkeypatch.setattr("amp_shadow_runner.cli.run_scan", never)
    monkeypatch.setenv("AMP_URL", "https://agent-manager.example.com")
    monkeypatch.setenv("AMP_SCAN_TOKEN", _token(time.time() + 3600))
    assert main(["scan", "--scan-id", "3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f", *flags]) == ExitCode.CONFIG_ERROR
    assert message in capsys.readouterr().err


def test_scan_with_a_plain_http_github_api_url_stops_before_any_prompt(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    def never(*args: object, **kwargs: object) -> int:
        raise AssertionError("a plain http GitHub address must not start a scan or ask for a token")

    monkeypatch.setattr("amp_shadow_runner.cli.run_scan", never)
    monkeypatch.setenv("AMP_URL", "https://agent-manager.example.com")
    monkeypatch.setenv("AMP_SCAN_TOKEN", _token(time.time() + 3600))
    argv = ["scan", "--scan-id", "3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f", "--github-org", "o", "--all-repos"]
    assert main([*argv, "--include-private", "--github-api-url", "http://ghe.internal/api/v3"]) == ExitCode.CONFIG_ERROR
    assert capsys.readouterr().err == "amp-shadow-runner: --github-api-url must start with https://.\n"


@pytest.mark.parametrize(
    ("interrupt", "message"),
    [
        (KeyboardInterrupt(), "Cancelled. Nothing was saved or uploaded.\n"),
        (UploadCancelled(), "Cancelled. Nothing was uploaded.\n"),
        (
            UploadCancelled("results-x.json"),
            "Cancelled. Nothing was uploaded. Upload results-x.json in Agent Manager when you are ready "
            "(Shadow Agent Discovery, Scans, Upload results).\n",
        ),
        (
            PublishInterrupted("results-x.json"),
            "Cancelled while uploading. The results may already be in Agent Manager; check the scan there. "
            "If they are not, upload results-x.json in Agent Manager (Shadow Agent Discovery, Scans, Upload results).",
        ),
    ],
)
def test_ctrl_c_says_whether_anything_was_published(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], interrupt: KeyboardInterrupt, message: str
) -> None:
    def interrupted(*args: object, **kwargs: object) -> int:
        raise interrupt

    monkeypatch.setattr("amp_shadow_runner.cli.run_scan", interrupted)
    monkeypatch.setenv("AMP_URL", "https://agent-manager.example.com")
    monkeypatch.setenv("AMP_SCAN_TOKEN", _token(time.time() + 3600))
    argv = ["scan", "--scan-id", "3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f", "--github-org", "o", "--all-repos"]
    assert main(argv) == ExitCode.RUNTIME_ERROR
    assert message in capsys.readouterr().err


def test_scan_without_agent_manager_variables_saves_only(monkeypatch: pytest.MonkeyPatch) -> None:
    seen: list[tuple[ScanConfig, bool]] = []

    def capture(config: ScanConfig, *, yes: bool) -> int:
        seen.append((config, yes))
        return ExitCode.OK

    monkeypatch.setattr("amp_shadow_runner.cli.run_scan", capture)
    monkeypatch.delenv("AMP_URL", raising=False)
    monkeypatch.delenv("AMP_SCAN_TOKEN", raising=False)
    monkeypatch.setenv("AMP_SHADOW_YES", "1")
    argv = ["scan", "--scan-id", "3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f", "--github-org", "o", "--all-repos"]
    assert main(argv) == ExitCode.OK
    [(config, yes)] = seen
    assert (config.amp_url, config.token, yes) == (None, None, True)


_STOPPED_SCAN = """
import os, signal, sys, time
# A CI runner can start the tests with Ctrl-C ignored; a terminal's Ctrl-C reaches the runner as it would here.
signal.signal(signal.SIGINT, signal.default_int_handler)
from pathlib import Path
import amp_shadow_runner.fetch as fetch
import amp_shadow_runner.pipeline as pipeline
from amp_shadow_runner.cli import main
from amp_shadow_runner.gitsource import RepositoryList
from amp_shadow_runner.gitsource.github import GitHubSource
from tests.test_pipeline import AGENT, FakeSource, _repo

out, marker, again = Path(sys.argv[1]), Path(sys.argv[2]), int(sys.argv[3])
source = FakeSource(RepositoryList((_repo("svc"),)), {"svc": {"agent.py": AGENT}})
GitHubSource.from_config = lambda config, token, **kwargs: source
pipeline.DEFAULT_REPORT_PATH = out / "report.json"

def stuck(tree, **kwargs):
    marker.write_text("\\n".join(str(p) for p in tree.rglob("*")))
    time.sleep(60)

def remove_tree(root, delete=fetch.remove_tree):
    if again:  # The same signal again, while the code is being deleted.
        os.kill(os.getpid(), again)
    delete(root)

pipeline.scan_tree = stuck
pipeline.remove_tree = fetch.remove_tree = remove_tree
sys.exit(main(["scan", "--scan-id", "3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f", "--github-org", "acme", "--all-repos"]))
"""


@pytest.mark.parametrize(
    ("sig", "code"),
    [(signal.SIGTERM, 128 + signal.SIGTERM), (signal.SIGHUP, 128 + signal.SIGHUP), (signal.SIGINT, 1)],
    ids=["SIGTERM", "SIGHUP", "Ctrl-C"],
)
def test_a_signal_during_the_scan_deletes_the_downloaded_code(tmp_path: Path, sig: int, code: int) -> None:
    """``docker stop`` sends SIGTERM to the runner, PID 1, then SIGKILL: the code must be gone before that, even
    when the signal comes again while it is being deleted."""
    temp, out, marker = tmp_path / "tmp", tmp_path / "out", tmp_path / "scanning"
    temp.mkdir()
    out.mkdir()
    runner = Path(__file__).resolve().parents[1]
    env = {
        **os.environ,
        "TMPDIR": str(temp),
        "PYTHONPATH": os.pathsep.join([str(runner / "src"), str(runner)]),
        "AMP_SHADOW_YES": "1",
    }
    for name in ("AMP_URL", "AMP_SCAN_TOKEN", "GITHUB_TOKEN"):
        env.pop(name, None)
    process = subprocess.Popen(
        [sys.executable, "-c", _STOPPED_SCAN, str(out), str(marker), str(0 if sig == signal.SIGINT else sig)],
        cwd=runner,
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    try:
        deadline = time.monotonic() + 30
        while not marker.exists() and process.poll() is None and time.monotonic() < deadline:
            time.sleep(0.05)
        assert marker.exists(), process.communicate(timeout=5)
        [workspace] = temp.iterdir()
        assert workspace.name.startswith("amp-scan-")
        assert any(line.endswith("agent.py") for line in marker.read_text().splitlines())  # The code is there.
        process.send_signal(sig)
        _, stderr = process.communicate(timeout=20)
    finally:
        if process.poll() is None:
            process.kill()
            process.wait()
    assert process.returncode == code, stderr
    assert list(temp.iterdir()) == []  # The workspace and the code in it are deleted.
    assert list(out.iterdir()) == []  # Nothing was saved.
    assert "Traceback" not in stderr

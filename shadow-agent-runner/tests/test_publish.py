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

"""amp_shadow_runner.publish and the ``upload`` command, against a local server that answers like Agent Manager."""

import dataclasses
import getpass
import json
import re
import threading
import time
import warnings
from collections.abc import Iterator
from datetime import UTC, datetime
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any

import pytest

from amp_shadow_runner import prompts, publish
from amp_shadow_runner.cli import main
from amp_shadow_runner.engine.classify import Evidence, Finding, Verdict
from amp_shadow_runner.engine.files import Tag
from amp_shadow_runner.exitcodes import ExitCode
from amp_shadow_runner.httpclient import DEFAULT_TIMEOUT, HttpClient
from amp_shadow_runner.publish import (
    PARTS_PATH,
    PUBLISH_PATH,
    LeftOut,
    Publisher,
    PublishError,
    body_exit_code,
    build_parts,
    encode_body,
    left_out,
    left_out_reason,
    published_line,
    report_exit_code,
    reviewed_by,
    too_large_reason,
    too_many_reason,
)
from amp_shadow_runner.report import Report, ReportError, RepositoryReport, RepositoryStatus, write_report
from amp_shadow_runner.results import (
    SavedResults,
    parse_results,
    results_path,
    write_all_results,
    write_results,
)
from tests.test_config import _token

SCAN_ID = "0b6b1a52-6f3c-4a8e-9a43-3f0f6c1f8f11"
RID = "0" * 32
"""A ``resultsId`` of the length every one has."""
TOKEN = _token(time.time() + 3600)
WHEN = datetime(2026, 11, 19, 10, 0, 0, tzinfo=UTC)
Reply = tuple[int, dict[str, Any]]


def _finding(
    name: str,
    *,
    verdict: Verdict = Verdict.PROVEN,
    tag: Tag | None = None,
    attributes: dict[str, object] | None = None,
    evidence: int = 2,
) -> Finding:
    return Finding(
        external_id=f"support-bot:src/agent.py:{name}",
        name=name,
        repository="support-bot",
        path="src/agent.py",
        line=4,
        framework="crewai",
        verdict=verdict,
        tag=tag,
        attributes={"framework": "crewai", **(attributes or {})},
        evidence=tuple(Evidence("d2_agent_import", f"src/f{i}.py", {"imports": i}) for i in range(evidence)),
    )


def _report(*findings: Finding, complete: bool = True, extra: tuple[RepositoryReport, ...] = ()) -> Report:
    return Report(
        scan_id=SCAN_ID,
        provider="github",
        organization="acme",
        started_at=WHEN,
        finished_at=WHEN,
        repositories=(RepositoryReport("support-bot", RepositoryStatus.SCANNED, findings=findings), *extra),
        complete=complete,
    )


class _Handler(BaseHTTPRequestHandler):
    server: "_Server"

    def do_POST(self) -> None:  # noqa: N802 (the base class's name)
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        self.server.seen.append((self.path, {k.lower(): v for k, v in self.headers.items()}, json.loads(body)))
        status, data = self.server.replies.pop(0) if len(self.server.replies) > 1 else self.server.replies[0]
        raw = json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, format: str, *args: Any) -> None:  # noqa: A002 (the base class's name)
        pass


class _Server(ThreadingHTTPServer):
    def __init__(self) -> None:
        super().__init__(("127.0.0.1", 0), _Handler)
        self.replies: list[Reply] = [(200, {"scanId": SCAN_ID, "status": "succeeded", "findingsCount": 1})]
        self.seen: list[tuple[str, dict[str, str], Any]] = []

    @property
    def url(self) -> str:
        return f"http://127.0.0.1:{self.server_address[1]}"


@pytest.fixture
def amp(monkeypatch: pytest.MonkeyPatch) -> Iterator[_Server]:
    for name in ("http_proxy", "https_proxy", "all_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"):
        monkeypatch.delenv(name, raising=False)
    monkeypatch.setenv("no_proxy", "*")
    server = _Server()
    thread = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True)
    thread.start()
    yield server
    server.shutdown()
    server.server_close()
    thread.join()


def _publisher(server: _Server, **kwargs: Any) -> Publisher:
    return Publisher(server.url, TOKEN, http=HttpClient(sleep=lambda _: None), **kwargs)


def build_body(report: Report) -> dict[str, Any]:
    """The one body of ``report``'s results, which must fit in one."""
    [body] = build_parts(report)
    return body


def test_body_has_only_publishable_agents_and_the_repository_lists() -> None:
    report = _report(
        _finding("Proven", attributes={"model": "gpt-4o", "tools": [{"type": "function", "name": "s"}]}),
        _finding("Maybe", verdict=Verdict.NOT_SURE),
        _finding("Reviewed", verdict=Verdict.NOT_SURE, attributes={"reviewedBy": "ai_review"}),
        _finding("Forged", verdict=Verdict.NOT_SURE, attributes={"reviewedBy": "rules"}),
        _finding("InTests", tag="test"),
        _finding("Demo", tag="example", attributes={"labels": {"codeArea": "example"}}),
        _finding("NoEvidence", evidence=0),
        complete=False,
        extra=(
            RepositoryReport("legacy-app", RepositoryStatus.FAILED, reason="download\nfailed (HTTP 502)"),
            RepositoryReport("old-repo", RepositoryStatus.GONE),
            RepositoryReport("left-out", RepositoryStatus.SKIPPED, reason="archived"),
        ),
    )
    body = build_body(report)
    assert body["complete"] is False
    assert body["scannedRepositories"] == ["support-bot", "old-repo"]
    assert body["failedRepositories"] == [{"name": "legacy-app", "reason": "download failed (HTTP 502)"}]
    assert [a["name"] for a in body["agents"]] == ["Proven", "Reviewed", "Demo"]
    proven, reviewed, demo = body["agents"]
    assert proven == {
        "externalId": "support-bot:src/agent.py:Proven",
        "name": "Proven",
        "repository": "support-bot",
        "attributes": {
            "framework": "crewai",
            "model": "gpt-4o",
            "tools": [{"type": "function", "name": "s"}],
            "reviewedBy": "rules",
        },
        "evidence": [
            {"code": "github.d2_agent_import", "source": "src/f0.py", "observed": {"imports": 0}},
            {"code": "github.d2_agent_import", "source": "src/f1.py", "observed": {"imports": 1}},
        ],
    }
    assert reviewed["attributes"]["reviewedBy"] == "ai_review"
    assert demo["attributes"]["labels"] == {"codeArea": "example"}


def test_codes_are_prefixed_with_the_provider_and_unknown_attributes_dropped() -> None:
    report = _report(_finding("A", attributes={"prompt": "You are...", "serviceFolder": "."}))
    agent = build_body(report)["agents"][0]
    assert {e["code"] for e in agent["evidence"]} == {"github.d2_agent_import"}
    assert agent["attributes"] == {"framework": "crewai", "reviewedBy": "rules"}


@pytest.mark.parametrize(
    ("verdict", "tag", "attributes", "expected"),
    [
        (Verdict.PROVEN, None, {}, "rules"),
        (Verdict.PROVEN, "example", {}, "rules"),
        (Verdict.PROVEN, "test", {}, None),
        (Verdict.NOT_SURE, None, {}, None),
        (Verdict.NOT_SURE, None, {"reviewedBy": "ai_review"}, "ai_review"),
        (Verdict.NOT_SURE, "test", {"reviewedBy": "ai_review"}, None),
        (Verdict.NOT_SURE, None, {"reviewedBy": "rules"}, None),
    ],
)
def test_reviewed_by(verdict: Verdict, tag: Tag | None, attributes: dict[str, object], expected: str | None) -> None:
    assert reviewed_by(_finding("A", verdict=verdict, tag=tag, attributes=attributes)) == expected


def test_evidence_is_cut_to_the_first_10() -> None:
    evidence = build_body(_report(_finding("A", evidence=60)))["agents"][0]["evidence"]
    assert [e["source"] for e in evidence] == [f"src/f{i}.py" for i in range(10)]


def _agents(repo: str, count: int) -> RepositoryReport:
    findings = tuple(dataclasses.replace(_finding("A"), external_id=f"{repo}:p:{i}") for i in range(count))
    return RepositoryReport(repo, RepositoryStatus.SCANNED, findings=findings)


def test_repositories_whose_agents_do_not_fit_are_sent_as_failed(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(publish, "MAX_PARTS", 1)  # Today's 8 parts behave the same way, 8 times larger.
    report = dataclasses.replace(
        _report(),
        repositories=(_agents("ai", 2000), _agents("kernel", 2000), _agents("mastra", 1500), _agents("crews", 70)),
    )
    body = build_body(report)
    assert body["scannedRepositories"] == ["ai", "kernel", "crews"]  # A later one that fits is still sent.
    assert body["failedRepositories"] == [{"name": "mastra", "reason": left_out_reason()}]
    assert "part" not in body
    assert len(body["agents"]) == 4070
    assert body["complete"] is True
    assert left_out(report, body) == (LeftOut("mastra", 1500),)
    assert body_exit_code(body) == ExitCode.PARTIAL_FAILURE


def test_a_repository_over_the_limit_on_its_own_does_not_stop_the_others(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(publish, "MAX_PARTS", 1)
    report = dataclasses.replace(_report(), repositories=(_agents("big", 5001), _agents("bot", 2)))
    body = build_body(report)
    assert body["scannedRepositories"] == ["bot"]
    assert body["failedRepositories"] == [{"name": "big", "reason": too_many_reason(5001)}]
    assert "it has 5,001 agents" in too_many_reason(5001)
    assert len(body["agents"]) == 2
    assert left_out(report, body) == (LeftOut("big", 5001, fits_alone=False),)


def test_exactly_the_limit_is_sent_whole() -> None:
    report = dataclasses.replace(_report(), repositories=(_agents("a", 3000), _agents("b", 2000)))
    body = build_body(report)
    assert (body["scannedRepositories"], body["failedRepositories"], len(body["agents"])) == (["a", "b"], [], 5000)
    assert left_out(report, body) == ()


def _agent_bytes(repo: str) -> int:
    """The bytes one agent of ``_agents(repo, n)`` takes in the body, its separator included (n at most 10)."""
    return len(publish._encode(publish._publishable(_agents(repo, 1), "github")[0])) + len(", ")


def test_repositories_whose_agents_do_not_fit_in_the_body_limit_are_sent_as_failed(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    monkeypatch.setattr(publish, "MAX_PARTS", 1)
    broken = RepositoryReport("broken", RepositoryStatus.FAILED, reason="could not be downloaded " * 20)
    report = dataclasses.replace(_report(), repositories=(_agents("a", 3), _agents("b", 3), _agents("c", 1), broken))
    room = publish._most_other_bytes(report) + 4 * _agent_bytes("a")
    monkeypatch.setattr(publish, "MAX_BODY_BYTES", room)
    body = build_body(report)
    assert body["scannedRepositories"] == ["a", "c"]  # A later one that fits is still sent.
    assert body["failedRepositories"][0] == {"name": "b", "reason": left_out_reason()}
    assert len(body["agents"]) == 4
    assert left_out(report, body) == (LeftOut("b", 3),)
    assert len(encode_body(body)) <= room  # What is kept always fits.


def test_agents_filling_the_body_limit_stay_under_it(monkeypatch: pytest.MonkeyPatch) -> None:
    for count in (2, 300, 5000):
        report = dataclasses.replace(_report(), repositories=(_agents("r", count),))
        sizes = [len(publish._encode(a)) + len(", ") for a in publish._publishable(report.repositories[0], "github")]
        empty = {"complete": True, "scannedRepositories": ["r"], "failedRepositories": [], "agents": []}
        room = len(publish._encode(empty)) + sum(sizes)  # Exactly enough for every agent in one body.
        monkeypatch.setattr(publish, "MAX_BODY_BYTES", room)
        body = build_body(report)
        assert len(body["agents"]) == count
        assert len(encode_body(body)) <= room
        monkeypatch.setattr(publish, "MAX_BODY_BYTES", room - 1)  # One byte less: two parts.
        parts = build_parts(report)
        assert [len(p["agents"]) for p in parts][0] < count and sum(len(p["agents"]) for p in parts) == count
        assert all(len(encode_body(p)) <= room - 1 for p in parts)
        monkeypatch.setattr(publish, "MAX_PARTS", 1)  # And with no room for a second part, it is left out.
        assert build_body(report)["failedRepositories"] == [{"name": "r", "reason": too_large_reason()}]
        monkeypatch.setattr(publish, "MAX_PARTS", 8)


def test_a_repository_that_fits_alone_is_left_out_not_too_large(monkeypatch: pytest.MonkeyPatch) -> None:
    # Many other repositories take room in the lists, but scanned alone the big one would fit.
    monkeypatch.setattr(publish, "MAX_PARTS", 1)
    gone = tuple(RepositoryReport(f"gone-{i}", RepositoryStatus.GONE) for i in range(50))
    report = dataclasses.replace(_report(), repositories=(_agents("a", 3), *gone))
    alone = publish._envelope_bytes() + publish._entry_bytes(report.repositories[0]) + 3 * _agent_bytes("a")
    assert publish._most_other_bytes(report) + 3 * _agent_bytes("a") > alone
    monkeypatch.setattr(publish, "MAX_BODY_BYTES", alone)
    body = build_body(report)
    assert body["failedRepositories"] == [{"name": "a", "reason": left_out_reason()}]
    assert left_out(report, body) == (LeftOut("a", 3),)


def test_a_repository_over_the_body_limit_on_its_own_does_not_stop_the_others(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    monkeypatch.setattr(publish, "MAX_PARTS", 1)
    report = dataclasses.replace(_report(), repositories=(_agents("a", 3), _agents("b", 1)))
    monkeypatch.setattr(publish, "MAX_BODY_BYTES", publish._most_other_bytes(report) + 2 * _agent_bytes("a"))
    body = build_body(report)
    assert body["scannedRepositories"] == ["b"]
    assert body["failedRepositories"] == [{"name": "a", "reason": too_large_reason()}]
    assert left_out(report, body) == (LeftOut("a", 3, fits_alone=False),)


def test_a_repository_that_failed_to_scan_is_not_counted_as_left_out() -> None:
    failed = RepositoryReport("broken", RepositoryStatus.FAILED, reason="could not be downloaded")
    report = _report(_finding("A"), extra=(failed,))
    assert left_out(report, build_body(report)) == ()


def test_too_many_repository_names_is_refused() -> None:
    gone = tuple(RepositoryReport(f"r{i}", RepositoryStatus.GONE) for i in range(5000))
    with pytest.raises(PublishError, match="5001 scanned repositories"):
        build_body(_report(extra=gone))


def test_a_body_over_the_size_limit_is_refused_and_not_sent(amp: _Server, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(publish, "MAX_BODY_BYTES", 100)
    with pytest.raises(PublishError, match="at most 100") as raised:
        _publisher(amp).publish(_report(_finding("A")))
    assert raised.value.exit_code == ExitCode.RUNTIME_ERROR
    assert amp.seen == []


def test_publish_sends_the_body_with_the_token(amp: _Server) -> None:
    result = _publisher(amp).publish(_report(_finding("A"), _finding("B", tag="test")))
    assert result == publish.PublishResult("succeeded", 1)
    [(path, headers, body)] = amp.seen
    assert path == PUBLISH_PATH.format(scan_id=SCAN_ID)
    assert headers["authorization"] == f"Bearer {TOKEN}"
    assert headers["content-type"] == "application/json"
    assert [a["name"] for a in body["agents"]] == ["A"]


@pytest.mark.parametrize(
    ("status", "exit_code", "message", "console"),
    [
        (401, ExitCode.AUTH_ERROR, "refused the scan token \\(HTTP 401\\)", True),
        (403, ExitCode.AUTH_ERROR, "refused the scan token \\(HTTP 403\\)", True),
        (404, ExitCode.CONFIG_ERROR, "source code scans are turned off", False),
        (
            409,
            ExitCode.RUNTIME_ERROR,
            "did not take the results \\(HTTP 409\\): bad agent. The scan may no longer be waiting for results"
            ".*cancelled.*platform was deleted",
            False,
        ),
        (400, ExitCode.RUNTIME_ERROR, "refused the results \\(HTTP 400\\). Agent Manager said: bad agent", False),
        (413, ExitCode.RUNTIME_ERROR, "refused the results \\(HTTP 413\\)", False),
        (503, ExitCode.RUNTIME_ERROR, "Could not upload the results .*HTTP 503", True),
        (500, ExitCode.RUNTIME_ERROR, "HTTP 500", True),
    ],
)
def test_status_codes_map_to_exit_codes(
    amp: _Server, status: int, exit_code: ExitCode, message: str, console: bool
) -> None:
    amp.replies = [(status, {"message": "bad agent"})]
    with pytest.raises(PublishError, match=message) as raised:
        _publisher(amp).publish(_report(_finding("A")))
    assert raised.value.exit_code == exit_code
    assert raised.value.console_can_upload is console
    assert TOKEN not in str(raised.value)


def test_a_409_for_an_expired_scan_token_points_to_the_console(amp: _Server) -> None:
    amp.replies = [
        (409, {"message": "the scan token of this scan has expired; upload the results file from the console"})
    ]
    with pytest.raises(PublishError, match="scan token has expired \\(HTTP 409\\)") as raised:
        _publisher(amp).publish(_report(_finding("A")))
    assert raised.value.console_can_upload
    assert raised.value.exit_code == ExitCode.RUNTIME_ERROR


def test_a_409_leads_with_agent_managers_reason(amp: _Server) -> None:
    # Not every 409 is about the scan's state: Agent Manager's reason comes first.
    cap = (
        "This organization stores 50,000 discovered agents, the most it can. Delete the agents it no longer needs "
        "in Unmanaged agents, or delete a source and its agents in Sources, then upload again."
    )
    amp.replies = [(409, {"message": cap})]
    with pytest.raises(PublishError) as raised:
        _publisher(amp).publish(_report(_finding("A")))
    message = str(raised.value)
    assert message.startswith(f"Agent Manager did not take the results (HTTP 409): {cap} The scan may no longer")
    assert raised.value.exit_code == ExitCode.RUNTIME_ERROR


def test_publish_waits_longer_than_other_requests_for_the_answer(monkeypatch: pytest.MonkeyPatch) -> None:
    # Agent Manager may take minutes to save a large publish; giving up sooner would retry a save that commits.
    made: list[dict[str, float]] = []

    def client(*, timeout: float, deadline: float) -> HttpClient:
        made.append({"timeout": timeout, "deadline": deadline})
        return HttpClient(timeout=timeout, deadline=deadline)

    monkeypatch.setattr(publish, "HttpClient", client)
    publish.Publisher("https://amp.example", TOKEN)
    assert made == [{"timeout": publish.PUBLISH_TIMEOUT, "deadline": publish.PUBLISH_DEADLINE}]
    assert publish.PUBLISH_TIMEOUT >= 300 > DEFAULT_TIMEOUT
    assert publish.PUBLISH_DEADLINE > publish.PUBLISH_TIMEOUT


def test_server_errors_are_retried(amp: _Server) -> None:
    amp.replies = [(503, {}), (200, {"scanId": SCAN_ID, "status": "partial", "findingsCount": 0})]
    assert _publisher(amp).publish(_report()).status == "partial"
    assert len(amp.seen) == 2


def test_an_upload_sent_too_slowly_is_retried(amp: _Server) -> None:
    amp.replies = [(408, {}), (200, {"scanId": SCAN_ID, "status": "partial", "findingsCount": 0})]
    assert _publisher(amp).publish(_report()).status == "partial"
    assert len(amp.seen) == 2


def test_an_upload_sent_too_slowly_is_tried_4_times_then_points_to_the_console(amp: _Server) -> None:
    amp.replies = [(408, {"message": "The upload was sent too slowly"})]
    with pytest.raises(PublishError, match="Could not upload the results .*HTTP 408") as raised:
        _publisher(amp).publish(_report())
    assert raised.value.console_can_upload is True
    assert len(amp.seen) == 4


def test_an_unexpected_answer_is_an_error(amp: _Server) -> None:
    amp.replies = [(200, {"ok": True})]
    with pytest.raises(PublishError, match="unexpected answer"):
        _publisher(amp).publish(_report())


def test_an_expired_token_is_not_sent(amp: _Server) -> None:
    publisher = _publisher(amp, expires_at=WHEN, now=lambda: WHEN.timestamp() + 1)
    with pytest.raises(PublishError, match="The scan token has expired.") as raised:
        publisher.publish(_report())
    assert raised.value.exit_code == ExitCode.AUTH_ERROR
    assert raised.value.console_can_upload
    assert amp.seen == []
    assert TOKEN not in repr(publisher)


@pytest.mark.parametrize(
    ("report", "expected"),
    [
        (_report(), ExitCode.OK),
        (_report(complete=False), ExitCode.PARTIAL_FAILURE),
        (_report(extra=(RepositoryReport("x", RepositoryStatus.FAILED, reason="r"),)), ExitCode.PARTIAL_FAILURE),
        (_report(extra=(RepositoryReport("x", RepositoryStatus.GONE),)), ExitCode.OK),
    ],
)
def test_report_exit_code(report: Report, expected: ExitCode) -> None:
    assert report_exit_code(report) == expected


def _upload_env(monkeypatch: pytest.MonkeyPatch, url: str) -> None:
    monkeypatch.setenv("AMP_URL", url)
    monkeypatch.setenv("AMP_SCAN_TOKEN", TOKEN)


def _plain_http(amp: _Server) -> str:
    """The warning ``upload`` prints once before it sends the scan token to the test server's plain http."""
    host = amp.url.removeprefix("http://")
    return f"amp-shadow-runner: {host} uses plain http, so the scan token will be sent to it unencrypted.\n"


def test_upload_publishes_a_saved_report(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    path = write_report(_report(_finding("A")), tmp_path / "report.json")
    assert main(["upload", "--scan-id", SCAN_ID.upper(), str(path)]) == ExitCode.OK
    out, err = capsys.readouterr()
    assert err == _plain_http(amp) + "Uploaded to Agent Manager: scan succeeded, 1 agent saved.\n"
    assert TOKEN not in out + err
    assert [a["name"] for a in amp.seen[0][2]["agents"]] == ["A"]


def _results_file(tmp_path: Path, report: Report) -> Path:
    path = results_path(tmp_path / "report.json", report.scan_id)
    return write_results(report, build_body(report), path, created_at=WHEN)


def test_the_results_file_holds_the_publish_body(tmp_path: Path) -> None:
    report = _report(_finding("A"), _finding("B", tag="test"), extra=(RepositoryReport("x", RepositoryStatus.FAILED),))
    path = _results_file(tmp_path, dataclasses.replace(report, scan_id=SCAN_ID.upper()))
    assert path.name == f"results-{SCAN_ID}.json"
    data = json.loads(path.read_text())
    assert data == {
        "format": "amp-shadow-scan-results",
        "version": 1,
        "scanId": SCAN_ID,
        "createdAt": "2026-11-19T10:00:00Z",
        "summary": {"organization": "acme", "repositoriesScanned": 1, "repositoriesFailed": 1, "agents": 1},
        "results": build_body(report),
    }
    assert parse_results(data, path) == SavedResults(SCAN_ID, build_body(report))


@pytest.mark.parametrize(
    ("change", "problem"),
    [
        ({"format": "other"}, "an unknown format"),
        ({"version": 3}, "an unknown version"),
        ({"version": 2}, "results.part or results.parts is missing"),
        ({"scanId": 1}, "scanId is missing"),
        ({"results": []}, "results is missing"),
        ({"results": {"scannedRepositories": [], "failedRepositories": [], "agents": []}}, "results.complete"),
        ({"results": {"complete": True, "agents": []}}, "a list in results is missing"),
    ],
)
def test_a_file_that_is_not_a_results_file_is_refused(tmp_path: Path, change: dict[str, object], problem: str) -> None:
    data = {**json.loads(_results_file(tmp_path, _report()).read_text()), **change}
    with pytest.raises(ReportError, match=problem):
        parse_results(data, tmp_path / "x.json")


def test_upload_publishes_a_results_file(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    report = _report(_finding("A"), extra=(RepositoryReport("x", RepositoryStatus.FAILED, reason="r"),))
    path = _results_file(tmp_path, report)
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.PARTIAL_FAILURE
    assert capsys.readouterr().err == _plain_http(amp) + "Uploaded to Agent Manager: scan succeeded, 1 agent saved.\n"
    [(sent_path, headers, body)] = amp.seen
    assert sent_path == PUBLISH_PATH.format(scan_id=SCAN_ID)
    assert headers["authorization"] == f"Bearer {TOKEN}"
    assert body == build_body(report) == json.loads(path.read_text())["results"]


def test_upload_of_another_scans_results_file_is_refused(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    path = _results_file(tmp_path, _report(_finding("A")))
    other = "3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f"
    assert main(["upload", "--scan-id", other, str(path)]) == ExitCode.CONFIG_ERROR
    assert f"is the results file of scan {SCAN_ID}, not of scan {other}" in capsys.readouterr().err
    assert amp.seen == []


def test_upload_with_a_refused_token_points_to_the_console(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    amp.replies = [(401, {"message": "invalid token"})]
    path = _results_file(tmp_path, _report(_finding("A")))
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.AUTH_ERROR
    err = capsys.readouterr().err
    assert err.endswith(
        "amp-shadow-runner: Upload the results file in Agent Manager instead "
        "(Shadow Agent Discovery, Scans, Upload results).\n"
    )
    assert TOKEN not in err


def test_upload_with_an_expired_token_points_to_the_console(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setenv("AMP_URL", "https://agent-manager.example.com")
    monkeypatch.setenv("AMP_SCAN_TOKEN", _token(time.time() - 1))
    path = _results_file(tmp_path, _report(_finding("A")))
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.CONFIG_ERROR
    assert "The scan token has expired. Upload the results file in Agent Manager instead" in capsys.readouterr().err


def test_upload_of_another_scans_report_is_refused(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    path = write_report(_report(_finding("A")), tmp_path / "report.json")
    other = "3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f"
    assert main(["upload", "--scan-id", other, str(path)]) == ExitCode.CONFIG_ERROR
    assert f"is the report of scan {SCAN_ID}, not of scan {other}" in capsys.readouterr().err
    assert amp.seen == []


def test_upload_refused_token_exits_3_without_printing_it(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    amp.replies = [(401, {"message": "invalid token"})]
    path = write_report(_report(_finding("A")), tmp_path / "report.json")
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.AUTH_ERROR
    out, err = capsys.readouterr()
    assert "refused the scan token" in err
    assert TOKEN not in out + err


def test_upload_of_a_missing_report_exits_2(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, "https://agent-manager.example.com")
    assert main(["upload", "--scan-id", SCAN_ID, str(tmp_path / "none.json")]) == ExitCode.CONFIG_ERROR
    assert "Cannot read" in capsys.readouterr().err


def test_upload_needs_the_environment(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.delenv("AMP_URL", raising=False)
    monkeypatch.setenv("AMP_SCAN_TOKEN", TOKEN)
    path = _results_file(tmp_path, _report(_finding("A")))
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.CONFIG_ERROR
    assert "AMP_URL is not set" in capsys.readouterr().err


def _ask_on_a_terminal(monkeypatch: pytest.MonkeyPatch, answer: Any) -> list[str]:
    """Make ``upload`` see a terminal, without key-by-key input, whose hidden input ``answer`` reads."""
    prompts_seen: list[str] = []

    def read(prompt: str) -> str:
        prompts_seen.append(prompt)
        return str(answer(prompt))

    monkeypatch.setattr(prompts, "_stdin_is_tty", lambda: True)
    monkeypatch.setattr(getpass, "getpass", read)
    return prompts_seen


def test_upload_asks_for_the_scan_token_when_it_is_not_set(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setenv("AMP_URL", amp.url)
    monkeypatch.delenv("AMP_SCAN_TOKEN", raising=False)
    asked = _ask_on_a_terminal(monkeypatch, lambda _: TOKEN)
    path = _results_file(tmp_path, _report(_finding("A")))
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.OK
    assert len(asked) == 1
    out, err = capsys.readouterr()
    assert TOKEN not in out + err
    assert err.count("uses plain http") == 1, "the question warns once"
    assert "Scan token" in err
    assert err.endswith("Uploaded to Agent Manager: scan succeeded, 1 agent saved.\n")
    [(_, headers, _)] = amp.seen
    assert headers["authorization"] == f"Bearer {TOKEN}"


def test_upload_uses_an_exported_scan_token_without_asking(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    asked = _ask_on_a_terminal(monkeypatch, lambda _: "not used")
    path = _results_file(tmp_path, _report(_finding("A")))
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.OK
    assert asked == []
    assert capsys.readouterr().err == _plain_http(amp) + "Uploaded to Agent Manager: scan succeeded, 1 agent saved.\n"


def test_upload_checks_the_files_before_asking_for_the_scan_token(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setenv("AMP_URL", amp.url)
    monkeypatch.delenv("AMP_SCAN_TOKEN", raising=False)
    asked = _ask_on_a_terminal(monkeypatch, lambda _: TOKEN)
    assert main(["upload", "--scan-id", SCAN_ID, str(tmp_path / "none.json")]) == ExitCode.CONFIG_ERROR
    assert "Cannot read" in capsys.readouterr().err
    path = _results_file(tmp_path, _report(_finding("A")))
    other = "3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f"
    assert main(["upload", "--scan-id", other, str(path)]) == ExitCode.CONFIG_ERROR
    assert f"is the results file of scan {SCAN_ID}, not of scan {other}" in capsys.readouterr().err
    assert asked == [], "a wrong file or scan ID is reported before the token is asked for"
    assert amp.seen == []


def test_upload_without_a_terminal_or_token_stops_before_sending(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setenv("AMP_URL", amp.url)
    monkeypatch.delenv("AMP_SCAN_TOKEN", raising=False)
    monkeypatch.setattr(prompts, "_stdin_is_tty", lambda: False)
    path = _results_file(tmp_path, _report(_finding("A")))
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.CONFIG_ERROR
    assert "set AMP_SCAN_TOKEN and pass it with -e AMP_SCAN_TOKEN" in capsys.readouterr().err
    assert amp.seen == []


def test_upload_refuses_to_ask_when_the_input_would_show(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setenv("AMP_URL", amp.url)
    monkeypatch.delenv("AMP_SCAN_TOKEN", raising=False)

    def echoing(prompt: str) -> str:
        warnings.warn("Can not control echo on the terminal.", getpass.GetPassWarning, stacklevel=1)
        return TOKEN

    _ask_on_a_terminal(monkeypatch, echoing)
    path = _results_file(tmp_path, _report(_finding("A")))
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.CONFIG_ERROR
    assert "Cannot hide input on this terminal. Set AMP_SCAN_TOKEN" in capsys.readouterr().err
    assert amp.seen == []


def test_upload_help_names_the_default_report(capsys: pytest.CaptureFixture[str]) -> None:
    assert main(["upload", "--help"]) == ExitCode.OK
    out = capsys.readouterr().out
    assert "--scan-id" in out
    assert "/out/report.json" in out
    assert "results-<scan id>.json" in out


def test_deploy_attributes_are_published_only_when_known() -> None:
    deployable: dict[str, object] = {"branch": "main", "projectPath": "/samples/support", "language": "typescript"}
    report = _report(_finding("Known", attributes=deployable), _finding("Unknown"))
    known, unknown = build_body(report)["agents"]
    assert known["attributes"] == {"framework": "crewai", **deployable, "reviewedBy": "rules"}
    assert unknown["attributes"] == {"framework": "crewai", "reviewedBy": "rules"}


# Results in parts.


def _big_report() -> Report:
    """5,570 agents: two parts at 5,000 agents each."""
    repos = (_agents("ai", 2000), _agents("kernel", 2000), _agents("mastra", 1500), _agents("crews", 70))
    gone = RepositoryReport("old", RepositoryStatus.GONE)
    broken = RepositoryReport("broken", RepositoryStatus.FAILED, reason="HTTP 502")
    return dataclasses.replace(_report(), repositories=(*repos, gone, broken))


def test_agents_over_the_agent_limit_are_split_into_parts_with_a_repository_spanning_two() -> None:
    report = _big_report()
    parts = build_parts(report)
    assert [len(p["agents"]) for p in parts] == [5000, 570]
    for n, part in enumerate(parts, 1):
        assert (part["part"], part["parts"], part["resultsId"]) == (n, 2, parts[0]["resultsId"])
        assert part["complete"] is True
        assert part["scannedRepositories"] == ["ai", "kernel", "mastra", "crews", "old"]
        assert part["failedRepositories"] == [{"name": "broken", "reason": "HTTP 502"}]
        assert list(part)[:4] == ["complete", "scannedRepositories", "failedRepositories", "agents"]
    first, second = ([a["externalId"].split(":")[0] for a in p["agents"]] for p in parts)
    assert first.count("mastra") == 1000 and second.count("mastra") == 500  # mastra spans both parts.
    every = [a["externalId"] for p in parts for a in p["agents"]]
    assert len(every) == len(set(every)) == 5570
    assert every[4999] == "mastra:p:999" and every[5000] == "mastra:p:1000"  # Scan order kept.
    assert left_out(report, parts[1]) == ()


def test_building_the_same_report_again_gives_identical_parts(tmp_path: Path) -> None:
    # As ``upload report.json`` rebuilds them after a failed direct upload (the pipeline tests check that the
    # parts built from the saved report.json equal those the scan uploaded).
    saved = Report.from_json(json.loads(write_report(_big_report(), tmp_path / "r.json").read_text()))
    first = build_parts(saved)
    again = build_parts(Report.from_json(json.loads(write_report(saved, tmp_path / "again.json").read_text())))
    assert len(first) == 2
    assert publish._encode(first) == publish._encode(again)  # Byte for byte, so a repeated part is taken again.
    assert re.fullmatch(r"[0-9a-f]{32}", first[0]["resultsId"])
    other = dataclasses.replace(_big_report(), complete=False)
    assert build_parts(other)[0]["resultsId"] != first[0]["resultsId"]  # The ID follows the content.


def test_agents_over_the_byte_limit_are_split_into_parts_under_it(monkeypatch: pytest.MonkeyPatch) -> None:
    report = dataclasses.replace(_report(), repositories=(_agents("a", 7), _agents("b", 5)))
    lists = {"complete": True, "scannedRepositories": ["a", "b"], "failedRepositories": []}
    envelope = len(publish._encode({**lists, "agents": [], "part": 8, "parts": 8, "resultsId": RID}))
    room = envelope + 3 * _agent_bytes("a")  # Exactly three agents in each part, part fields included.
    monkeypatch.setattr(publish, "MAX_BODY_BYTES", room)
    parts = build_parts(report)
    assert [len(p["agents"]) for p in parts] == [3, 3, 3, 3]
    assert all(len(encode_body(p)) <= room for p in parts)  # The lists and part fields count too.
    assert [a["externalId"] for p in parts for a in p["agents"]] == [f"a:p:{i}" for i in range(7)] + [
        f"b:p:{i}" for i in range(5)
    ]
    monkeypatch.setattr(publish, "MAX_BODY_BYTES", room - 1)  # One byte less: only two fit in each part.
    assert [len(p["agents"]) for p in build_parts(report)] == [2] * 6


def test_results_that_fit_in_one_body_are_one_body_with_no_part_fields(tmp_path: Path) -> None:
    report = dataclasses.replace(_report(), repositories=(_agents("a", 3000), _agents("b", 2000)))
    [body] = build_parts(report)
    assert set(body) == {"complete", "scannedRepositories", "failedRepositories", "agents"}
    [path] = write_all_results(report, [body], tmp_path / "report.json", created_at=WHEN)
    assert path.name == f"results-{SCAN_ID}.json"
    assert json.loads(path.read_text())["version"] == 1


def test_only_agents_over_8_parts_leave_whole_repositories_out(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(publish, "MAX_AGENTS", 2)  # 8 parts of 2: 16 agents in all.
    repos = (_agents("a", 6), _agents("b", 6), _agents("c", 6), _agents("d", 1), _agents("e", 17))
    report = dataclasses.replace(_report(), repositories=repos)
    parts = build_parts(report)
    assert len(parts) == 7 and sum(len(p["agents"]) for p in parts) == 13
    assert len({p["resultsId"] for p in parts}) == 1 and [p["part"] for p in parts] == list(range(1, 8))
    assert parts[0]["scannedRepositories"] == ["a", "b", "d"]  # A later one that fits is still sent.
    assert parts[0]["failedRepositories"] == [
        {"name": "c", "reason": left_out_reason()},
        {"name": "e", "reason": too_many_reason(17)},
    ]
    assert "(8 parts of 2 agents and 8 MiB each)" in left_out_reason()
    assert left_out(report, parts[3]) == (LeftOut("c", 6), LeftOut("e", 17, fits_alone=False))
    assert body_exit_code(parts[0]) == ExitCode.PARTIAL_FAILURE


def test_part_files_are_version_2_named_by_part_and_replace_earlier_results(tmp_path: Path) -> None:
    report = _big_report()
    parts = build_parts(report)
    stale = [tmp_path / f"results-{SCAN_ID}.json", tmp_path / f"results-{SCAN_ID}-part-1-of-3.json"]
    other = [tmp_path / "results-3f2b6c1e-8d4a-4f5b-9c7e-1a2b3c4d5e6f.json", tmp_path / f"results-{SCAN_ID}-notes.json"]
    for path in stale + other:
        path.write_text("{}")
    paths = write_all_results(report, parts, tmp_path / "report.json", created_at=WHEN)
    assert [p.name for p in paths] == [f"results-{SCAN_ID}-part-1-of-2.json", f"results-{SCAN_ID}-part-2-of-2.json"]
    assert not any(path.exists() for path in stale)
    assert all(path.exists() for path in other)  # Only this scan's results files are replaced.
    for path, part in zip(paths, parts, strict=True):
        data = json.loads(path.read_text())
        assert (data["format"], data["version"], data["scanId"]) == ("amp-shadow-scan-results", 2, SCAN_ID)
        assert data["results"] == part
        assert data["summary"]["agents"] == len(part["agents"])
        assert parse_results(data, path) == SavedResults(SCAN_ID, part)


@pytest.mark.parametrize(
    ("change", "problem"),
    [
        ({"part": 3}, "out of range"),
        ({"parts": 9, "part": 9}, "out of range"),
        ({"part": True}, "results.part or results.parts is missing"),
        ({"resultsId": "a b"}, "results.resultsId is missing"),
        ({"resultsId": "x" * 65}, "results.resultsId is missing"),
    ],
)
def test_a_part_file_with_bad_part_fields_is_refused(tmp_path: Path, change: dict[str, object], problem: str) -> None:
    parts = build_parts(_big_report())
    path = write_all_results(_big_report(), parts, tmp_path / "r.json", created_at=WHEN)[0]
    data = json.loads(path.read_text())
    data["results"].update(change)
    with pytest.raises(ReportError, match=problem):
        parse_results(data, path)


def test_a_version_1_file_holding_a_part_is_refused(tmp_path: Path) -> None:
    data = json.loads(_results_file(tmp_path, _report()).read_text())
    data["results"].update({"part": 1, "parts": 2, "resultsId": RID})
    with pytest.raises(ReportError, match="a version 1 file holds a part"):
        parse_results(data, tmp_path / "x.json")


def _pending(n: int) -> Reply:
    return 200, {"scanId": SCAN_ID, "status": "pending", "findingsCount": 0, "partsReceived": n, "partsTotal": 3}


def _three_parts(monkeypatch: pytest.MonkeyPatch) -> list[dict[str, Any]]:
    monkeypatch.setattr(publish, "MAX_AGENTS", 2)
    report = dataclasses.replace(_report(), repositories=(_agents("a", 3), _agents("b", 2)))
    parts = build_parts(report)
    assert len(parts) == 3
    return parts


def test_parts_are_sent_in_order_to_the_parts_path(amp: _Server, monkeypatch: pytest.MonkeyPatch) -> None:
    parts = _three_parts(monkeypatch)
    amp.replies = [_pending(1), _pending(2), (200, {"status": "succeeded", "findingsCount": 5, "partsReceived": 3})]
    result = _publisher(amp).publish_parts(SCAN_ID, parts)
    assert result == publish.PublishResult("succeeded", 5, parts=3, parts_received=3)
    assert [path for path, _, _ in amp.seen] == [PARTS_PATH.format(scan_id=SCAN_ID)] * 3
    assert [body for _, _, body in amp.seen] == parts
    assert all(headers["authorization"] == f"Bearer {TOKEN}" for _, headers, _ in amp.seen)
    assert published_line(result) == "Uploaded to Agent Manager in 3 parts: scan succeeded, 5 agents saved."


def test_a_part_over_the_size_limit_stops_before_any_is_sent(amp: _Server, monkeypatch: pytest.MonkeyPatch) -> None:
    parts = _three_parts(monkeypatch)
    parts[2]["agents"][0]["name"] = "x" * 1000
    monkeypatch.setattr(publish, "MAX_BODY_BYTES", len(encode_body(parts[0])) + 100)
    with pytest.raises(PublishError, match="cannot be uploaded"):
        _publisher(amp).publish_parts(SCAN_ID, parts)
    assert amp.seen == []


def test_a_failed_middle_part_says_which_parts_were_uploaded(amp: _Server, monkeypatch: pytest.MonkeyPatch) -> None:
    parts = _three_parts(monkeypatch)
    amp.replies = [_pending(1), (401, {"message": "invalid token"})]
    with pytest.raises(PublishError) as raised:
        _publisher(amp).publish_parts(SCAN_ID, parts)
    assert str(raised.value).startswith("Part 2 of 3 was not uploaded. Agent Manager refused the scan token (HTTP 401)")
    assert str(raised.value).endswith(" Part 1 of 3 was uploaded.")
    assert (raised.value.sent, raised.value.console_can_upload) == (1, True)
    assert raised.value.exit_code == ExitCode.AUTH_ERROR
    assert len(amp.seen) == 2  # Part 3 was not sent.


def test_a_404_on_the_parts_path_says_agent_manager_is_older(amp: _Server, monkeypatch: pytest.MonkeyPatch) -> None:
    parts = _three_parts(monkeypatch)
    amp.replies = [(404, {"message": "not found"})]
    with pytest.raises(PublishError, match="older than this scanner and not accept results in parts") as raised:
        _publisher(amp).publish_parts(SCAN_ID, parts)
    assert "no source code scan with this ID" in str(raised.value) and "turned off" in str(raised.value)
    assert raised.value.exit_code == ExitCode.CONFIG_ERROR
    assert not raised.value.console_can_upload
    assert str(raised.value).endswith("No part was uploaded.")
    assert len(amp.seen) == 1


def test_a_404_after_a_part_was_taken_is_the_usual_404(amp: _Server, monkeypatch: pytest.MonkeyPatch) -> None:
    parts = _three_parts(monkeypatch)
    amp.replies = [_pending(1), (404, {"message": "not found"})]
    with pytest.raises(PublishError, match="Part 2 of 3 .*has no source code scan with this ID"):
        _publisher(amp).publish_parts(SCAN_ID, parts)


def test_one_body_still_goes_to_the_results_path(amp: _Server) -> None:
    _publisher(amp).publish_parts(SCAN_ID, [build_body(_report(_finding("A")))])
    assert [path for path, _, _ in amp.seen] == [PUBLISH_PATH.format(scan_id=SCAN_ID)]
    assert set(amp.seen[0][2]) == {"complete", "scannedRepositories", "failedRepositories", "agents"}


def _part_files(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> tuple[list[dict[str, Any]], list[Path]]:
    parts = _three_parts(monkeypatch)
    report = dataclasses.replace(_report(), repositories=(_agents("a", 3), _agents("b", 2)))
    return parts, list(write_all_results(report, parts, tmp_path / "report.json", created_at=WHEN))


def test_upload_sends_several_part_files_in_part_order(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    parts, paths = _part_files(tmp_path, monkeypatch)
    amp.replies = [_pending(1), _pending(2), (200, {"status": "succeeded", "findingsCount": 5})]
    assert main(["upload", "--scan-id", SCAN_ID, str(paths[2]), str(paths[0]), str(paths[1])]) == ExitCode.OK
    err = capsys.readouterr().err
    assert err == _plain_http(amp) + "Uploaded to Agent Manager in 3 parts: scan succeeded, 5 agents saved.\n"
    assert [(path, body) for path, _, body in amp.seen] == [(PARTS_PATH.format(scan_id=SCAN_ID), p) for p in parts]


def test_upload_of_a_report_needing_parts_sends_the_parts(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    monkeypatch.setattr(publish, "MAX_AGENTS", 2)
    path = write_report(dataclasses.replace(_report(), repositories=(_agents("a", 3),)), tmp_path / "report.json")
    amp.replies = [_pending(1), (200, {"status": "succeeded", "findingsCount": 3})]
    assert main(["upload", "--scan-id", SCAN_ID, str(path)]) == ExitCode.OK
    parts_path = PARTS_PATH.format(scan_id=SCAN_ID)
    assert [(path, body["part"], body["parts"]) for path, _, body in amp.seen] == [
        (parts_path, 1, 2),
        (parts_path, 2, 2),
    ]
    assert amp.seen[0][2]["resultsId"] == amp.seen[1][2]["resultsId"]


def test_upload_of_part_files_that_fails_names_the_files_left(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    _, paths = _part_files(tmp_path, monkeypatch)
    amp.replies = [_pending(1), (401, {"message": "invalid token"})]
    assert main(["upload", "--scan-id", SCAN_ID, *map(str, paths)]) == ExitCode.AUTH_ERROR
    err = capsys.readouterr().err
    assert "Part 2 of 3 was not uploaded. Agent Manager refused the scan token (HTTP 401)" in err
    assert "Part 1 of 3 was uploaded." in err
    assert err.endswith(
        f"amp-shadow-runner: Upload {paths[1]} and part-3-of-3.json in Agent Manager instead "
        "(Shadow Agent Discovery, Scans, Upload results; select them all at once).\n"
    )


@pytest.mark.parametrize("which", ["results file", "other set", "same part"])
def test_upload_refuses_files_that_do_not_go_together(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str], which: str
) -> None:
    _upload_env(monkeypatch, amp.url)
    _, paths = _part_files(tmp_path, monkeypatch)
    if which == "results file":
        (tmp_path / "one").mkdir()
        extra = _results_file(tmp_path / "one", _report())
        expected = "is a results file: upload it on its own"
    elif which == "other set":
        other = tmp_path / "other"
        other.mkdir()
        report = dataclasses.replace(_report(), repositories=(_agents("a", 3), _agents("c", 2)))
        extra = write_all_results(report, build_parts(report), other / "report.json", created_at=WHEN)[2]
        expected = "is a part of other results than"
    else:
        extra = paths[0]
        expected = "Two of the files are the same part"
    assert main(["upload", "--scan-id", SCAN_ID, *map(str, paths), str(extra)]) == ExitCode.CONFIG_ERROR
    assert expected in capsys.readouterr().err
    assert amp.seen == []


def test_a_409_on_a_part_also_allows_a_part_uploaded_with_other_results(
    amp: _Server, monkeypatch: pytest.MonkeyPatch
) -> None:
    parts = _three_parts(monkeypatch)
    amp.replies = [_pending(1), (409, {"message": "part 2 differs"})]
    with pytest.raises(PublishError) as raised:
        _publisher(amp).publish_parts(SCAN_ID, parts)
    message = str(raised.value)
    assert message.startswith(
        "Part 2 of 3 was not uploaded. Agent Manager did not take this part (HTTP 409): part 2 differs."
    )
    assert "uploaded already with different results while the scan waits for the rest" in message
    assert raised.value.exit_code == ExitCode.RUNTIME_ERROR


def test_a_404_after_a_part_was_taken_in_a_resumed_upload_is_the_usual_404(
    amp: _Server, monkeypatch: pytest.MonkeyPatch
) -> None:
    parts = _three_parts(monkeypatch)
    amp.replies = [_pending(2), (404, {"message": "not found"})]  # Parts 2 and 3 only: part 2 is taken.
    with pytest.raises(PublishError, match="Part 3 of 3 .*has no source code scan with this ID"):
        _publisher(amp).publish_parts(SCAN_ID, parts[1:])


def test_publish_body_refuses_a_part(amp: _Server, monkeypatch: pytest.MonkeyPatch) -> None:
    with pytest.raises(PublishError, match="cannot be uploaded as whole results"):
        _publisher(amp).publish_body(SCAN_ID, _three_parts(monkeypatch)[0])
    assert amp.seen == []


def test_upload_of_one_part_file_goes_to_the_parts_path_and_says_the_scan_waits(
    amp: _Server, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    _upload_env(monkeypatch, amp.url)
    parts, paths = _part_files(tmp_path, monkeypatch)
    amp.replies = [_pending(2)]
    assert main(["upload", "--scan-id", SCAN_ID, str(paths[1])]) == ExitCode.OK
    assert [(path, body) for path, _, body in amp.seen] == [(PARTS_PATH.format(scan_id=SCAN_ID), parts[1])]
    assert capsys.readouterr().err == _plain_http(amp) + (
        "Uploaded 1 part to Agent Manager: it has 2 of 3 parts, and the scan stays pending until the rest are "
        "uploaded.\n"
    )


def test_a_set_of_part_files_that_cannot_be_written_whole_is_removed(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    import amp_shadow_runner.results as results

    parts = _three_parts(monkeypatch)
    report = dataclasses.replace(_report(), repositories=(_agents("a", 3), _agents("b", 2)))
    old = tmp_path / f"results-{SCAN_ID}.json"
    old.write_text("{}")
    real = results.write_results

    def fail_on_part_3(report: Report, body: Any, path: Path, *, created_at: datetime) -> Path:
        if body["part"] == 3:
            raise ReportError("Cannot write the results file (No space left on device).")
        return real(report, body, path, created_at=created_at)

    monkeypatch.setattr(results, "write_results", fail_on_part_3)
    with pytest.raises(ReportError):
        write_all_results(report, parts, tmp_path / "report.json", created_at=WHEN)
    assert sorted(p.name for p in tmp_path.iterdir()) == [old.name]  # The earlier results stay.

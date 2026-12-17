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

"""amp_shadow_runner.results_body: the results body, and the results file that holds it."""

import dataclasses
import json
from datetime import UTC, datetime
from pathlib import Path

import pytest

from amp_shadow_runner import results_body
from amp_shadow_runner.engine.classify import Evidence, Finding, Verdict
from amp_shadow_runner.engine.files import Tag
from amp_shadow_runner.exitcodes import ExitCode
from amp_shadow_runner.report import Report, RepositoryReport, RepositoryStatus
from amp_shadow_runner.results import results_path, write_results
from amp_shadow_runner.results_body import (
    LEFT_OUT_REASON,
    TOO_MANY_REASON,
    LeftOut,
    ResultsError,
    body_exit_code,
    build_body,
    encode_body,
    left_out,
    report_exit_code,
    reviewed_by,
)

SCAN_ID = "0b6b1a52-6f3c-4a8e-9a43-3f0f6c1f8f11"
WHEN = datetime(2026, 11, 19, 10, 0, 0, tzinfo=UTC)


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


def test_evidence_is_cut_to_the_first_50() -> None:
    evidence = build_body(_report(_finding("A", evidence=60)))["agents"][0]["evidence"]
    assert [e["source"] for e in evidence] == [f"src/f{i}.py" for i in range(50)]


def _agents(repo: str, count: int) -> RepositoryReport:
    findings = tuple(dataclasses.replace(_finding("A"), external_id=f"{repo}:p:{i}") for i in range(count))
    return RepositoryReport(repo, RepositoryStatus.SCANNED, findings=findings)


def test_repositories_whose_agents_do_not_fit_are_sent_as_failed() -> None:
    report = dataclasses.replace(
        _report(),
        repositories=(_agents("ai", 400), _agents("kernel", 400), _agents("mastra", 300), _agents("crews", 70)),
    )
    body = build_body(report)
    assert body["scannedRepositories"] == ["ai", "kernel", "crews"]  # A later one that fits is still sent.
    assert body["failedRepositories"] == [{"name": "mastra", "reason": LEFT_OUT_REASON.format(limit=1000)}]
    assert len(body["agents"]) == 870
    assert body["complete"] is True
    assert left_out(report, body) == (LeftOut("mastra", 300),)
    assert body_exit_code(body) == ExitCode.PARTIAL_FAILURE


def test_a_repository_over_the_limit_on_its_own_does_not_stop_the_others() -> None:
    report = dataclasses.replace(_report(), repositories=(_agents("big", 1001), _agents("bot", 2)))
    body = build_body(report)
    assert body["scannedRepositories"] == ["bot"]
    assert body["failedRepositories"] == [{"name": "big", "reason": TOO_MANY_REASON.format(count=1001, limit=1000)}]
    assert len(body["agents"]) == 2
    assert left_out(report, body) == (LeftOut("big", 1001),)


def test_exactly_the_limit_is_sent_whole() -> None:
    report = dataclasses.replace(_report(), repositories=(_agents("a", 600), _agents("b", 400)))
    body = build_body(report)
    assert (body["scannedRepositories"], body["failedRepositories"], len(body["agents"])) == (["a", "b"], [], 1000)
    assert left_out(report, body) == ()


def test_a_repository_that_failed_to_scan_is_not_counted_as_left_out() -> None:
    failed = RepositoryReport("broken", RepositoryStatus.FAILED, reason="could not be downloaded")
    report = _report(_finding("A"), extra=(failed,))
    assert left_out(report, build_body(report)) == ()


def test_too_many_repository_names_is_refused() -> None:
    gone = tuple(RepositoryReport(f"r{i}", RepositoryStatus.GONE) for i in range(5000))
    with pytest.raises(ResultsError, match="5001 scanned repositories"):
        build_body(_report(extra=gone))


def test_a_body_over_the_size_limit_is_refused(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(results_body, "MAX_BODY_BYTES", 100)
    with pytest.raises(ResultsError, match="at most 100") as raised:
        encode_body(build_body(_report(_finding("A"))))
    assert raised.value.exit_code == ExitCode.RUNTIME_ERROR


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


def _results_file(tmp_path: Path, report: Report) -> Path:
    path = results_path(tmp_path / "report.json", report.scan_id)
    return write_results(report, build_body(report), path, created_at=WHEN)


def test_the_results_file_holds_the_results_body(tmp_path: Path) -> None:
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


def test_deploy_attributes_are_in_the_results_only_when_known() -> None:
    deployable: dict[str, object] = {"branch": "main", "projectPath": "/samples/support", "language": "typescript"}
    report = _report(_finding("Known", attributes=deployable), _finding("Unknown"))
    known, unknown = build_body(report)["agents"]
    assert known["attributes"] == {"framework": "crewai", **deployable, "reviewedBy": "rules"}
    assert unknown["attributes"] == {"framework": "crewai", "reviewedBy": "rules"}

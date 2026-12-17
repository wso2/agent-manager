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

"""The body of the results file: a scan's confirmed agents and its repository lists (see ``results``).

The admin uploads the results file in the Agent Manager console, which sends this body to the scan.
Only certain agents are in it: a finding the rules prove (``reviewedBy: "rules"``), or a Not-sure finding
that AI review confirmed, which the review marks with the attribute ``reviewedBy`` ``ai_review``.
Findings in test code are never in it. Each agent carries only allow-listed attributes and its evidence,
with codes prefixed by the provider (``github.``). No source code, prompt or secret is ever in it.

The server's limits are checked first. Evidence past the 50th of an agent is left out (the first 50 are
kept, in the finding's order). When the scanned repositories have more agents than Agent Manager takes in
one scan (MAX_AGENTS), whole repositories are kept in scan order while they fit, and each one that does not
is listed as failed (``LEFT_OUT_REASON``, or ``TOO_MANY_REASON`` for one with more agents than that on its
own), not left out of the lists: Agent Manager keeps the agents it already has of a failed repository,
while a repository missing from a complete list would have its agents marked gone. A body over the list
or size limits is refused (ResultsError).
"""

import json
from collections.abc import Mapping
from dataclasses import dataclass
from typing import Any

from amp_shadow_runner.engine.classify import Finding, Verdict
from amp_shadow_runner.exitcodes import ExitCode
from amp_shadow_runner.report import Report, RepositoryReport, RepositoryStatus

MAX_AGENTS = 1000
MAX_EVIDENCE = 50
MAX_REPOSITORY_NAMES = 5000
MAX_BODY_BYTES = 8 * 1024 * 1024
MAX_REASON_CHARS = 300
"""Agent Manager keeps this many characters of a failed repository's reason."""

REVIEWED_BY_RULES = "rules"
REVIEWED_BY_AI = "ai_review"
"""The ``reviewedBy`` value AI review sets on a Not-sure finding it confirmed."""
RESULT_ATTRIBUTES = frozenset({"framework", "model", "tools", "labels", "branch", "projectPath", "language"})
"""Finding attributes that are in the results, each only when the finding has it; ``reviewedBy`` is added here.
``branch``, ``projectPath`` and ``language`` let Agent Manager prefill deploying the agent."""

_FEWER = "Scan fewer repositories in each platform."
LEFT_OUT_REASON = (
    "Not uploaded: its agents did not fit with those of the other repositories in what Agent Manager takes "
    "in one scan ({limit})."
)
"""The failed reason of a scanned repository whose agents did not fit in the upload with the others."""
TOO_MANY_REASON = "Not uploaded: it has {count} agents, more than Agent Manager takes in one scan ({limit})."
"""The failed reason of a scanned repository with more agents than one upload takes on its own."""


@dataclass(frozen=True)
class LeftOut:
    """A scanned repository whose agents are not in the results, since they did not fit."""

    name: str
    agents: int


class ResultsError(Exception):
    """The results are over Agent Manager's limits or cannot be written as JSON. The message is safe to show."""

    exit_code: ExitCode = ExitCode.RUNTIME_ERROR


def reviewed_by(finding: Finding) -> str | None:
    """Who confirmed ``finding`` (its ``reviewedBy``), or None when it is not in the results.

    A proven finding is confirmed by the rules. A Not-sure finding is in the results only when AI review set
    ``reviewedBy`` to ``ai_review`` on it. Test findings are never in the results.
    """
    if finding.tag == "test":
        return None
    if finding.verdict == Verdict.PROVEN:
        return REVIEWED_BY_RULES
    value = finding.attributes.get("reviewedBy")
    return REVIEWED_BY_AI if value == REVIEWED_BY_AI else None


def build_body(report: Report) -> dict[str, Any]:
    """The results body for ``report``. A scanned repository whose agents do not fit in MAX_AGENTS with those
    of the repositories before it is listed as failed (see the module docstring). Raises ResultsError when
    the body is over the server's other limits."""
    scanned: list[str] = []
    failed: list[dict[str, str]] = []
    agents: list[dict[str, Any]] = []
    for repo in report.repositories:
        if repo.status == RepositoryStatus.FAILED:
            failed.append({"name": repo.name, "reason": _reason(repo.reason)})
        if repo.status == RepositoryStatus.GONE:
            scanned.append(repo.name)  # A gone repository counts as scanned, with no agents.
        if repo.status != RepositoryStatus.SCANNED:
            continue
        found = _confirmed_agents(repo, report.provider)
        if len(found) > MAX_AGENTS:
            reason = TOO_MANY_REASON.format(count=len(found), limit=MAX_AGENTS)
            failed.append({"name": repo.name, "reason": reason})
            continue
        if len(agents) + len(found) > MAX_AGENTS:
            failed.append({"name": repo.name, "reason": LEFT_OUT_REASON.format(limit=MAX_AGENTS)})
            continue
        scanned.append(repo.name)
        agents.extend(found)
    for noun, names in (("scanned", scanned), ("failed", failed)):
        if len(names) > MAX_REPOSITORY_NAMES:
            raise ResultsError(
                f"The scan has {len(names)} {noun} repositories, and Agent Manager takes at most "
                f"{MAX_REPOSITORY_NAMES}, so the results cannot be uploaded. {_FEWER}"
            )
    return {"complete": report.complete, "scannedRepositories": scanned, "failedRepositories": failed, "agents": agents}


def encode_body(body: Mapping[str, Any]) -> bytes:
    """``body`` as UTF-8 JSON. Raises ResultsError when it is over 8 MiB or unencodable."""
    try:
        data = json.dumps(body, ensure_ascii=False, allow_nan=False).encode("utf-8")
    except (TypeError, ValueError):  # UnicodeEncodeError (a lone surrogate) is a ValueError.
        raise ResultsError("The results cannot be written as JSON, so they cannot be uploaded.") from None
    if len(data) > MAX_BODY_BYTES:
        raise ResultsError(
            f"The results are {len(data)} bytes, and Agent Manager takes at most {MAX_BODY_BYTES}, "
            f"so they cannot be uploaded. {_FEWER}"
        )
    return data


def report_exit_code(report: Report) -> ExitCode:
    """OK when every repository was scanned and the list was complete, else PARTIAL_FAILURE.

    Also PARTIAL_FAILURE when every repository failed: the results were still saved (and Agent Manager marks
    the scan failed once they arrive), so the command finished, but not its work.
    """
    if not report.complete or any(r.status == RepositoryStatus.FAILED for r in report.repositories):
        return ExitCode.PARTIAL_FAILURE
    return ExitCode.OK


def _confirmed_agents(repo: RepositoryReport, provider: str) -> list[dict[str, Any]]:
    """The agents of a scanned repository that are in the results."""
    return [
        _agent(finding, confirmed, provider)
        for finding in repo.findings
        # Agent Manager refuses an agent without evidence.
        if (confirmed := reviewed_by(finding)) is not None and finding.evidence
    ]


def left_out(report: Report, body: Mapping[str, Any]) -> tuple[LeftOut, ...]:
    """The repositories ``report`` scanned that ``body`` lists as failed: only one whose agents did not fit is
    (``build_body``), since a repository that could not be scanned is not scanned."""
    names = {f["name"] for f in body["failedRepositories"]}
    return tuple(
        LeftOut(r.name, len(_confirmed_agents(r, report.provider)))
        for r in report.repositories
        if r.status == RepositoryStatus.SCANNED and r.name in names
    )


def body_exit_code(body: Mapping[str, Any]) -> ExitCode:
    """``report_exit_code`` for a results body: PARTIAL_FAILURE when it is incomplete or names a failed repository."""
    if body.get("complete") is not True or body.get("failedRepositories"):
        return ExitCode.PARTIAL_FAILURE
    return ExitCode.OK


def _agent(finding: Finding, confirmed: str, provider: str) -> dict[str, Any]:
    attributes = {k: v for k, v in finding.attributes.items() if k in RESULT_ATTRIBUTES}
    attributes["reviewedBy"] = confirmed
    return {
        "externalId": finding.external_id,
        "name": finding.name,
        "repository": finding.repository,
        "attributes": attributes,
        "evidence": [
            {"code": f"{provider}.{e.code}", "source": e.source, "observed": dict(e.observed)}
            for e in finding.evidence[:MAX_EVIDENCE]
        ],
    }


def _reason(reason: str | None) -> str:
    """A failed repository's reason, printable, whitespace collapsed, at most MAX_REASON_CHARS characters."""
    text = " ".join("".join(c if c.isprintable() else " " for c in reason or "").split()) or "could not be scanned"
    return text if len(text) <= MAX_REASON_CHARS else text[: MAX_REASON_CHARS - 3] + "..."

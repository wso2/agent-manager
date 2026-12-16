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

"""Publish a scan's confirmed agents to Agent Manager (``POST .../shadow-agent-publisher/scans/{id}/results``,
or ``.../result-parts`` for results in parts).

Only certain agents are published: a finding the rules prove (``reviewedBy: "rules"``), or a Not-sure finding
that AI review confirmed, which the review marks with the attribute ``reviewedBy`` ``ai_review``.
Findings in test code are never published. Each agent carries only allow-listed
attributes and its evidence, with codes prefixed by the provider (``github.``). No
source code, prompt or secret is ever sent.

The bodies (``build_parts``) are also what the results files hold (see ``results``), so the files and a direct
upload always send the same thing. The server's limits are checked first. Evidence past the 10th of an
agent is left out (the first 10 are kept, in the finding's order). One body holds at most MAX_AGENTS agents
and MAX_BODY_BYTES. When the agents fit in one body, it is the only one, with no part fields, sent to
``.../results``. Otherwise the agents are split, in scan order, into up to MAX_PARTS parts, each a body of
its own that also meets every limit: the same repository lists and ``complete`` in each, that part's
agents, and ``part``, ``parts`` and ``resultsId`` (derived from their content, so the same report always gives identical parts). One
repository's agents may span parts. Parts go to ``.../result-parts``, in order; an older Agent Manager
answers 404 there, and never gets a part on ``.../results``, where it would take part 1 as the whole results.

Only when the agents do not fit in MAX_PARTS parts are whole repositories kept in scan order while they fit,
and each one that does not is sent as failed (``LEFT_OUT_REASON``, or ``TOO_MANY_REASON`` or
``TOO_LARGE_REASON`` for one that does not fit on its own), not left out of the lists:
Agent Manager keeps the agents it already has of a failed repository, while a repository missing from a
complete list would have its agents marked gone. A body over the list or size limits is refused.

Exit codes: an expired or refused token is AUTH_ERROR; a scan that is not a source code scan of the token's
organization, source code scans turned off, or an Agent Manager that does not take parts (404), is
CONFIG_ERROR; a scan no longer waiting for results (409), a body over the limits, an invalid body (400, 413),
a server error or a network failure is RUNTIME_ERROR. The token never appears in a message. Messages say what
went wrong, not what to do next: the caller adds that (``PublishError.console_can_upload``, and
``PublishError.sent`` for the parts already uploaded).
"""

import hashlib
import json
import time
from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass, replace
from datetime import datetime
from typing import Any, TypeGuard
from urllib.parse import quote

from amp_shadow_runner.engine.classify import Finding, Verdict
from amp_shadow_runner.exitcodes import ExitCode
from amp_shadow_runner.httpclient import HttpClient, HttpError
from amp_shadow_runner.report import Report, RepositoryReport, RepositoryStatus

PUBLISH_PATH = "/api/v1/shadow-agent-publisher/scans/{scan_id}/results"
PARTS_PATH = "/api/v1/shadow-agent-publisher/scans/{scan_id}/result-parts"
"""Where each part of results in parts goes. Never PUBLISH_PATH: an older Agent Manager would ignore the part
fields there and complete the scan with part 1."""
MAX_AGENTS = 5000
"""The most agents in one body (one part)."""
MAX_PARTS = 8
"""The most parts in one scan's results."""
MAX_EVIDENCE = 10
MAX_REPOSITORY_NAMES = 5000
MAX_BODY_BYTES = 8 * 1024 * 1024
"""The most bytes of one body (one part), as sent."""
MAX_BODY_LABEL = "8 MiB"
"""MAX_BODY_BYTES as messages state it."""
MAX_REASON_CHARS = 300
"""Agent Manager keeps this many characters of a failed repository's reason."""
PUBLISH_TIMEOUT = 300.0
"""Seconds to wait for each read of the publish's answer: Agent Manager may take up to 5 minutes to save up to
5000 agents. Waiting less would give up on a save that still commits, and the retry would only find it done."""
PUBLISH_DEADLINE = 360.0
"""Seconds one attempt of the publish may take in all, the body's upload included."""

REVIEWED_BY_RULES = "rules"
REVIEWED_BY_AI = "ai_review"
"""The ``reviewedBy`` value AI review sets on a Not-sure finding it confirmed."""
PUBLISHED_ATTRIBUTES = frozenset({"framework", "model", "tools", "labels", "branch", "projectPath", "language"})
"""Finding attributes that are published, each only when the finding has it; ``reviewedBy`` is added here.
``branch``, ``projectPath`` and ``language`` let Agent Manager prefill deploying the agent."""
PART_FIELDS = ("part", "parts", "resultsId")
"""The fields a part adds to the body."""

_FEWER = "Scan fewer repositories in each platform."
LEFT_OUT_REASON = (
    "Not uploaded: its agents did not fit with those of the other repositories in what Agent Manager takes "
    "in one scan ({limits})."
)
"""The failed reason of a scanned repository whose agents did not fit in the upload with the others."""
TOO_MANY_REASON = "Not uploaded: it has {count:,} agents, more than Agent Manager takes in one scan ({limits})."
"""The failed reason of a scanned repository with more agents than one upload takes on its own."""
TOO_LARGE_REASON = "Not uploaded: its agents are larger than Agent Manager takes in one scan ({limits})."
"""The failed reason of a scanned repository whose agents are over the size limit on their own."""


def scan_limits() -> str:
    """What Agent Manager takes in one scan, as messages state it: ``8 parts of 5,000 agents and 8 MiB each``."""
    return f"{MAX_PARTS} parts of {MAX_AGENTS:,} agents and {MAX_BODY_LABEL} each"


def left_out_reason() -> str:
    return LEFT_OUT_REASON.format(limits=scan_limits())


def too_many_reason(count: int) -> str:
    return TOO_MANY_REASON.format(count=count, limits=scan_limits())


def too_large_reason() -> str:
    return TOO_LARGE_REASON.format(limits=scan_limits())


@dataclass(frozen=True)
class LeftOut:
    """A scanned repository whose agents are not in the results, since they did not fit."""

    name: str
    agents: int
    fits_alone: bool = True
    """False when its agents do not fit in any scan (``TOO_MANY_REASON`` or ``TOO_LARGE_REASON``)."""


class PublishError(Exception):
    """Publishing failed or was refused. The message is safe to show.

    ``console_can_upload`` is True when uploading the results file in the Agent Manager console, signed in
    as yourself, may still work: the token expired or was refused, or Agent Manager could not be reached.
    ``sent`` is how many of the parts given were uploaded before the one that failed (0 for one body).
    """

    exit_code: ExitCode
    console_can_upload: bool
    sent: int

    def __init__(
        self,
        message: str,
        exit_code: ExitCode = ExitCode.RUNTIME_ERROR,
        *,
        console_can_upload: bool = False,
        sent: int = 0,
    ) -> None:
        super().__init__(message)
        self.exit_code = exit_code
        self.console_can_upload = console_can_upload
        self.sent = sent


@dataclass(frozen=True)
class PublishResult:
    """What Agent Manager answered (to the last part, for results in parts)."""

    status: str
    """The scan's new status, such as ``succeeded``, ``partial`` or ``failed`` (``pending`` until the last part)."""
    findings_count: int
    """The agents Agent Manager saved."""
    parts: int = 1
    """The parts uploaded."""
    parts_received: int | None = None
    """How many parts of these results Agent Manager has, from its answer to the last part."""
    parts_total: int | None = None
    """How many parts these results have, from the same answer."""

    @property
    def parts_missing(self) -> bool:
        """True when Agent Manager said it does not have every part yet: the scan waits for the rest."""
        return (
            self.parts_received is not None and self.parts_total is not None and self.parts_received < self.parts_total
        )


def reviewed_by(finding: Finding) -> str | None:
    """Who confirmed ``finding`` (its ``reviewedBy``), or None when it is not published.

    A proven finding is confirmed by the rules. A Not-sure finding is published only when AI review set
    ``reviewedBy`` to ``ai_review`` on it. Test findings are never published.
    """
    if finding.tag == "test":
        return None
    if finding.verdict == Verdict.PROVEN:
        return REVIEWED_BY_RULES
    value = finding.attributes.get("reviewedBy")
    return REVIEWED_BY_AI if value == REVIEWED_BY_AI else None


def is_part(body: Mapping[str, Any]) -> bool:
    """True when ``body`` is one part of results in parts."""
    return "part" in body


RESULTS_ID_CHARS = 32
"""The length of a ``resultsId``: hex digits of a SHA-256."""


def results_id(content: Mapping[str, Any]) -> str:
    """The ``resultsId`` of parts with this ``content`` (the lists and every part's agents, without part fields):
    the first RESULTS_ID_CHARS hex digits of its SHA-256, so the same report always gives the same parts."""
    canonical = json.dumps(content, ensure_ascii=False, allow_nan=False, sort_keys=True, separators=(",", ":"))
    return hashlib.sha256(canonical.encode("utf-8")).hexdigest()[:RESULTS_ID_CHARS]


_ID_PLACEHOLDER = "0" * RESULTS_ID_CHARS
"""Stands for the ``resultsId`` while the parts' room is counted: every ID has this length."""


def build_parts(report: Report) -> list[dict[str, Any]]:
    """The publish request bodies for ``report``: one, with no part fields, when everything fits in one body;
    else up to MAX_PARTS parts, whose ``resultsId`` is derived from their content (``results_id``), so building
    again from the same report gives identical parts. Only when the agents do not fit in MAX_PARTS parts is a
    scanned repository whose agents do not fit with those of the repositories before it sent as failed (see
    the module docstring). Raises PublishError when the bodies are over the server's other limits."""
    found = {r.name: _publishable(r, report.provider) for r in report.repositories if r.status == _SCANNED}
    sizes = {name: [len(_encode(agent)) + _SEPARATOR_BYTES for agent in agents] for name, agents in found.items()}
    scanned: list[str] = []
    failed: list[dict[str, str]] = []
    for repo in report.repositories:
        if repo.status == RepositoryStatus.FAILED:
            failed.append({"name": repo.name, "reason": _reason(repo.reason)})
        elif repo.status in (RepositoryStatus.GONE, _SCANNED):  # A gone repository counts as scanned, no agents.
            scanned.append(repo.name)
    every = [agent for agents in found.values() for agent in agents]
    every_size = [size for each in sizes.values() for size in each]
    bodies = _assemble(report.complete, scanned, failed, every, every_size)
    if bodies is None:  # Not in MAX_PARTS parts: leave whole repositories out.
        scanned, failed, kept = _leave_out(report, found, sizes)
        kept_agents = [agent for name in kept for agent in found[name]]
        kept_sizes = [size for name in kept for size in sizes[name]]
        bodies = _assemble(report.complete, scanned, failed, kept_agents, kept_sizes)
        assert bodies is not None, "what _leave_out keeps fits, since the lists are no longer than it allowed for"
    for noun, names in (("scanned", scanned), ("failed", failed)):
        if len(names) > MAX_REPOSITORY_NAMES:
            raise PublishError(
                f"The scan has {len(names)} {noun} repositories, and Agent Manager takes at most "
                f"{MAX_REPOSITORY_NAMES}, so the results cannot be uploaded. {_FEWER}"
            )
    return bodies


_SCANNED = RepositoryStatus.SCANNED
_SEPARATOR_BYTES = len(", ")
"""What ``json.dumps`` writes between two list items."""


@dataclass(frozen=True)
class _Fill:
    """Agents placed in parts in order, each part holding at most MAX_AGENTS agents and ``budget`` bytes of
    them: how many parts are started, and how full the last one is."""

    budget: int
    parts: int = 0
    count: int = 0
    used: int = 0

    def add(self, size: int) -> "_Fill | None":
        """With one more agent of ``size`` bytes (its separator included), or None when it fits in no part."""
        if size > self.budget:
            return None
        if self.parts == 0 or self.count >= MAX_AGENTS or self.used + size > self.budget:
            return replace(self, parts=self.parts + 1, count=1, used=size)
        return replace(self, count=self.count + 1, used=self.used + size)

    def add_all(self, sizes: Sequence[int]) -> "_Fill | None":
        """With all of ``sizes`` placed, or None when they do not fit in MAX_PARTS parts."""
        fill = self
        for size in sizes:
            placed = fill.add(size)
            if placed is None or placed.parts > MAX_PARTS:
                return None
            fill = placed
        return fill


def _assemble(
    complete: bool,
    scanned: list[str],
    failed: list[dict[str, str]],
    agents: list[dict[str, Any]],
    sizes: list[int],
) -> list[dict[str, Any]] | None:
    """The bodies for these lists and agents: one body when it fits (or has no agents, for ``encode_body`` to
    refuse), else the parts; None when the agents do not fit in MAX_PARTS parts."""
    body: dict[str, Any] = {"complete": complete, "scannedRepositories": scanned, "failedRepositories": failed}
    room = MAX_BODY_BYTES - len(_encode({**body, "agents": []}))
    if not agents or (len(agents) <= MAX_AGENTS and sum(sizes) <= room):
        return [{**body, "agents": agents}]
    fields = {"part": MAX_PARTS, "parts": MAX_PARTS, "resultsId": _ID_PLACEHOLDER}
    fill = _Fill(MAX_BODY_BYTES - len(_encode({**body, "agents": [], **fields})))
    chunks: list[list[dict[str, Any]]] = []
    for agent, size in zip(agents, sizes, strict=True):
        placed = fill.add(size)
        if placed is None or placed.parts > MAX_PARTS:
            return None
        if placed.parts != fill.parts:
            chunks.append([])
        chunks[-1].append(agent)
        fill = placed
    rid = results_id({**body, "agents": agents})
    return [
        {**body, "agents": chunk, "part": n, "parts": len(chunks), "resultsId": rid}
        for n, chunk in enumerate(chunks, 1)
    ]


def _leave_out(
    report: Report, found: Mapping[str, list[dict[str, Any]]], sizes: Mapping[str, list[int]]
) -> tuple[list[str], list[dict[str, str]], list[str]]:
    """The repository lists when whole repositories are left out, and the scanned repositories kept, in scan
    order. Each part's room is counted with every repository as its longest entry (``_most_other_bytes``)."""
    scanned: list[str] = []
    failed: list[dict[str, str]] = []
    kept: list[str] = []
    envelope = _envelope_bytes()
    fill = _Fill(MAX_BODY_BYTES - _most_other_bytes(report))
    for repo in report.repositories:
        if repo.status == RepositoryStatus.FAILED:
            failed.append({"name": repo.name, "reason": _reason(repo.reason)})
        if repo.status == RepositoryStatus.GONE:
            scanned.append(repo.name)
        if repo.status != _SCANNED:
            continue
        count, each = len(found[repo.name]), sizes[repo.name]
        if count > MAX_PARTS * MAX_AGENTS:
            failed.append({"name": repo.name, "reason": too_many_reason(count)})
        elif _Fill(MAX_BODY_BYTES - envelope - _entry_bytes(repo)).add_all(each) is None:  # Not even alone.
            failed.append({"name": repo.name, "reason": too_large_reason()})
        elif (more := fill.add_all(each)) is not None:
            fill = more
            scanned.append(repo.name)
            kept.append(repo.name)
        else:
            failed.append({"name": repo.name, "reason": left_out_reason()})
    return scanned, failed, kept


def _most_other_bytes(report: Report) -> int:
    """At most how many bytes of a part for ``report`` are not its agents: the envelope with the part fields,
    and each repository as the longer of the two entries it may get."""
    return _envelope_bytes() + sum(_entry_bytes(repo) for repo in report.repositories)


def _envelope_bytes() -> int:
    """The bytes of a part with empty lists."""
    empty = {"complete": False, "scannedRepositories": [], "failedRepositories": [], "agents": []}
    return len(_encode({**empty, "part": MAX_PARTS, "parts": MAX_PARTS, "resultsId": _ID_PLACEHOLDER}))


def _entry_bytes(repo: RepositoryReport) -> int:
    """At most how many bytes ``repo`` takes in the body's lists, its separator included: as a failed entry
    with the longest reason it can have, which is longer than its name in ``scannedRepositories``."""
    longest = max(left_out_reason(), too_many_reason(10**12), too_large_reason(), key=len)
    reason = _reason(repo.reason) if repo.status == RepositoryStatus.FAILED else longest
    return len(_encode({"name": repo.name, "reason": reason})) + _SEPARATOR_BYTES


def _encode(value: Any) -> bytes:
    """``value`` as UTF-8 JSON, as the HTTP client sends it. Raises PublishError when it is unencodable."""
    try:
        return json.dumps(value, ensure_ascii=False, allow_nan=False).encode("utf-8")
    except (TypeError, ValueError):  # UnicodeEncodeError (a lone surrogate) is a ValueError.
        raise PublishError("The results cannot be written as JSON, so they cannot be uploaded.") from None


def encode_body(body: Mapping[str, Any]) -> bytes:
    """``body`` as the UTF-8 JSON the HTTP client sends. Raises PublishError when it is over 8 MiB or unencodable."""
    data = _encode(body)
    if len(data) > MAX_BODY_BYTES:
        raise PublishError(
            f"The results are {len(data)} bytes, and Agent Manager takes at most {MAX_BODY_BYTES}, "
            f"so they cannot be uploaded. {_FEWER}"
        )
    return data


class Publisher:
    """Publishes a report to one scan with the scan token, sent only as ``Authorization: Bearer``."""

    def __init__(
        self,
        amp_url: str,
        token: str,
        *,
        expires_at: datetime | None = None,
        http: HttpClient | None = None,
        now: Callable[[], float] = time.time,
    ) -> None:
        self._amp_url = amp_url.rstrip("/")
        self._token = token
        self._expires_at = expires_at
        self._http = HttpClient(timeout=PUBLISH_TIMEOUT, deadline=PUBLISH_DEADLINE) if http is None else http
        self._now = now

    def __repr__(self) -> str:
        return f"Publisher({self._amp_url!r})"  # Never the token.

    def publish(self, report: Report) -> PublishResult:
        """Send ``report``'s confirmed agents and repository lists. Raises PublishError."""
        return self.publish_parts(report.scan_id, build_parts(report))

    def publish_body(self, scan_id: str, body: Mapping[str, Any]) -> PublishResult:
        """Send one whole ``body`` (no part fields) to scan ``scan_id``. Raises PublishError, also for a part, which
        must never reach PUBLISH_PATH."""
        if is_part(body):
            raise PublishError("A part of results in parts cannot be uploaded as whole results.")
        encode_body(body)  # The size check; the client encodes it again the same way.
        return self._send(PUBLISH_PATH, scan_id, body)

    def publish_parts(self, scan_id: str, bodies: Sequence[Mapping[str, Any]]) -> PublishResult:
        """Send ``bodies`` (from ``build_parts``, or the results files' ``results``) to scan ``scan_id``: one
        whole body as ``publish_body`` does, else each part to PARTS_PATH, in order. Every body is checked
        before the first is sent. A part that fails stops the rest: the PublishError says which parts were
        uploaded, and its ``sent`` counts them."""
        if len(bodies) == 1 and not is_part(bodies[0]):
            return self.publish_body(scan_id, bodies[0])
        for body in bodies:
            encode_body(body)
        result: PublishResult | None = None
        for index, body in enumerate(bodies):
            try:
                result = self._send(PARTS_PATH, scan_id, body, none_taken=result is None)
            except PublishError as exc:
                raise _part_error(exc, bodies, index) from None
        assert result is not None
        return replace(result, parts=len(bodies))

    def _send(self, path: str, scan_id: str, body: Mapping[str, Any], *, none_taken: bool = False) -> PublishResult:
        """POST ``body``. ``none_taken``: a part, with no part of this upload accepted yet."""
        if self._expires_at is not None and self._now() >= self._expires_at.timestamp():
            raise PublishError("The scan token has expired.", ExitCode.AUTH_ERROR, console_can_upload=True)
        url = self._amp_url + path.format(scan_id=quote(scan_id, safe=""))
        try:
            # Retried on 408, 5xx and network errors: a repeat of the same body after a lost answer gets the saved
            # outcome (200), never saved twice (an older Agent Manager refuses it, 409).
            response = self._http.post_json(url, body, headers={"Authorization": f"Bearer {self._token}"}, retry=True)
        except HttpError as exc:
            raise _error(exc, part=path == PARTS_PATH, none_taken=none_taken) from None
        data = response.data if isinstance(response.data, dict) else {}
        status, count = data.get("status"), data.get("findingsCount")
        if not isinstance(status, str) or not _is_count(count):
            raise PublishError("Agent Manager sent an unexpected answer to the upload.")
        received, total = data.get("partsReceived"), data.get("partsTotal")
        return PublishResult(
            "".join(c for c in status if c.isprintable())[:40],
            count,
            parts_received=received if _is_count(received) else None,
            parts_total=total if _is_count(total) else None,
        )


def _is_count(value: object) -> TypeGuard[int]:
    return isinstance(value, int) and not isinstance(value, bool) and value >= 0


def _part_error(exc: PublishError, bodies: Sequence[Mapping[str, Any]], index: int) -> PublishError:
    """``exc``, which stopped the upload of ``bodies[index]``, saying which parts were uploaded."""
    total = bodies[index].get("parts")
    message = f"Part {bodies[index].get('part')} of {total} was not uploaded. {exc}"
    done = [str(body.get("part")) for body in bodies[:index]]
    if done:
        message += f" {'Part' if len(done) == 1 else 'Parts'} {_and(done)} of {total} " + (
            "was uploaded." if len(done) == 1 else "were uploaded."
        )
    else:
        message += " No part was uploaded."
    return PublishError(message, exc.exit_code, console_can_upload=exc.console_can_upload, sent=index)


def _and(items: Sequence[str]) -> str:
    """``1``, ``1 and 2``, ``1, 2 and 3``."""
    return items[0] if len(items) == 1 else ", ".join(items[:-1]) + " and " + items[-1]


def published_line(result: PublishResult) -> str:
    """The line printed after a successful upload."""
    if result.parts_missing:
        sent = "1 part" if result.parts == 1 else f"{result.parts} parts"
        return (
            f"Uploaded {sent} to Agent Manager: it has {result.parts_received} of {result.parts_total} parts, "
            "and the scan stays pending until the rest are uploaded."
        )
    agents = "1 agent" if result.findings_count == 1 else f"{result.findings_count:,} agents"
    parts = f" in {result.parts} parts" if result.parts > 1 else ""
    return f"Uploaded to Agent Manager{parts}: scan {result.status}, {agents} saved."


def report_exit_code(report: Report) -> ExitCode:
    """OK when every repository was scanned and the list was complete, else PARTIAL_FAILURE.

    Also PARTIAL_FAILURE when every repository failed: the results were still saved (and Agent Manager marks
    the scan failed once they arrive), so the command finished, but not its work.
    """
    if not report.complete or any(r.status == RepositoryStatus.FAILED for r in report.repositories):
        return ExitCode.PARTIAL_FAILURE
    return ExitCode.OK


def _publishable(repo: RepositoryReport, provider: str) -> list[dict[str, Any]]:
    """The agents of a scanned repository that are published."""
    return [
        _agent(finding, confirmed, provider)
        for finding in repo.findings
        # Agent Manager refuses an agent without evidence.
        if (confirmed := reviewed_by(finding)) is not None and finding.evidence
    ]


def left_out(report: Report, body: Mapping[str, Any]) -> tuple[LeftOut, ...]:
    """The repositories ``report`` scanned that ``body`` (any of its parts: they share the lists) sends as
    failed: only one whose agents did not fit is (``build_parts``), since a repository that could not be scanned
    is not scanned."""
    reasons = {f["name"]: f["reason"] for f in body["failedRepositories"]}
    fits = left_out_reason()
    return tuple(
        LeftOut(r.name, len(_publishable(r, report.provider)), fits_alone=reasons[r.name] == fits)
        for r in report.repositories
        if r.status == RepositoryStatus.SCANNED and r.name in reasons
    )


def body_exit_code(body: Mapping[str, Any]) -> ExitCode:
    """``report_exit_code`` for a publish body: PARTIAL_FAILURE when it is incomplete or names a failed repository."""
    if body.get("complete") is not True or body.get("failedRepositories"):
        return ExitCode.PARTIAL_FAILURE
    return ExitCode.OK


def _agent(finding: Finding, confirmed: str, provider: str) -> dict[str, Any]:
    attributes = {k: v for k, v in finding.attributes.items() if k in PUBLISHED_ATTRIBUTES}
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


TOKEN_EXPIRED_409 = "the scan token of this scan has expired"
"""Part of Agent Manager's 409 message for a scan older than a scan token lives: the console can still upload."""


def _error(exc: HttpError, *, part: bool = False, none_taken: bool = False) -> PublishError:
    """``exc`` as a PublishError. ``part``: the request was a part, sent to PARTS_PATH. ``none_taken``: no part
    of this upload was accepted yet, so a 404 may come from an older Agent Manager, which has no PARTS_PATH."""
    said = f" Agent Manager said: {exc.server_message}" if exc.server_message else ""
    status = exc.status
    if status in (401, 403):
        return PublishError(
            f"Agent Manager refused the scan token (HTTP {status}): it has expired, or it is not this scan's token.",
            ExitCode.AUTH_ERROR,
            console_can_upload=True,
        )
    if status == 404 and part and none_taken:
        return PublishError(
            "Agent Manager answered HTTP 404 to results in parts: it may be older than this scanner and not "
            "accept results in parts, have no source code scan with this ID for the token's organization, or "
            "have source code scans turned off. Update Agent Manager, or scan fewer repositories in each "
            "platform so the results fit in one file; otherwise check AMP_URL and the scan ID.",
            ExitCode.CONFIG_ERROR,
        )
    if status == 404:
        return PublishError(
            "Agent Manager has no source code scan with this ID for the token's organization, or source code "
            "scans are turned off on this Agent Manager (HTTP 404). Check AMP_URL and the scan ID.",
            ExitCode.CONFIG_ERROR,
        )
    if status == 409 and TOKEN_EXPIRED_409 in (exc.server_message or ""):
        return PublishError(
            "Agent Manager says this scan's scan token has expired (HTTP 409).", console_can_upload=True
        )
    # A 409 leads with Agent Manager's own reason: it is not always the scan's state (the organization may
    # store as many agents as it can, for example).
    reason = f": {exc.server_message.rstrip('.')}" if exc.server_message else ""
    if status == 409 and part:
        return PublishError(
            f"Agent Manager did not take this part (HTTP 409){reason}. The scan may no longer be waiting for "
            "results (it already has results, it was cancelled, its platform was deleted, or a newer scan of "
            "this platform uploaded first), or this part may have been uploaded already with different results "
            "while the scan waits for the rest."
        )
    if status == 409:
        return PublishError(
            f"Agent Manager did not take the results (HTTP 409){reason}. The scan may no longer be waiting for "
            "results: it already has results, it was cancelled, its platform was deleted, or a newer scan of "
            "this platform uploaded first. If an earlier attempt reached Agent Manager, the results are already "
            "saved there."
        )
    if status in (400, 413):
        return PublishError(f"Agent Manager refused the results (HTTP {status}).{said}")
    return PublishError(f"Could not upload the results ({exc}).", console_can_upload=True)

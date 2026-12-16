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

"""The results file, ``/out/results-<scanId>.json``: what Agent Manager receives, saved for upload.

Every scan writes it next to the report, also when no agent was found. The user uploads it in the Agent
Manager console (Shadow Agent Discovery, Scans, Upload results), or the runner uploads it directly with a
scan token. ``results`` is exactly the body ``publish.Publisher`` sends (``publish.build_parts``): confirmed
agents and the repository lists, no Not-sure findings, review reasons, code or secrets. ``summary`` is for
display only; Agent Manager never trusts it::

    {"format": "amp-shadow-scan-results", "version": 1, "scanId": "<uuid>", "createdAt": "<RFC 3339 UTC>",
     "summary": {"organization": "acme", "repositoriesScanned": 12, "repositoriesFailed": 1, "agents": 7},
     "results": {"complete": true, "scannedRepositories": [...], "failedRepositories": [...], "agents": [...]}}

When the results are in N parts (``publish.MAX_PARTS`` at most), each part is a file of its own,
``results-<scanId>-part-<n>-of-<N>.json``, with ``"version": 2`` and that part's body (with ``part``, ``parts``
and ``resultsId``) as ``results``; ``summary.agents`` counts that part's agents. No ``results-<scanId>.json``
is written then. Writing the files of a scan removes the earlier results files of the same scan ID in that
folder, so a folder never holds two sets, and a set that cannot be written whole is removed.

Each file is written atomically, like the report.
"""

import contextlib
import json
import re
from collections.abc import Mapping, Sequence
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path
from typing import Any, cast

from amp_shadow_runner.publish import MAX_PARTS, is_part
from amp_shadow_runner.report import Report, ReportError, write_text_atomically

RESULTS_FORMAT = "amp-shadow-scan-results"
RESULTS_VERSION = 1
PARTS_VERSION = 2
"""The version of a results file that holds one part."""
CONSOLE_PLACE = "Shadow Agent Discovery, Scans, Upload results"
"""Where the console takes a results file."""


@dataclass(frozen=True)
class SavedResults:
    """A results file read back: its scan and the body to send."""

    scan_id: str
    body: dict[str, Any]


def results_path(report_path: Path, scan_id: str) -> Path:
    """The results file next to ``report_path``: ``results-<scan id in lowercase>.json``."""
    return report_path.parent / f"results-{scan_id.lower()}.json"


def part_path(report_path: Path, scan_id: str, part: int, parts: int) -> Path:
    """The file of part ``part`` of ``parts`` next to ``report_path``: ``results-<scan id>-part-<n>-of-<N>.json``."""
    return report_path.parent / f"results-{scan_id.lower()}-part-{part}-of-{parts}.json"


def results_paths(report_path: Path, scan_id: str, bodies: Sequence[Mapping[str, Any]]) -> tuple[Path, ...]:
    """The files for ``bodies`` (from ``publish.build_parts``) next to ``report_path``."""
    if len(bodies) == 1 and not is_part(bodies[0]):
        return (results_path(report_path, scan_id),)
    return tuple(part_path(report_path, scan_id, body["part"], body["parts"]) for body in bodies)


def files_label(names: Sequence[str], ellipsis: str = "…") -> str:
    """``names`` in short: ``results-<id>-part-1-of-3.json … part-3-of-3.json`` (``and`` for two)."""
    if len(names) == 1:
        return names[0]
    last = names[-1]
    if "-part-" in names[0] and "-part-" in last:
        last = "part-" + last.rpartition("-part-")[2]
    return f"{names[0]} {'and' if len(names) == 2 else ellipsis} {last}"


def results_json(report: Report, body: Mapping[str, Any], *, created_at: datetime) -> dict[str, object]:
    """The results file's JSON for ``report``, whose publish body (or part) is ``body``."""
    return {
        "format": RESULTS_FORMAT,
        "version": PARTS_VERSION if is_part(body) else RESULTS_VERSION,
        "scanId": report.scan_id.lower(),
        "createdAt": created_at.astimezone(UTC).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
        "summary": {
            "organization": report.organization,
            "repositoriesScanned": len(body["scannedRepositories"]),
            "repositoriesFailed": len(body["failedRepositories"]),
            "agents": len(body["agents"]),
        },
        "results": dict(body),
    }


def write_results(report: Report, body: Mapping[str, Any], path: Path, *, created_at: datetime) -> Path:
    """Write the results file atomically and return ``path``. ``body`` must have passed
    ``publish.encode_body``, so it encodes as UTF-8. Raises ReportError when the folder is not writable."""
    text = json.dumps(results_json(report, body, created_at=created_at), indent=2, ensure_ascii=False) + "\n"
    return write_text_atomically(text, path, what="the results file")


def write_all_results(
    report: Report, bodies: Sequence[Mapping[str, Any]], report_path: Path, *, created_at: datetime
) -> tuple[Path, ...]:
    """Write the results file of each of ``bodies`` next to ``report_path``, then remove the earlier results
    files of the same scan there, and return the files. Raises ReportError as ``write_results`` does; then, as
    on Ctrl-C, the files of this set already written are removed, so a folder never holds half a set."""
    paths = results_paths(report_path, report.scan_id, bodies)
    written: list[Path] = []
    try:
        for body, path in zip(bodies, paths, strict=True):
            write_results(report, body, path, created_at=created_at)
            written.append(path)
    except BaseException:
        for path in written:
            with contextlib.suppress(OSError):
                path.unlink()
        raise
    pattern = re.compile(re.escape(f"results-{report.scan_id.lower()}") + r"(-part-[1-9][0-9]*-of-[1-9][0-9]*)?\.json")
    for old in report_path.parent.glob(f"results-{report.scan_id.lower()}*.json"):
        if old not in paths and pattern.fullmatch(old.name):
            with contextlib.suppress(OSError):
                old.unlink()
    return paths


def is_results(data: object) -> bool:
    """True when ``data`` claims to be a results file (it has ``format``); a report has none."""
    return isinstance(data, dict) and "format" in data


def parse_results(data: object, path: Path) -> SavedResults:
    """Read a results file's JSON. Raises ReportError when it is not one this runner can upload.

    Only the shape is checked here; Agent Manager validates the body itself.
    """
    obj = cast(dict[str, object], data) if isinstance(data, dict) else {}
    problem = None
    if obj.get("format") != RESULTS_FORMAT:
        problem = "an unknown format"
    elif obj.get("version") not in (RESULTS_VERSION, PARTS_VERSION):
        problem = "an unknown version"
    elif not isinstance(obj.get("scanId"), str):
        problem = "scanId is missing"
    else:
        body = obj.get("results")
        if not isinstance(body, dict):
            problem = "results is missing"
        elif not isinstance(body.get("complete"), bool):
            problem = "results.complete is missing"
        elif not all(isinstance(body.get(k), list) for k in ("scannedRepositories", "failedRepositories", "agents")):
            problem = "a list in results is missing"
        elif obj.get("version") == RESULTS_VERSION and any(k in body for k in ("part", "parts", "resultsId")):
            problem = "a version 1 file holds a part"
        elif obj.get("version") == PARTS_VERSION:
            problem = _part_problem(body)
    if problem is not None:
        raise ReportError(f"{path} is not a results file from this runner ({problem}).")
    return SavedResults(cast(str, obj["scanId"]), cast(dict[str, Any], obj["results"]))


_RESULTS_ID = re.compile(r"[A-Za-z0-9_-]{1,64}")


def _part_problem(body: Mapping[str, Any]) -> str | None:
    """What is wrong with the part fields of a version 2 file's ``results``, or None."""
    part, parts, results_id = body.get("part"), body.get("parts"), body.get("resultsId")
    if not all(isinstance(n, int) and not isinstance(n, bool) for n in (part, parts)):
        return "results.part or results.parts is missing"
    if not 1 <= cast(int, part) <= cast(int, parts) <= MAX_PARTS:
        return "results.part or results.parts is out of range"
    if not isinstance(results_id, str) or not _RESULTS_ID.fullmatch(results_id):
        return "results.resultsId is missing"
    return None

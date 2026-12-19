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
Manager console (Shadow AI Discovery, Scans, Upload results), which sends ``results`` to the scan.
``results`` is ``results_body.build_body``: confirmed agents and the repository lists, no Not-sure
findings, review reasons, code or secrets. ``summary`` is for display only; Agent Manager never trusts it::

    {"format": "amp-shadow-scan-results", "version": 1, "scanId": "<uuid>", "createdAt": "<RFC 3339 UTC>",
     "summary": {"organization": "acme", "repositoriesScanned": 12, "repositoriesFailed": 1, "agents": 7},
     "results": {"complete": true, "scannedRepositories": [...], "failedRepositories": [...], "agents": [...]}}

It is written atomically, like the report.
"""

import json
from collections.abc import Mapping
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from amp_shadow_runner.report import Report, write_text_atomically

RESULTS_FORMAT = "amp-shadow-scan-results"
RESULTS_VERSION = 1
CONSOLE_PLACE = "Shadow AI Discovery, Scans, Upload results"
"""Where the console takes a results file."""


def results_path(report_path: Path, scan_id: str) -> Path:
    """The results file next to ``report_path``: ``results-<scan id in lowercase>.json``."""
    return report_path.parent / f"results-{scan_id.lower()}.json"


def results_json(report: Report, body: Mapping[str, Any], *, created_at: datetime) -> dict[str, object]:
    """The results file's JSON for ``report``, whose results body is ``body``."""
    return {
        "format": RESULTS_FORMAT,
        "version": RESULTS_VERSION,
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
    ``results_body.encode_body``, so it encodes as UTF-8. Raises ReportError when the folder is not writable."""
    text = json.dumps(results_json(report, body, created_at=created_at), indent=2, ensure_ascii=False) + "\n"
    return write_text_atomically(text, path, what="the results file")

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

"""Every source file starts with the Choreo Labs Apache-2.0 licence header (ruff has no stable rule for it)."""

import re
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parent.parent
SKIP_DIRS = {".venv", "venv", "build", "dist", ".mypy_cache", ".pytest_cache", ".ruff_cache", "__pycache__"}

FIRST_LINE = re.compile(r"^# Copyright \(c\) \d{4}, Choreo Labs LLC\. \(https://choreolabs\.com\)\.$")
REST = """#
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
# under the License.""".splitlines()


def has_licence_header(text: str) -> bool:
    """True when the text starts (after an optional shebang) with the Choreo Labs Apache-2.0 header."""
    lines = text.splitlines()
    if lines and lines[0].startswith("#!"):
        lines = lines[1:]
    return len(lines) > len(REST) and bool(FIRST_LINE.match(lines[0])) and lines[1 : 1 + len(REST)] == REST


def source_files() -> list[Path]:
    files = [p for p in ROOT.rglob("*.py") if not SKIP_DIRS.intersection(p.relative_to(ROOT).parts)]
    files.append(ROOT / "Dockerfile")
    return sorted(files)


def test_source_files_are_found() -> None:
    names = {p.name for p in source_files()}
    assert {"cli.py", "check_deps.py", "test_license_headers.py", "Dockerfile"} <= names


@pytest.mark.parametrize("path", source_files(), ids=lambda p: str(p.relative_to(ROOT)))
def test_every_source_file_has_licence_header(path: Path) -> None:
    assert has_licence_header(path.read_text(encoding="utf-8")), f"{path} is missing the licence header"


def test_header_check_rejects_missing_or_altered_header() -> None:
    header = (ROOT / "src" / "amp_shadow_runner" / "__init__.py").read_text(encoding="utf-8")
    assert has_licence_header(header)
    assert has_licence_header("#!/usr/bin/env python3\n" + header)
    assert not has_licence_header('"""No header."""\n')
    assert not has_licence_header(header.replace("Apache License,", "MIT License,"))
    old_header = header.replace(
        "# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).",
        "# Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).",
    ).replace("# Choreo Labs licenses this file", "# WSO2 LLC. licenses this file")
    assert old_header != header
    assert not has_licence_header(old_header)

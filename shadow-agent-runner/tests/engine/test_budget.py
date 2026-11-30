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

"""amp_shadow_runner.engine.budget, and how a scan keeps one slow file from stalling it."""

import time
from pathlib import Path
from typing import Any

import pytest

from amp_shadow_runner.engine import scan
from amp_shadow_runner.engine.budget import FILE_SECONDS, FileTooSlow, check, file_limit
from amp_shadow_runner.engine.match import PythonMatches
from amp_shadow_runner.engine.match import match_python_file as original
from amp_shadow_runner.engine.scan import scan_tree

PADDING = 100
"""Statements added so that a file has more nodes than the walks go between two looks at the clock."""


def test_no_limit_outside_file_limit() -> None:
    check()


def test_check_raises_once_the_limit_has_passed() -> None:
    with file_limit(0), pytest.raises(FileTooSlow):
        check()


def test_check_passes_within_the_limit() -> None:
    with file_limit(FILE_SECONDS):
        check()


def test_the_limit_ends_with_its_block() -> None:
    with pytest.raises(FileTooSlow), file_limit(0):
        check()
    check()


@pytest.mark.parametrize(
    ("path", "source"),
    [
        ("agent.py", "from crewai import Agent\nx = Agent()\n" + "v = [1, 2, 3]\n" * PADDING),
        (
            "agent.ts",
            'import { Agent } from "@mastra/core";\nconst x = new Agent({ model });\n'
            + "const v = [1, 2, 3];\n" * PADDING,
        ),
        (
            "Agent.cs",
            "using Microsoft.SemanticKernel.Agents;\nvar x = new ChatCompletionAgent();\n"
            + "var v = new[] { 1, 2, 3 };\n" * PADDING,
        ),
        ("agent.bal", "import ballerina/ai;\nfinal ai:Agent support = check new (model);\n"),
    ],
)
def test_a_file_over_the_limit_is_skipped(tmp_path: Path, path: str, source: str) -> None:
    (tmp_path / path).write_text(source)
    found = scan_tree(tmp_path, repository="r")
    assert len(found.findings) == 1
    slow = scan_tree(tmp_path, repository="r", file_seconds=0)
    assert (slow.findings, slow.files_scanned, slow.files_skipped) == ((), 0, 1)


def test_only_the_slow_file_is_skipped(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    (tmp_path / "a.py").write_text("from crewai import Agent\nresearcher = Agent()\n")
    (tmp_path / "b.py").write_text("from crewai import Agent\nwriter = Agent()\n")

    def match_python_file(path: str, *args: Any, **kwargs: Any) -> PythonMatches:
        if path == "b.py":
            raise FileTooSlow
        return original(path, *args, **kwargs)

    monkeypatch.setattr(scan, "match_python_file", match_python_file)
    result = scan_tree(tmp_path, repository="r")
    assert [f.name for f in result.findings] == ["researcher"]
    assert (result.files_scanned, result.files_skipped) == (1, 1)


# Files written to be slow. Before the walk passed each node's parent on, the chain took minutes (asking a
# node 64,000 levels deep for its parent searches down from the root); before each prefix was searched
# once, the repeated imports did; before a crew found its listed agents by node, and repeated names were
# told apart by counting, many agents with one name did. All are matched in full now, within the limit.


def test_a_deep_attribute_chain_is_matched_in_time(tmp_path: Path) -> None:
    chain = "x = y" + ".a" * 64_000 + "\n"
    (tmp_path / "chain.py").write_text(
        f"from langgraph.prebuilt import create_react_agent\nresearcher = create_react_agent(model, tools=[])\n{chain}"
    )
    result = scan_tree(tmp_path, repository="r")
    assert [f.name for f in result.findings] == ["researcher"]


def test_repeated_ballerina_imports_are_matched_in_time(tmp_path: Path) -> None:
    imports = "import ballerina/ai;\n" * 20_000
    (tmp_path / "agent.bal").write_text(f"{imports}final ai:Agent support = check new (model);\n")
    result = scan_tree(tmp_path, repository="r")
    assert [f.name for f in result.findings] == ["support"]


def test_many_agents_with_one_name_are_named_in_time(tmp_path: Path) -> None:
    (tmp_path / "agents.py").write_text("from crewai import Agent\n" + "Agent()\n" * 20_000)
    started = time.monotonic()
    result = scan_tree(tmp_path, repository="r")
    assert len(result.findings) == 20_000
    assert time.monotonic() - started < FILE_SECONDS  # Naming runs after matching, outside the limit.


def test_a_crew_of_many_listed_agents_is_matched_in_time(tmp_path: Path) -> None:
    listed = ", ".join(["Agent()"] * 10_000)
    (tmp_path / "crew.py").write_text(f"from crewai import Agent, Crew\nteam = Crew(agents=[{listed}])\n")
    result = scan_tree(tmp_path, repository="r")
    assert len(result.findings) == 10_000
    assert {f.attributes["labels"]["crew"] for f in result.findings} == {"team"}  # type: ignore[index]

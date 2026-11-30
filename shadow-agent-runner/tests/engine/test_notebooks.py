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

"""amp_shadow_runner.engine.notebooks, and scanning notebooks: their code cells are matched as Python."""

import json
from pathlib import Path

import pytest

from amp_shadow_runner.engine.files import DEFAULT_MAX_FILE_BYTES, DEFAULT_MAX_NOTEBOOK_BYTES, FileKind, walk
from amp_shadow_runner.engine.languages import Language, language_for
from amp_shadow_runner.engine.notebooks import NotebookCode, is_notebook, notebook_code
from amp_shadow_runner.engine.scan import scan_tree


def _cell(kind: str, source: str | list[str], **extra: object) -> dict[str, object]:
    return {"cell_type": kind, "metadata": {}, "source": source, **extra}


def _notebook(*cells: dict[str, object], metadata: object = None) -> bytes:
    """A notebook as Jupyter writes it: indented, each source line a string on its own line."""
    document = {"cells": list(cells), "metadata": {} if metadata is None else metadata, "nbformat": 4}
    return json.dumps(document, indent=1, ensure_ascii=False).encode()


def _at(data: bytes, line: int) -> str:
    return data.decode().splitlines()[line - 1]


def test_code_cells_are_joined_and_each_line_keeps_its_file_line() -> None:
    data = _notebook(
        _cell("markdown", ["# Title\n", "researcher = Agent()\n"]),
        _cell("code", ["from crewai import Agent\n", "\n", "researcher = Agent(role='r')"]),
        _cell("code", "writer = Agent(\n    role='w')\n", outputs=[{"text": "bot = Agent()"}]),
    )
    code = notebook_code(data)
    assert code is not None
    assert code.source.decode().splitlines() == [
        "from crewai import Agent",
        "",
        "researcher = Agent(role='r')",
        "writer = Agent(",
        "    role='w')",
    ]
    assert '"from crewai import Agent\\n",' in _at(data, code.lines[0])
    assert '"\\n",' in _at(data, code.lines[1])
    assert '"researcher = Agent(role=' in _at(data, code.lines[2])
    # A source written as one string: all its lines are on the string's line.
    assert code.lines[3] == code.lines[4] and '"writer = Agent(' in _at(data, code.lines[3])
    assert code.line(3) == code.lines[2] and code.line(99) == code.lines[-1]


def test_magics_and_shell_lines_are_left_out_and_cell_magics_skip_their_cell() -> None:
    data = _notebook(
        _cell("code", ["%pip install crewai\n", "!ls -la\n", "import os\n", "    %time x()\n", "y = 1"]),
        _cell("code", ["%%bash\n", "from crewai import Agent\n", "echo hi"]),
        _cell("code", ["z = 2"]),
    )
    code = notebook_code(data)
    assert code is not None
    assert code.source.decode().splitlines() == ["", "", "import os", "", "y = 1", "z = 2"]
    assert len(code.lines) == 6


@pytest.mark.parametrize(
    "metadata",
    [
        {"kernelspec": {"language": "C#", "name": ".net-csharp"}},
        {"language_info": {"name": "R"}},
        {"kernelspec": {"language": "python"}, "language_info": {"name": "C#"}},
    ],
)
def test_a_notebook_of_another_language_has_no_code(metadata: object) -> None:
    assert notebook_code(_notebook(_cell("code", ["var x = 1;"]), metadata=metadata)) == NotebookCode(b"", ())


@pytest.mark.parametrize(
    "metadata",
    [None, {"kernelspec": {"language": "python"}, "language_info": {"name": "python"}}, {"kernelspec": "x"}],
)
def test_a_python_or_unstated_language_is_read(metadata: object) -> None:
    code = notebook_code(_notebook(_cell("code", ["x = 1"]), metadata=metadata))
    assert code is not None and code.source == b"x = 1"


@pytest.mark.parametrize(
    "data",
    [
        b"not json",
        b"\xff\xfe{}",
        b"[1, 2]",
        b'{"worksheets": [{"cells": []}], "nbformat": 3}',
        b'{"cells": {}}',
        b"[" * 100_000 + b"]" * 100_000,
    ],
)
def test_what_is_not_a_readable_notebook(data: bytes) -> None:
    assert notebook_code(data) is None


def test_odd_cells_are_skipped() -> None:
    data = b'{"cells": [1, {"cell_type": "code"}, {"cell_type": "code", "source": [1, "x = 1"]}], "metadata": []}'
    code = notebook_code(data)
    assert code is not None and code.source == b"x = 1"


def test_a_notebook_is_a_python_source_file(tmp_path: Path) -> None:
    (tmp_path / "Demo.IPYNB").write_bytes(_notebook())
    assert is_notebook("a/Demo.IPYNB") and not is_notebook("a/demo.py")
    assert language_for("a/demo.ipynb") == Language.PYTHON
    assert [(f.kind, f.language) for f in walk(tmp_path).files] == [(FileKind.SOURCE, Language.PYTHON)]


def test_scan_finds_agents_in_notebooks(tmp_path: Path) -> None:
    notebook = _notebook(
        _cell("markdown", ["Build a crew\n"]),
        _cell("code", ["!pip install crewai\n", "from crewai import Agent, Crew\n"]),
        _cell("code", ["researcher = Agent(role='r')\n", "team = Crew(agents=[researcher])"]),
    )
    (tmp_path / "examples" / "crew").mkdir(parents=True)
    (tmp_path / "examples" / "crew" / "requirements.txt").write_text("crewai\n")
    (tmp_path / "examples" / "crew" / "demo.ipynb").write_bytes(notebook)
    (tmp_path / "tests").mkdir()
    (tmp_path / "tests" / "check.ipynb").write_bytes(notebook)
    result = scan_tree(tmp_path, repository="r")
    assert [(f.external_id, f.tag, f.verdict) for f in result.findings] == [
        ("r:examples/crew/demo.ipynb:researcher", "example", "proven"),
        ("r:tests/check.ipynb:researcher", "test", "proven"),
    ]
    finding = result.findings[0]
    assert "researcher = Agent(" in _at(notebook, finding.line)
    assert finding.attributes == {
        "framework": "crewai",
        "language": "python",
        "projectPath": "/examples/crew",
        "labels": {"codeArea": "example", "crew": "team"},
    }
    assert [(e.code, e.source) for e in finding.evidence] == [
        ("d1_agent_dependency", "examples/crew/requirements.txt"),
        ("d2_agent_import", "examples/crew/demo.ipynb"),
    ]
    assert (result.files_scanned, result.parse_errors) == (2, 0)


def test_a_notebook_that_cannot_be_read_counts_as_a_parse_error(tmp_path: Path) -> None:
    (tmp_path / "broken.ipynb").write_bytes(b'{"cells": [')
    (tmp_path / "csharp.ipynb").write_bytes(
        _notebook(_cell("code", ["using Microsoft.SemanticKernel;"]), metadata={"kernelspec": {"language": "C#"}})
    )
    result = scan_tree(tmp_path, repository="r")
    assert (result.findings, result.files_scanned, result.files_skipped, result.parse_errors) == ((), 2, 0, 1)


def test_a_notebook_whose_code_is_over_the_size_cap_is_skipped(tmp_path: Path) -> None:
    (tmp_path / "big.ipynb").write_bytes(_notebook(_cell("code", ["x = 1\n"] * 200_000)))
    assert (tmp_path / "big.ipynb").stat().st_size < DEFAULT_MAX_NOTEBOOK_BYTES
    result = scan_tree(tmp_path, repository="r")
    assert (result.files_scanned, result.files_skipped) == (0, 1)


def test_a_notebook_over_a_source_files_cap_is_read_when_its_code_fits(tmp_path: Path) -> None:
    """Outputs (images) make a notebook large; its code is what counts."""
    image = {"output_type": "display_data", "data": {"image/png": "A" * (2 * 1024 * 1024)}}
    code = _cell("code", ["from crewai import Agent\n", "researcher = Agent(role='r')"], outputs=[image])
    (tmp_path / "big.ipynb").write_bytes(_notebook(code))
    assert (tmp_path / "big.ipynb").stat().st_size > DEFAULT_MAX_FILE_BYTES
    (finding,) = scan_tree(tmp_path, repository="r").findings
    assert finding.external_id == "r:big.ipynb:researcher"


def test_each_finding_keeps_its_line_in_the_joined_code(tmp_path: Path) -> None:
    """A cell written as one string puts every line on one notebook line; the code line tells them apart."""
    source = "from crewai import Agent\n" + "x = 1\n" * 50 + "researcher = Agent(role='r')\n"
    (tmp_path / "one.ipynb").write_bytes(_notebook(_cell("code", "y = 2\n"), _cell("code", source)))
    (finding,) = scan_tree(tmp_path, repository="r").findings
    assert finding.code_line == 53
    assert '"from crewai import Agent' in _at((tmp_path / "one.ipynb").read_bytes(), finding.line)


@pytest.mark.parametrize("magic", ["%%time", "%%timeit -n 1", "%%capture out", "%%prun", "%%debug"])
def test_a_cell_magic_that_runs_python_keeps_its_body(magic: str) -> None:
    code = notebook_code(_notebook(_cell("code", [f"{magic}\n", "researcher = Agent()\n", "!ls"])))
    assert code is not None
    assert code.source.decode().split("\n") == ["", "researcher = Agent()", ""]


@pytest.mark.parametrize(
    ("source", "expected"),
    [
        # Inside brackets, a string or after a backslash, % and ! go on the logical line: modulo and not.
        (["x = (a\n", "%  b)\n"], ["x = (a", "%  b)"]),
        (["x = [a,\n", "  !b]\n"], ["x = [a,", "  !b]"]),
        (["x = a \\\n", "% b\n"], ["x = a \\", "% b"]),
        (["s = '''\n", "%not a magic\n", "'''\n", "%who"], ["s = '''", "%not a magic", "'''", ""]),
        (['s = "a \\\n', '%b"\n', "%who"], ['s = "a \\', '%b"', ""]),
        # A bracket or quote in a comment or a string opens nothing.
        (["x = (a  # (\n", ")\n", "%who"], ["x = (a  # (", ")", ""]),
        (["d = {'a': '('}\n", "%who"], ["d = {'a': '('}", ""]),
        (["x = 1  # \\\n", "%who"], ["x = 1  # \\", ""]),
        (["!= is no shell command\n"], ["!= is no shell command"]),
    ],
)
def test_only_a_line_that_starts_a_logical_line_is_a_magic(source: list[str], expected: list[str]) -> None:
    code = notebook_code(_notebook(_cell("code", source)))
    assert code is not None
    assert code.source.decode().split("\n") == expected


def test_a_crew_in_a_notebook_links_agents_of_a_module_beside_it(tmp_path: Path) -> None:
    (tmp_path / "agents.py").write_text("from crewai import Agent\nresearcher = Agent(role='r')\n")
    (tmp_path / "run.ipynb").write_bytes(
        _notebook(
            _cell("code", ["from crewai import Crew\n", "from agents import researcher\n"]),
            _cell("code", ["team = Crew(agents=[researcher])"]),
        )
    )
    (finding,) = scan_tree(tmp_path, repository="r").findings
    assert (finding.external_id, finding.attributes.get("labels")) == ("r:agents.py:researcher", {"crew": "team"})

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

"""Read the Python code of a Jupyter notebook (``.ipynb``), so it can be matched as a Python file.

A notebook is JSON (nbformat 4): a ``cells`` list whose code cells (``cell_type`` ``"code"``) hold their
code in ``source``, a string or a list of strings. Only those sources are used; outputs, markdown and raw
cells are never looked at. The code cells are joined in order, one module, as the kernel runs them.

IPython syntax that is not Python is left out, each such line kept as an empty line: a line magic or shell
command (a line that starts a logical line with ``%``, or with ``!`` but not ``!=``, after its
indentation; a line inside brackets, a string or after a ``\\`` continuation goes on the logical line before
it, so ``% 2`` there stays), and a cell magic. A cell magic that runs its body as Python
(``PYTHON_CELL_MAGICS``: ``%%time``, ``%%capture``, ...) is left out alone; any other (``%%bash``,
``%%writefile``) leaves out its whole cell, since its body is often not Python.

A notebook whose kernel is stated as another language (``metadata.kernelspec.language`` or
``metadata.language_info.name``, as .NET Interactive notebooks state ``C#``) has no Python code. One that is
not valid UTF-8 JSON with a ``cells`` list (an nbformat 3 notebook among them) cannot be read.

Each line of the joined code keeps the line of the notebook file where its source string is written
(``NotebookCode.lines``), so a match points into the ``.ipynb`` file as it is stored: Jupyter writes each
source line as one string on its own line of the file.
"""

import bisect
import json
import re
from collections.abc import Iterator
from dataclasses import dataclass

PYTHON_CELL_MAGICS = frozenset({"time", "timeit", "capture", "prun", "debug"})
"""The cell magics whose body is Python, run by the kernel."""

_STRING = re.compile(r'"[^"\\]*(?:\\.[^"\\]*)*"')
"""A JSON string literal. In valid JSON each ``"`` outside a string opens one, so these are its strings, in order."""


@dataclass(frozen=True)
class NotebookCode:
    """The Python code of a notebook, and where each of its lines is in the notebook file."""

    source: bytes
    """The code cells, joined (see the module docstring)."""
    lines: tuple[int, ...]
    """The 1-based notebook file line of each line of ``source``, in order. All the lines of a source written
    as one string are on that string's line."""

    def line(self, code_line: int) -> int:
        """The notebook file line of the 1-based ``code_line`` of ``source``."""
        if not self.lines:
            return 1
        return self.lines[min(max(code_line, 1), len(self.lines)) - 1]


def is_notebook(path: str) -> bool:
    return path.lower().endswith(".ipynb")


class _Located(str):
    """A JSON string value, with the offset of its opening quote in the document."""

    offset: int

    def __new__(cls, value: str, offset: int) -> "_Located":
        located = super().__new__(cls, value)
        located.offset = offset
        return located


def notebook_code(data: bytes) -> NotebookCode | None:
    """The Python code of the notebook whose bytes are ``data``, or None when it is not a notebook that can
    be read (see the module docstring)."""
    try:
        text = data.decode("utf-8-sig")
        document = _located(json.loads(text, object_pairs_hook=_Object), _strings(text))
    except (ValueError, RecursionError):  # Not UTF-8 or not JSON (JSONDecodeError is a ValueError), or too deep.
        return None
    cells = document.get("cells") if isinstance(document, dict) else None
    if not isinstance(document, dict) or not isinstance(cells, list):
        return None
    if not _python(document.get("metadata")):
        return NotebookCode(b"", ())
    breaks = [m.start() for m in re.finditer("\n", text)]
    rows: list[tuple[str, int]] = []
    for cell in cells:
        if not isinstance(cell, dict) or cell.get("cell_type") != "code":
            continue
        source = cell.get("source")
        pieces = [source] if isinstance(source, str) else source if isinstance(source, list) else []
        cell_rows = _rows([p for p in pieces if isinstance(p, _Located)], breaks)
        first = next((i for i, (row, _) in enumerate(cell_rows) if row.strip()), None)
        if first is not None and cell_rows[first][0].lstrip().startswith("%%"):
            magic = cell_rows[first][0].lstrip()[2:].split(maxsplit=1)
            if not magic or magic[0] not in PYTHON_CELL_MAGICS:
                continue  # Its body may be another language.
            cell_rows[first] = ("", cell_rows[first][1])
        rows.extend(zip(_python_rows([row for row, _ in cell_rows]), (line for _, line in cell_rows), strict=True))
    code = "\n".join(row for row, _ in rows)
    return NotebookCode(code.encode("utf-8", errors="replace"), tuple(line for _, line in rows))


class _Object(list[tuple[str, object]]):
    """A JSON object as its key and value pairs, in document order (duplicate keys kept)."""


def _strings(text: str) -> Iterator[int]:
    """The offsets of the string literals (keys and values) of the valid JSON ``text``, in order."""
    return (m.start() for m in _STRING.finditer(text))


def _located(value: object, offsets: Iterator[int]) -> object:
    """A value read with ``_Object`` pairs, as plain JSON values (the last of duplicate keys wins, as in
    ``json.loads``) whose strings carry their offset (``_Located``). Its strings are visited in document
    order, a key before its value, so each takes the next of ``offsets``."""
    if isinstance(value, _Object):
        found: dict[str, object] = {}
        for key, item in value:
            next(offsets)  # The key's.
            found[key] = _located(item, offsets)
        return found
    if isinstance(value, list):
        return [_located(item, offsets) for item in value]
    if isinstance(value, str):
        return _Located(value, next(offsets))
    return value


def _python(metadata: object) -> bool:
    """Whether a notebook's metadata leaves its language Python: it states Python, or states no language."""
    if not isinstance(metadata, dict):
        return True
    kernel, info = metadata.get("kernelspec"), metadata.get("language_info")
    stated = [
        value.strip().lower()
        for value in (
            kernel.get("language") if isinstance(kernel, dict) else None,
            info.get("name") if isinstance(info, dict) else None,
        )
        if isinstance(value, str) and value.strip()
    ]
    return all(value.startswith("python") for value in stated)


def _rows(pieces: list["_Located"], breaks: list[int]) -> list[tuple[str, int]]:
    """The lines of one cell's source strings, each with the file line of the string it starts in. A line
    starts in the string that holds its first character, or its end of line when it is empty; the nothing
    after a string's final end of line is no line."""
    rows: list[tuple[str, int]] = []
    pending = ""
    start: int | None = None
    for piece in pieces:
        line = bisect.bisect_left(breaks, piece.offset) + 1  # The newlines before the string, plus one.
        parts = piece.split("\n")
        for i, part in enumerate(parts):
            last = i == len(parts) - 1
            if start is None and (part or not last):
                start = line
            pending += part
            if not last and start is not None:
                rows.append((pending.removesuffix("\r"), start))
                pending, start = "", None
    if start is not None:
        rows.append((pending.removesuffix("\r"), start))
    return rows


def _python_rows(rows: list[str]) -> list[str]:
    """One cell's lines, each line magic or shell command (see the module docstring) made empty."""
    kept: list[str] = []
    depth, string, continued = 0, "", False
    for row in rows:
        start = row.lstrip()
        if depth == 0 and not string and not continued and start.startswith(("%", "!")) and not start.startswith("!="):
            kept.append("")
            continue
        kept.append(row)
        depth, string, continued = _carry(row, depth, string)
    return kept


def _carry(row: str, depth: int, string: str) -> tuple[int, str, bool]:
    """After ``row``, which starts ``depth`` brackets deep and inside ``string`` (its quotes, or ``""``): the
    bracket depth, the open triple-quoted string, and whether the line goes on (a ``\\`` at its end)."""
    i = 0
    while i < len(row):
        c = row[i]
        if string:
            if c == "\\":
                i += 2
            elif row.startswith(string, i):
                i, string = i + len(string), ""
            else:
                i += 1
            continue
        if c == "#":
            return depth, "", False
        if c in "'\"":
            string = row[i : i + 3] if row[i : i + 3] in ("'''", '"""') else c
            i += len(string)
            continue
        if c in "([{":
            depth += 1
        elif c in ")]}":
            depth = max(depth - 1, 0)
        i += 1
    continued = row.endswith("\\") and (not string or len(string) == 1)
    return depth, string if len(string) == 3 or continued else "", continued

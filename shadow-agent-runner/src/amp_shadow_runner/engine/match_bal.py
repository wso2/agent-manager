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

"""Find Ballerina agents by text: Ballerina has no grammar, so every match is Not sure (``Condition.TEXT``).

A file counts only when it imports a signature's module (``import ballerina/ai;``, or with ``as p``), and
then only these clear patterns with that module's prefix (``ai``, ``agent`` for ``ai.agent``, or the alias):

- a typed declaration: ``final ai:Agent support = check new (...)``, which gives the name ``support``;
- a constructor: ``new ai:Agent(...)``, named after the variable it is assigned to (``support = new ...``,
  ``var support = check new ...``), else ``ballerina-agent``;
- a field: ``private final ai:Agent support;``, declared with no value, then ``self.support = check new (...)``
  further down (a class's or service's ``init``), named after the field. Which class the field belongs to is
  not read, so the assignment counts for a field of that name declared anywhere above it.

Lines that start with ``//`` are comments and are skipped. The name is the whole qualified name: the
match is at module level for its external ID, since finding the enclosing function by text is unreliable.
Nothing else in the file is read.

The file is searched once for each distinct module and prefix that the code uses as ``prefix:``, not once
for each import line: a file of thousands of repeated imports would otherwise take minutes.
"""

import re

from amp_shadow_runner.engine.budget import check
from amp_shadow_runner.engine.imports import Import, ImportKind, ImportTable
from amp_shadow_runner.engine.languages import Language
from amp_shadow_runner.engine.match import Match
from amp_shadow_runner.engine.signatures import RuleSet
from amp_shadow_runner.engine.signatures.ballerina import BALLERINA

DEFAULT_NAME = "ballerina-agent"

_IMPORT = re.compile(r"^[ \t]*import\s+([A-Za-z_]\w*)/([A-Za-z_][\w.]*)(?:\s+as\s+([A-Za-z_]\w*))?\s*;", re.MULTILINE)
_IDENTIFIER = r"[A-Za-z_]\w*"
_PREFIX = re.compile(rf"\b({_IDENTIFIER}):")
_FIELD_ASSIGNMENT = re.compile(rf"\bself\.({_IDENTIFIER})\s*=\s*(?:check\s+)?new\s*\(")
"""``self.x = check new (...)``; with ``new ai:Agent(`` instead, the constructor pattern finds it."""


class _Lines:
    """1-based line numbers of offsets given in increasing order, counting each newline once."""

    def __init__(self, text: str) -> None:
        self.text = text
        self.offset = 0
        self.line = 1

    def at(self, offset: int) -> int:
        self.line += self.text.count("\n", self.offset, offset)
        self.offset = offset
        return self.line


def ballerina_imports(text: str) -> ImportTable:
    """The ``import org/name [as prefix];`` statements of a Ballerina file, each binding its prefix."""
    found: list[Import] = []
    lines = _Lines(text)
    for match in _IMPORT.finditer(text):
        org, name, alias = match.groups()
        prefix = alias or name.rsplit(".", 1)[-1]
        line = lines.at(match.start())
        found.append(Import(f"{org}/{name}", None, prefix, ImportKind.MODULE, line))
    return ImportTable(Language.BALLERINA, tuple(found))


def match_ballerina_file(path: str, text: str, rules: RuleSet = BALLERINA) -> tuple[tuple[Match, ...], ImportTable]:
    """The agent matches in the Ballerina file at ``path`` (whose ``text`` is given), in source order, and its
    imports."""
    imports = ballerina_imports(text)
    code = "\n".join("" if line.lstrip().startswith("//") else line for line in text.split("\n"))
    found: dict[int, Match] = {}
    used = set(_PREFIX.findall(code))
    searched: set[tuple[str, str]] = set()
    for imp in imports.imports:
        # Every pattern needs ``prefix:``; the same module and prefix again would find the same matches.
        if imp.local is None or imp.local not in used or (imp.module, imp.local) in searched:
            continue
        searched.add((imp.module, imp.local))
        check()
        signatures = {s.symbol.name: s for s in rules.signatures if s.symbol.module == imp.module and s.symbol.name}
        if not signatures:
            continue
        prefix = re.escape(imp.local)
        classes = "|".join(re.escape(name) for name in sorted(signatures))
        pattern = re.compile(
            rf"\b{prefix}:(?P<declared>{classes})\s+(?P<variable>{_IDENTIFIER})\s*=\s*(?:check\s+)?new\b"
            rf"|(?:\b(?P<target>{_IDENTIFIER})\s*=\s*(?:check\s+)?)?\bnew\s+{prefix}:(?P<created>{classes})\b"
        )
        lines = _Lines(code)
        for match in pattern.finditer(code):
            cls = match.group("declared") or match.group("created")
            name = match.group("variable") or match.group("target") or DEFAULT_NAME
            line = lines.at(match.start())
            found.setdefault(match.start(), Match(signatures[cls], path, line, name, name))
        # Fields declared with no value (``ai:Agent support;``), by name: their class, and where they end.
        fields: dict[str, tuple[str, int]] = {}
        for match in re.finditer(rf"\b{prefix}:({classes})\s+({_IDENTIFIER})\s*;", code):
            fields.setdefault(match.group(2), (match.group(1), match.end()))
        if not fields:
            continue
        lines = _Lines(code)
        for match in _FIELD_ASSIGNMENT.finditer(code):
            name = match.group(1)
            if name in fields and match.start() >= fields[name][1]:
                line = lines.at(match.start())
                found.setdefault(match.start(), Match(signatures[fields[name][0]], path, line, name, name))
    return tuple(found[k] for k in sorted(found)), imports

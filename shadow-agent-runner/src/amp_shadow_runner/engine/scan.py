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

"""Scan one local source tree: walk it, parse its files, match signatures and classify the matches.

``scan_tree`` is pure: it reads files under the root and nothing else, opens no connection and starts no
process (``tests/engine/test_purity.py`` checks it).

Python, TypeScript, JavaScript, C# and Ballerina files are matched and count as scanned, and so are Jupyter
notebooks: their code cells are matched as one Python file (see ``notebooks``), and a match's line is the
line of the ``.ipynb`` file its code is written on. A notebook that cannot be read as one counts in
``parse_errors``, like a file with a syntax error; one whose code is over the walker's size cap
(``files.DEFAULT_MAX_FILE_BYTES``) counts as skipped, like a file over it. A file that cannot
be read counts as skipped, with the walker's skipped files, as does one too deeply nested to match
(``RecursionError``) or one whose matching takes longer than ``budget.FILE_SECONDS`` (``FileTooSlow``): one
such file never fails the repository. A file with a syntax error is still matched
(tree-sitter recovers) and counts in ``parse_errors``; Ballerina, matched as text, has none.

Every source file with an import is matched, and what wires tools in it (``PythonMatches.wiring``,
``ScriptMatches.wiring``) is kept by path: tool wiring is a fact about a file, not about one graph in it.
The repository's Python files tell which imports are local modules (``RepoModules``): for the one import
hop of ``Condition.TOOLS``, the local ``agents`` package of ``Condition.DEPENDENCY``, and the agents a
crew names from another module (``PythonMatches.crews``). Those are linked once every Python file is
matched (``_link_imported_crews``): the agent, found by its place (``Match.places``) in the file the crew's
import names, gets the crew's name unless a crew already labels it, and a crew that links one is no finding
(``Match.linked``). Test code and other code do not link each other: a crew in test code links only agents in
test code, and the others only agents outside it. Crews outside test code go first, then in path order.

C# needs every file of a project before matching one: a ``global using`` in any ``.cs`` file applies to
the whole project, as do the ``<Using Include>`` items of its ``.csproj`` and of the nearest
``Directory.Build.props`` at or above the project's folder (MSBuild reads only the nearest one). A file's
project is the folder of the nearest ``.csproj`` above it, or the repository when there is none. So C#
files are parsed once for their imports, and only those that mention a signature's name
(``match_cs.mentions``) are kept and parsed again for matching once every file has been read; a file that
mentions only the name of a project-wide alias (``global using CCA = ...ChatCompletionAgent;``) is read
again then. The type names a project declares (``match_cs.declared_types``) are passed to the matcher.

Weak agent names are replaced by the project's name once every finding of the tree is known
(``naming.display_names``), with the project names the manifests state (``manifests.project_name``).

Each language is classified with its own rule set and only the manifests of its own ecosystem (see
``manifests.Ecosystem``); the other manifests still mark service folders. A manifest that cannot be read
safely (``read_packages`` gives None) counts as not read.
"""

import dataclasses
import functools
from collections.abc import Callable, Iterator
from dataclasses import dataclass, field
from pathlib import Path, PurePosixPath

from amp_shadow_runner.engine.budget import FILE_SECONDS, FileTooSlow, file_limit
from amp_shadow_runner.engine.classify import FileMatches, Finding, classify
from amp_shadow_runner.engine.files import DEFAULT_MAX_FILE_BYTES, FileKind, RepoFile, Tag, walk
from amp_shadow_runner.engine.imports import Import, ImportKind, ImportTable, extract_imports
from amp_shadow_runner.engine.languages import Language, parse
from amp_shadow_runner.engine.manifests import (
    Dependencies,
    Ecosystem,
    csproj_usings,
    ecosystem,
    project_name,
    read_packages,
    service_folder,
)
from amp_shadow_runner.engine.match import ImportedCrew, Match, match_python_file
from amp_shadow_runner.engine.match_bal import match_ballerina_file
from amp_shadow_runner.engine.match_cs import declared_types, match_csharp_file, mentions
from amp_shadow_runner.engine.match_ts import match_script_file
from amp_shadow_runner.engine.modules import RepoModules
from amp_shadow_runner.engine.naming import display_names
from amp_shadow_runner.engine.notebooks import is_notebook, notebook_code
from amp_shadow_runner.engine.signatures import RuleSet, Wiring
from amp_shadow_runner.engine.signatures.ballerina import BALLERINA
from amp_shadow_runner.engine.signatures.csharp import CSHARP
from amp_shadow_runner.engine.signatures.python import PYTHON
from amp_shadow_runner.engine.signatures.typescript import TYPESCRIPT

_SCRIPTS = frozenset({Language.JAVASCRIPT, Language.TYPESCRIPT, Language.TSX})


@dataclass(frozen=True)
class ScanResult:
    """What scanning one repository's tree found."""

    findings: tuple[Finding, ...]
    """Ordered by path, then line. Includes test and example findings (see ``Finding.tag``)."""
    files_scanned: int
    files_skipped: int
    parse_errors: int


@dataclass
class _Scan:
    """What scanning a tree has found so far."""

    skipped: int
    scanned: int = 0
    parse_errors: int = 0
    file_seconds: float = FILE_SECONDS
    """How long matching one file may take."""


@dataclass
class _CSharp:
    """The C# files of a tree, and the project-wide usings, until every file has been read."""

    projects: tuple[str, ...]
    """The ``.csproj`` paths of the tree."""
    files: list[tuple[RepoFile, bytes, ImportTable]] = field(default_factory=list)
    """The files that mention a signature's name, with their bytes and their own imports."""
    others: list[RepoFile] = field(default_factory=list)
    """The files that do not: read again only if they mention a project-wide alias's name."""
    usings: dict[str | None, list[Import]] = field(default_factory=dict)
    """By project folder (None for the repository): ``global using`` directives and ``<Using>`` items."""
    props: dict[str, tuple[Import, ...]] = field(default_factory=dict)
    """By folder: the ``<Using>`` items of its ``Directory.Build.props``."""
    types: dict[str | None, set[str]] = field(default_factory=dict)
    """By project folder: the type names its files declare (only files that mention a signature's name
    can declare a type of that name)."""

    def project(self, path: str) -> str | None:
        return service_folder(path, self.projects)

    def add_csproj(self, path: str, data: bytes) -> None:
        self.usings.setdefault(str(PurePosixPath(path).parent), []).extend(csproj_usings(data))

    def add_props(self, path: str, data: bytes) -> None:
        self.props[str(PurePosixPath(path).parent)] = csproj_usings(data)

    def add(self, file: RepoFile, state: _Scan) -> None:
        data = _read(file, state)
        tree = None if data is None else parse(Language.C_SHARP, data)
        if data is None or tree is None:
            return
        state.scanned += 1
        state.parse_errors += tree.root_node.has_error
        try:
            with file_limit(state.file_seconds):
                imports = extract_imports(Language.C_SHARP, tree, data)
                types = declared_types(tree, data) if mentions(data) else None
        except (RecursionError, FileTooSlow):
            _unmatchable(state)
            return
        project = self.project(file.path)
        self.usings.setdefault(project, []).extend(i for i in imports.imports if i.global_)
        if types is not None:
            self.files.append((file, data, imports))
            self.types.setdefault(project, set()).update(types)
        else:
            self.others.append(file)

    def project_usings(self, project: str | None) -> list[Import]:
        """The project's ``global using`` directives and ``<Using>`` items, with those of the nearest
        ``Directory.Build.props`` at or above its folder."""
        usings = self.usings.get(project, [])
        if project is None:
            return usings
        folder = PurePosixPath(project)
        nearest = next((str(f) for f in (folder, *folder.parents) if str(f) in self.props), None)
        return usings if nearest is None else [*usings, *self.props[nearest]]

    def aliased(self, state: _Scan) -> Iterator[tuple[RepoFile, bytes, ImportTable]]:
        """The files that mention no signature's name but do mention a project-wide alias of one."""
        aliases: dict[str | None, list[str]] = {}
        for file in self.others:
            project = self.project(file.path)
            if project not in aliases:
                aliases[project] = [
                    imp.local
                    for imp in self.project_usings(project)
                    if imp.kind == ImportKind.ALIAS and imp.local and mentions(imp.module.encode())
                ]
            if not aliases[project]:
                continue
            data = _read(file, state)
            if data is None or not mentions(data, aliases=aliases[project]):
                continue
            tree = parse(Language.C_SHARP, data)
            if tree is None:
                continue
            try:
                with file_limit(state.file_seconds):
                    imports = extract_imports(Language.C_SHARP, tree, data)
            except (RecursionError, FileTooSlow):
                _unmatchable(state)
                continue
            yield file, data, imports

    def matches(self, state: _Scan) -> list[FileMatches]:
        found: list[FileMatches] = []
        for file, data, own in [*self.files, *self.aliased(state)]:
            project = self.project(file.path)
            usings = self.project_usings(project)
            imports = ImportTable(Language.C_SHARP, tuple(dict.fromkeys([*own.imports, *usings])))
            tree = parse(Language.C_SHARP, data)
            local_types = frozenset(self.types.get(project, ()))
            try:
                with file_limit(state.file_seconds):
                    matched = (
                        ()
                        if tree is None
                        else match_csharp_file(file.path, tree, data, imports, local_types=local_types)
                    )
            except (RecursionError, FileTooSlow):
                _unmatchable(state)
                continue
            if matched:
                found.append(FileMatches(file.path, file.tag, imports, matched))
        return found


def scan_tree(
    root: Path,
    *,
    repository: str,
    read_ci: bool = False,
    progress: Callable[[int, int], None] | None = None,
    file_seconds: float = FILE_SECONDS,
) -> ScanResult:
    """Scan the tree at ``root`` (one repository, named ``repository``) and return its findings.

    ``progress(done, total)`` is called before each of the walked files and once more when all ``total``
    are read; it does not change the result. Matching one file may take ``file_seconds``: a file that takes
    longer counts as skipped. Raises OSError only when ``root`` itself cannot be listed.
    """
    walked = walk(root, read_ci=read_ci)
    state = _Scan(walked.skipped, file_seconds=file_seconds)
    manifests: dict[Ecosystem, dict[str, frozenset[str]]] = {e: {} for e in Ecosystem}
    unread: set[str] = set()
    names: dict[str, str] = {}
    python: list[FileMatches] = []
    scripts: list[FileMatches] = []
    ballerina: list[FileMatches] = []
    wiring: dict[str, frozenset[Wiring]] = {}
    crews: dict[str, tuple[Tag | None, tuple[ImportedCrew, ...]]] = {}
    csharp = _CSharp(tuple(f.path for f in walked.files if f.kind == FileKind.MANIFEST and _csproj(f.path)))
    modules = RepoModules(f.path for f in walked.files if f.kind == FileKind.SOURCE and f.language == Language.PYTHON)
    for done, file in enumerate(walked.files):
        if progress is not None:
            progress(done, len(walked.files))
        if file.kind == FileKind.MANIFEST and PurePosixPath(file.path).name.lower() == "directory.build.props":
            if (data := _read(file, state)) is not None:
                csharp.add_props(file.path, data)
            continue  # Read only for its usings: it declares no service and no dependency here.
        if file.kind == FileKind.MANIFEST:
            kind = ecosystem(file.path)
            data = _read(file, state) if kind is not None else None
            packages = None if kind is None or data is None else read_packages(file.path, data)
            if kind is None or data is None or packages is None:
                unread.add(file.path)  # Not read; it still marks a service folder.
            else:
                manifests[kind][file.path] = packages
            if data is not None and _csproj(file.path):
                csharp.add_csproj(file.path, data)
            if data is not None and (name := project_name(file.path, data)) is not None:
                names[file.path] = name
            continue
        if file.kind != FileKind.SOURCE or file.language is None:
            continue
        if file.language == Language.PYTHON:
            _scan_python(file, state, modules, python, wiring, crews)
        elif file.language in _SCRIPTS:
            _scan_script(file, state, scripts, wiring)
        elif file.language == Language.C_SHARP:
            csharp.add(file, state)
        elif file.language == Language.BALLERINA:
            _scan_ballerina(file, state, ballerina)
    if progress is not None:
        progress(len(walked.files), len(walked.files))
    every = {path for found in manifests.values() for path in found} | unread

    def dependencies(kind: Ecosystem) -> Dependencies:
        return Dependencies(manifests[kind], frozenset(every - manifests[kind].keys()))

    python = _link_imported_crews(python, crews, modules)
    findings = [
        *_classify(python, repository, dependencies(Ecosystem.PYTHON), PYTHON, wiring),
        *_classify(scripts, repository, dependencies(Ecosystem.NPM), TYPESCRIPT, wiring),
        *_classify(csharp.matches(state), repository, dependencies(Ecosystem.NUGET), CSHARP, wiring),
        *_classify(ballerina, repository, dependencies(Ecosystem.BALLERINA), BALLERINA, wiring),
    ]
    findings.sort(key=lambda f: (f.path, f.line))
    named = display_names(findings, repository=repository, names=names)
    return ScanResult(named, state.scanned, state.skipped, state.parse_errors)


def _classify(
    files: list[FileMatches],
    repository: str,
    dependencies: Dependencies,
    rules: RuleSet,
    wiring: dict[str, frozenset[Wiring]],
) -> tuple[Finding, ...]:
    if not files:
        return ()
    return classify(files, repository=repository, dependencies=dependencies, rules=rules, wiring=wiring)


def _csproj(path: str) -> bool:
    return path.lower().endswith(".csproj")


def _unmatchable(state: _Scan) -> None:
    """Count a scanned file that could not be matched (nested too deeply: ``RecursionError``, or too slow:
    ``FileTooSlow``) as skipped."""
    state.scanned -= 1
    state.skipped += 1


def _read(file: RepoFile, state: _Scan) -> bytes | None:
    """The file's bytes, or None (counted as skipped) when it cannot be read."""
    try:
        return file.absolute.read_bytes()
    except OSError:
        state.skipped += 1
        return None


def _scan_python(
    file: RepoFile,
    state: _Scan,
    modules: RepoModules,
    found: list[FileMatches],
    wiring: dict[str, frozenset[Wiring]],
    crews: dict[str, tuple[Tag | None, tuple[ImportedCrew, ...]]],
) -> None:
    data = _read(file, state)
    notebook = None
    if data is not None and is_notebook(file.path):
        notebook = notebook_code(data)
        if notebook is None:  # Not a notebook that can be read: like a file with a syntax error.
            state.scanned += 1
            state.parse_errors += 1
            return
        if len(notebook.source) > DEFAULT_MAX_FILE_BYTES:  # Its code is too large, like a file over the cap.
            state.skipped += 1
            return
        data = notebook.source
    tree = None if data is None else parse(Language.PYTHON, data)
    if data is None or tree is None:  # Python always has a grammar.
        return
    state.scanned += 1
    state.parse_errors += tree.root_node.has_error
    try:
        with file_limit(state.file_seconds):
            imports = extract_imports(Language.PYTHON, tree, data)
            if not imports.imports:
                return  # Nothing to match, and wiring tools needs a langchain or langgraph import.
            matched = match_python_file(
                file.path, tree, data, imports, is_local=functools.partial(modules.is_local, file.path)
            )
    except (RecursionError, FileTooSlow):
        _unmatchable(state)
        return
    if matched.wiring:
        wiring[file.path] = matched.wiring
    if matched.crews:
        crews[file.path] = (file.tag, matched.crews)
    matches = matched.matches
    if notebook is not None:
        matches = tuple(dataclasses.replace(m, line=notebook.line(m.line), code_line=m.line) for m in matches)
    if matches:
        found.append(FileMatches(file.path, file.tag, imports, matches, modules.imported(file.path, imports)))


def _link_imported_crews(
    python: list[FileMatches],
    crews: dict[str, tuple[Tag | None, tuple[ImportedCrew, ...]]],
    modules: RepoModules,
) -> list[FileMatches]:
    """``python`` with the agents each crew names from another module linked to it, and the crews that link
    one marked ``linked`` (see the module docstring): crews outside test code first, then in path order,
    then source order, so the first crew labels an agent."""
    if not crews:
        return python
    matches = {f.path: list(f.matches) for f in python}
    tags = {f.path: f.tag for f in python}
    for path in sorted(crews, key=lambda p: (crews[p][0] == "test", p)):
        test, found = crews[path][0] == "test", crews[path][1]
        for crew in found:
            linked = False
            for member in crew.members:
                module = member.module.lstrip(".")
                target = modules.file(path, module, len(member.module) - len(module))
                if target is None or target not in matches or (tags[target] == "test") != test:
                    continue
                agents = matches[target]
                for i in _at_place(agents, member.place):
                    linked = True
                    if agents[i].crew is None:
                        agents[i] = dataclasses.replace(agents[i], crew=crew.name)
            if linked and crew.match is not None:
                own = matches[path]
                own[crew.match] = dataclasses.replace(own[crew.match], linked=True)
    return [dataclasses.replace(f, matches=tuple(matches[f.path])) for f in python]


def _at_place(agents: list[Match], place: str) -> list[int]:
    """The indexes of the agents at ``place``: every agent built in a function or class (``f()``), or the last
    one assigned to a module-level variable."""
    found = [i for i, agent in enumerate(agents) if place in agent.places]
    return found if place.endswith("()") else found[-1:]


def _scan_script(file: RepoFile, state: _Scan, found: list[FileMatches], wiring: dict[str, frozenset[Wiring]]) -> None:
    language = file.language
    data = _read(file, state)
    tree = None if data is None or language is None else parse(language, data)
    if data is None or language is None or tree is None:
        return
    state.scanned += 1
    state.parse_errors += tree.root_node.has_error
    try:
        with file_limit(state.file_seconds):
            imports = extract_imports(language, tree, data)
            if not imports.imports:
                return
            matched = match_script_file(file.path, tree, data, imports)
    except (RecursionError, FileTooSlow):
        _unmatchable(state)
        return
    if matched.wiring:
        wiring[file.path] = matched.wiring
    if matched.matches:
        found.append(FileMatches(file.path, file.tag, imports, matched.matches))


def _scan_ballerina(file: RepoFile, state: _Scan, found: list[FileMatches]) -> None:
    data = _read(file, state)
    if data is None:
        return
    state.scanned += 1
    try:
        with file_limit(state.file_seconds):
            matched, imports = match_ballerina_file(file.path, data.decode("utf-8-sig", errors="replace"))
    except FileTooSlow:
        _unmatchable(state)
        return
    if matched:
        found.append(FileMatches(file.path, file.tag, imports, matched))

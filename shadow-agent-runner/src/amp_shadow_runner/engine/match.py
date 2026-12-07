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

"""Find the uses of agent signatures in a parsed Python file.

Call targets (``Agent``, ``crewai.Agent``, ``ReActAgent.from_tools``, ``Agent[Deps]``) and base classes are
resolved through the file's ``ImportTable``, so a same-named local class never matches. Each matched node
gives one ``Match``, even when fallback imports make it resolve to several symbols. A call whose target does
not resolve may still be a method call on any object (``client.create_agent(...)``) that a ``Shape.EXTENSION``
signature names; it counts only when the file imports the signature's module or a module under it (an
absolute import, not under ``if TYPE_CHECKING:``), and not on another package's client (``RuleSet.others``).
A receiver is judged by the binding in scope where it is used (see ``_Receivers``): bound to another package's
client (``AgentsClient(...)``, ``project_client.agents``, or an alias of one) it is no match, and bound to an
object of the signature's own module (``OpenAIChatClient()``) it is one, whatever its name. With no binding
in scope, a receiver whose last name is listed (``project_client.agents``, ``agents``) or one constructed in
place (``AgentsClient(...)``) is another package's client.

A match's name is, in order: a short string literal passed as ``name=``; the variable the call is assigned
to (``support = Agent(...)``, or the attribute in ``self.support = Agent(...)``); the class name for a
subclass; the nearest enclosing function (``def researcher(self): return Agent(...)``, the CrewAI
template); else ``<framework>-agent``. No name holds a line number, so adding code above an agent never
renames it. ``Match.named`` tells a ``name=`` literal apart; ``naming`` decides the name the agent is shown
with, which replaces a weak name (``agent``, ``graph``, ``build_agent``) by the project's name. An assignment is
seen through a conditional expression (``graph = A() if fast else B()``).

Matches of one framework named after the same variable in one scope, in different branches of an ``if``,
``try``/``except``, ``match`` or conditional expression, are one agent: only the first is kept (see
``branches``). The same variable assigned twice in one block is two agents.

``Match.qualified`` places the name in its scope: the enclosing classes and functions, then the name
(``support.agent``, ``Bot.__init__.agent``, just ``agent`` at module level). A name taken from the
enclosing function is that function's own path (``Crew.researcher``).

Only these facts are read from the arguments: ``model`` when ``model=`` or ``llm=`` is a short string
literal that looks like a model name (no ``://``, ``@`` or whitespace), and the names of the plain
identifiers listed in ``tools=[...]``. Prompts, instructions, tool schemas and every other argument are
never read; a signature's ``requires`` keyword is only checked for a literal ``False`` or ``None``.

An agent passed into another as its ``absorbs`` argument is the same agent, so only the outer one is
reported: a matched call written inline (``AgentExecutor(agent=create_react_agent(...))``), or the nearest
earlier assignment of the variable or attribute passed (``agent`` or ``self.agent``) in the same scope, else
in the nearest enclosing function or the module that has one.

Conditional signatures (see ``Condition``) still give a ``Match``, with the signature's condition, and
``classify`` decides the verdict, except for two things decided here:

- ``Condition.DEPENDENCY``: when ``is_local`` says the symbol's module, or a module above it, is a module
  of the repository (a local ``agents`` package, or ``agents/agent.py`` for ``agents.agent``), the call is
  no match at all.
- ``Condition.CREW``: a crew links the agents in its ``agents=`` list, or in the list a variable of the same
  scope was last assigned before the crew (``team = [a, b]``), and its ``manager_agent=``, that are matches
  of the same file: a matched call written in place, a variable (its nearest earlier assignment in the
  crew's scope, else a module-level one), ``self.x`` (assigned in the same class) or ``self.m()`` (an agent
  in method ``m`` of the same class, decorated with an agent decorator); and ``agents=self.agents`` in a
  project class (``@CrewBase``) links every agent in its agent-decorated methods. Each linked agent gets
  ``Match.crew``, the crew's name (the first crew, in source order, when several link it); a crew that
  links an agent is not a match itself, and one that links none is. A crew's name is its ``name=``
  literal, else the variable it is assigned to, else the class when it is built in a method (``ResearchCrew``
  for the template's ``@crew def crew(self)``), else the enclosing function, else the enclosing class,
  else ``<framework>-crew``.

  An element that links no agent of the file may name one in another file of the repository, one import
  hop away (``PythonMatches.crews``): an imported name (``from agents import researcher``, or
  ``agents.researcher`` after ``import agents``), a call of an imported function (``researcher()``), or a
  call of a method on an imported class or an instance of it (``ResearchAgents().researcher()``, or
  ``agents.researcher()`` after ``agents = ResearchAgents()``). The element may be a variable (its nearest
  earlier assignment in the crew's scope, else in an enclosing function or the module) or ``self.x`` (its
  last assignment in the crew's class) holding one of these, and the instance may be such a variable too.
  Each is kept as a ``CrewMember``: the module as imported, and the place of the agent in it, which an
  agent states in ``Match.places``. ``scan_tree`` links them once every Python file is matched, with the
  same rules: the agent gets the crew's name unless a crew already labels it, and a crew that links an
  agent this way is not a finding (``Match.linked``). A crew in test code links only agents in test code,
  and a crew outside it only agents outside it.

``match_python_file`` also tells what in the file wires a graph to tools (``RuleSet.wiring``), which
``Condition.TOOLS`` needs from the file and from the files it imports. That is a fact about the file, not
about one graph: every graph of a file that wires tools counts as wired. A file that imports no module
``ToolWiring.modules`` names is not looked at.
"""

import dataclasses
import enum
import functools
from collections.abc import Callable, Iterator, Mapping
from dataclasses import dataclass

import tree_sitter

from amp_shadow_runner.engine.branches import branch_table, repeats
from amp_shadow_runner.engine.budget import WALK_CHECK_EVERY, check
from amp_shadow_runner.engine.imports import ImportKind, ImportTable, Symbol
from amp_shadow_runner.engine.signatures import Condition, RuleSet, Shape, Signature, Wiring
from amp_shadow_runner.engine.signatures.python import PYTHON

MAX_LITERAL_CHARS = 100
"""The longest string literal read as a name or model; a longer one is not a name."""
MAX_TOOLS = 50
"""The most tool names kept for one agent (Agent Manager's limit on a list attribute)."""
MAX_REFERENCE_PARTS = 64
"""The most parts a dotted name (``a.b.C``) may have; a longer chain is no reference (and is read without
recursion, so a generated chain of thousands of parts cannot exhaust the stack)."""

_CALL_SHAPES = (Shape.CALL, Shape.FACTORY)
_CLASS_SHAPES = (Shape.SUBCLASS,)
_SCOPES = frozenset({"function_definition", "class_definition"})
_SPLATS = ("list_splat_pattern", "dictionary_splat_pattern")
_IMPORT_PARTS = frozenset({"dotted_name", "aliased_import"})
"""Parents of the identifiers an import statement names; such an identifier is no reference."""
_BRANCHES = branch_table(
    {
        "if_statement": frozenset({"consequence", "alternative"}),
        "try_statement": frozenset({"body", "except_clause"}),
    }
)


def plain_literal(value: str) -> bool:
    """Whether a string literal's value can be a name or model: 1 to ``MAX_LITERAL_CHARS`` printable
    characters, with no backslash and no U+FFFD (bytes that were not UTF-8)."""
    return 0 < len(value) <= MAX_LITERAL_CHARS and "\\" not in value and "\ufffd" not in value and value.isprintable()


@dataclass(frozen=True)
class Match:
    """One use of an agent signature."""

    signature: Signature
    path: str
    line: int
    """1-based line of the call or class definition."""
    name: str
    qualified: str
    """The enclosing classes and functions and the name, joined with dots (see the module docstring)."""
    model: str | None = None
    tools: tuple[str, ...] = ()
    crew: str | None = None
    """The name of the crew that links this agent (see the module docstring)."""
    condition_met: bool | None = None
    """For a condition the matcher checks in the code it matched (``Condition.TOOL_LOOP``,
    ``Condition.NAMESPACE``), whether it holds; None for every other match."""
    named: bool = False
    """True when ``name`` is the agent's own name literal (``name=`` and the like), which ``naming`` keeps."""
    places: tuple[str, ...] = ()
    """How a crew in another file can name this agent (see ``CrewMember``): the module-level variable it is
    assigned to (``researcher``), and the function or method it is built in, or for a subclass the class
    itself, with ``()`` (``ResearchAgents.researcher()``). Empty for a crew, and outside Python."""
    linked: bool = False
    """For a crew: it links agents of other files (set by ``scan_tree``), so it is no finding. It is still
    numbered with the others of its external ID (see ``classify``), as it was before such links were made."""
    code_line: int | None = None
    """For a match in a notebook: its 1-based line in the notebook's joined code (``notebooks``), where
    ``line`` is the notebook file's. Never reported or published."""

    @property
    def framework(self) -> str:
        return self.signature.framework


@dataclass(frozen=True)
class CrewMember:
    """An agent a crew names from another module: the agent with ``place`` (see ``Match.places``) in
    ``module``, as an import resolves it (``Symbol.module``: a relative import keeps its leading dots)."""

    module: str
    place: str


@dataclass(frozen=True)
class ImportedCrew:
    """A crew that names agents from other modules (see the module docstring)."""

    name: str
    members: tuple[CrewMember, ...]
    match: int | None
    """The index of the crew's own match in ``PythonMatches.matches``, or None when it links an agent of its
    own file (it is then no match)."""


@dataclass(frozen=True)
class PythonMatches:
    """What matching one Python file found."""

    matches: tuple[Match, ...]
    wiring: frozenset[Wiring] = frozenset()
    """What in the file wires a graph to tools (``RuleSet.wiring``); empty when nothing does."""
    crews: tuple[ImportedCrew, ...] = ()
    """The crews that name agents from other modules, in source order."""


@dataclass(frozen=True)
class _Found:
    node: tree_sitter.Node
    match: Match
    scope: int
    """The id of the nearest enclosing function, class or module node."""
    variable: str | None = None
    """The variable or attribute chain (``agent``, ``self.agent``) the call is assigned to, if any."""


def match_python_file(
    path: str,
    tree: tree_sitter.Tree,
    source: bytes,
    imports: ImportTable,
    rules: RuleSet = PYTHON,
    *,
    is_local: Callable[[str], bool] | None = None,
) -> PythonMatches:
    """Every use of a signature in ``rules`` in the parsed Python file at ``path``, in source order, and what
    in the file wires tools.

    ``is_local`` tells whether an absolute module name is a module of the repository, as this file imports it
    (``RepoModules.is_local``); without it no module is.
    """
    reader = _Reader(source)
    found: list[_Found] = []
    live = [imp for imp in imports.imports if not imp.type_only]
    look = any(not imp.level and imp.module.startswith(rules.wiring.modules) for imp in live)
    wiring: set[Wiring] = set()
    references = look and bool(rules.wiring.references)
    bound = {imp.local for imp in live if imp.local is not None}
    wildcard = any(imp.kind == ImportKind.WILDCARD for imp in live)
    extensions = _extensions(rules, {imp.module for imp in live if not imp.level})
    receivers = _Receivers(reader, tree.root_node, imports, rules, extensions) if extensions else None
    for node, parent in _walk(tree.root_node):
        if node.type == "call":
            item = reader.call(node, path, imports, rules, is_local, extensions, receivers)
            if look and (kind := reader.wires(node, imports, rules)) is not None:
                wiring.add(kind)
        elif node.type == "class_definition":
            item = reader.subclass(node, path, imports, rules)
        else:
            if (
                references
                and Wiring.TOOLS_CONDITION not in wiring
                and node.type in ("identifier", "attribute")
                and reader.wiring_reference(node, parent, imports, rules, bound, wildcard)
            ):
                wiring.add(Wiring.TOOLS_CONDITION)
            continue
        if item is not None:
            found.append(item)
    repeated = repeats([(f.node, _repeat_key(f)) for f in found], _branch)
    found = [f for f in found if f.node.id not in repeated]
    absorbed = _absorbed(found, reader)
    kept, imported = _link_crews([f for f in found if f.node.id not in absorbed], reader, imports, rules)
    index = {f.node.id: i for i, f in enumerate(kept)}
    crews = tuple(ImportedCrew(crew.match.name, members, index.get(crew.node.id)) for crew, members in imported)
    matches = tuple(_placed(f, reader, tree.root_node) for f in kept)
    return PythonMatches(matches, frozenset(wiring), crews)


def _extensions(rules: RuleSet, modules: set[str]) -> dict[str, Signature]:
    """The ``Shape.EXTENSION`` signatures whose module, or one under it, is in ``modules``, by method name."""
    found: dict[str, Signature] = {}
    for sig in rules.signatures:
        if sig.shape != Shape.EXTENSION or sig.symbol.name is None:
            continue
        root = sig.symbol.module
        if any(m == root or m.startswith(f"{root}.") for m in modules):
            found.setdefault(sig.symbol.name, sig)
    return found


def _placed(f: _Found, reader: "_Reader", root: tree_sitter.Node) -> Match:
    """``f``'s match with its ``places``."""
    if f.match.signature.condition == Condition.CREW:
        return f.match
    places: list[str] = []
    if f.variable is not None and "." not in f.variable and f.scope == root.id:
        places.append(f.variable)
    scopes = _scopes(f.node)
    if f.node.type == "class_definition":
        places.append(f"{f.match.qualified}()")
    elif functions := [i for i, s in enumerate(scopes) if s.type == "function_definition"]:
        places.append(".".join(reader.scope_names(scopes[: functions[-1] + 1])) + "()")
    return dataclasses.replace(f.match, places=tuple(places)) if places else f.match


def _repeat_key(f: _Found) -> tuple[str, int, str] | None:
    """What a match named after the variable it is assigned to must share with another to be its repeat. A
    crew has none: each crew links its own agents."""
    if f.match.named or f.variable is None or f.match.signature.condition == Condition.CREW:
        return None
    return f.match.framework, f.scope, f.match.qualified


def _branch(parent: tree_sitter.Node, child: tree_sitter.Node) -> bool:
    """Whether ``child`` is a branch of ``parent`` (see ``branches``)."""
    if parent.type == "conditional_expression":
        return _outcome(parent, child)
    if parent.type == "block":  # The cases of a ``match`` statement are children of its body.
        return child.type == "case_clause" and parent.parent is not None and parent.parent.type == "match_statement"
    return _BRANCHES(parent, child)


def _outcome(conditional: tree_sitter.Node, child: tree_sitter.Node) -> bool:
    """Whether ``child`` is one of the two values of ``a if test else b``, not its test."""
    values = [c for c in conditional.named_children if c.type != "comment"]
    return len(values) == 3 and child.id in (values[0].id, values[2].id)


def _walk(root: tree_sitter.Node) -> Iterator[tuple[tree_sitter.Node, tree_sitter.Node | None]]:
    """Every node under ``root`` with its parent (None for ``root``), in source order, without recursion.
    The parent is passed on because ``node.parent`` searches down from the root, so asking it of every node
    of a deeply nested file takes time that grows with the square of its depth."""
    stack: list[tuple[tree_sitter.Node, tree_sitter.Node | None]] = [(root, None)]
    steps = 0
    while stack:
        steps += 1
        if steps % WALK_CHECK_EVERY == 0:
            check()
        node, parent = stack.pop()
        yield node, parent
        stack.extend([(child, node) for child in reversed(node.children)])


def _scopes(node: tree_sitter.Node) -> list[tree_sitter.Node]:
    """The functions and classes enclosing ``node`` (not ``node`` itself), outermost first."""
    scopes: list[tree_sitter.Node] = []
    parent = node.parent
    while parent is not None:
        if parent.type in _SCOPES:
            scopes.append(parent)
        check()
        parent = parent.parent
    return scopes[::-1]


def _scope_id(node: tree_sitter.Node) -> int:
    """The id of the nearest function, class or module node enclosing ``node``."""
    parent = node.parent
    while parent is not None:
        if parent.type in _SCOPES or parent.parent is None:
            return parent.id
        check()
        parent = parent.parent
    return node.id


def _unwrap(node: tree_sitter.Node) -> tree_sitter.Node:
    """``node`` without the ``await`` and parentheses around it, and the comments inside them."""
    while node.type in ("await", "parenthesized_expression"):
        inner = next((c for c in node.named_children if c.type != "comment"), None)
        if inner is None:
            break
        node = inner
    return node


def _function(node: tree_sitter.Node) -> tree_sitter.Node | None:
    """The innermost function enclosing ``node``, or None at module or class level."""
    return next((s for s in reversed(_scopes(node)) if s.type == "function_definition"), None)


MAX_ALIASES = 32
"""How many aliases (``b = a``) a receiver's origin is followed through, so a long chain of them cannot exhaust
the stack."""


class _Origin(enum.Enum):
    """Where a method call's receiver comes from, for a ``Shape.EXTENSION`` signature."""

    OTHER = "other"
    """Another package's client (``RuleSet.others``): the call is no match."""
    OWN = "own"
    """An object built by the signature's own module (``OpenAIChatClient()``): the call is a match."""
    UNKNOWN = "unknown"
    """Neither shows: the receiver's own text decides (``_Reader.other_client``)."""


@dataclass(frozen=True)
class _Binding:
    node: tree_sitter.Node
    """The assignment, or the ``with ... as`` pattern."""
    value: tree_sitter.Node
    function: int | None
    """The id of the innermost function the binding is in, or None at module or class level."""


class _Receivers:
    """The bindings of the receivers of ``Shape.EXTENSION`` method calls, to judge each receiver where it is
    used. A name is bound in its function, else in an enclosing function, else in the module (a class body
    binds only for code straight in it); ``self.x`` and ``cls.x`` are bound in their class, by any method. A
    parameter hides outer bindings. Of the bindings in one scope, the latest one before the use in the same
    function decides; with none there, any binding to another package's client makes the receiver one, as
    the order of other functions' code is not known. An alias (``alias = client``) takes its value's origin.
    Only names used as such receivers, and the names they are aliases of, are tracked."""

    def __init__(
        self,
        reader: "_Reader",
        root: tree_sitter.Node,
        imports: ImportTable,
        rules: RuleSet,
        extensions: Mapping[str, Signature],
    ) -> None:
        self.reader, self.root, self.imports, self.rules = reader, root, imports, rules
        self.modules = frozenset(sig.symbol.module for sig in extensions.values())
        self.bindings: dict[tuple[int, str], list[_Binding]] = {}
        self.origins: dict[int, _Origin] = {}
        wanted: set[str] = set()
        assigned: dict[str, list[tuple[tree_sitter.Node, tree_sitter.Node]]] = {}
        for node, _ in _walk(root):
            if node.type == "call":
                function = node.child_by_field_name("function")
                if function is None or function.type != "attribute":
                    continue
                method = function.child_by_field_name("attribute")
                if method is not None and reader.text(method) in extensions:
                    name = reader.reference_part(_unwrap_object(function))
                    if name is not None:
                        wanted.add(name)
                continue
            if node.type == "assignment":
                target, value = node.child_by_field_name("left"), node.child_by_field_name("right")
            elif node.type == "as_pattern" and node.named_children:  # with AgentsClient(...) as agents_client
                alias = node.child_by_field_name("alias")
                target = alias.named_children[0] if alias is not None and alias.named_children else None
                value = node.named_children[0]
            else:
                continue
            if target is not None and value is not None and (name := reader.reference_part(target)) is not None:
                assigned.setdefault(name, []).append((node, value))
        pending = list(wanted)
        while pending:  # the names that wanted names are aliases of
            for _, value in assigned.get(pending.pop(), ()):
                name = reader.reference_part(_unwrap(value))
                if name is not None and name not in wanted:
                    wanted.add(name)
                    pending.append(name)
        for name in wanted:
            for node, value in assigned.get(name, ()):
                scopes = self.scopes(node, name)
                if scopes:  # the scope the assignment binds in
                    function = _function(node)
                    self.bindings.setdefault((scopes[0].id, name), []).append(
                        _Binding(node, value, None if function is None else function.id)
                    )

    def scopes(self, node: tree_sitter.Node, name: str) -> list[tree_sitter.Node]:
        """The scopes ``name`` used at ``node`` may be bound in, innermost first."""
        enclosing = _scopes(node)
        if name.split(".", 1)[0] in ("self", "cls") and "." in name:
            function = next((s for s in reversed(enclosing) if s.type == "function_definition"), None)
            owner = None if function is None else _owner(function)
            return [] if owner is None else [owner]
        found = [s for s in reversed(enclosing) if s.type == "function_definition"]
        if enclosing and enclosing[-1].type == "class_definition":
            found.insert(0, enclosing[-1])
        return [*found, self.root]

    def origin(self, node: tree_sitter.Node, at: tree_sitter.Node, seen: frozenset[int] = frozenset()) -> _Origin:
        """Where the expression ``node``, used at ``at``, comes from."""
        node = _unwrap(node)
        if node.type == "call":
            if self.reader.other_client(node, self.imports, self.rules):
                return _Origin.OTHER
            reference = self.reader.reference(node.child_by_field_name("function"))
            symbols = () if reference is None else self.imports.resolve(reference)
            own = any(s.module == m or s.module.startswith(f"{m}.") for s in symbols for m in self.modules)
            return _Origin.OWN if own else _Origin.UNKNOWN
        if node.type in ("identifier", "attribute"):
            name = self.reader.reference_part(node)
            found = _Origin.UNKNOWN if name is None else self.bound(name, at, seen)
            if found is not _Origin.UNKNOWN:
                return found
            return _Origin.OTHER if self.reader.other_client(node, self.imports, self.rules) else _Origin.UNKNOWN
        return _Origin.UNKNOWN

    def bound(self, name: str, at: tree_sitter.Node, seen: frozenset[int]) -> _Origin:
        """The origin of the binding of ``name`` in scope at ``at``, or UNKNOWN when there is none."""
        head = name.split(".", 1)[0]
        here = _function(at)
        for scope in self.scopes(at, name):
            bindings = self.bindings.get((scope.id, name), [])
            if not bindings:
                if scope.type == "function_definition" and head in self.reader.parameters(scope):
                    return _Origin.UNKNOWN
                continue
            mine = None if here is None else here.id
            # An assignment takes effect once its value is evaluated, so not for a call in its own value.
            before = [b for b in bindings if b.function == mine and b.node.end_byte <= at.start_byte]
            if before:
                return self.binding_origin(before[-1], seen)
            if scope.type == "function_definition" and head in self.reader.parameters(scope):
                return _Origin.UNKNOWN  # The parameter is in effect until an assignment replaces it.
            origins = {self.binding_origin(b, seen) for b in bindings}
            for origin in (_Origin.OTHER, _Origin.OWN):
                if origin in origins:
                    return origin
            return _Origin.UNKNOWN
        return _Origin.UNKNOWN

    def binding_origin(self, binding: _Binding, seen: frozenset[int]) -> _Origin:
        """Where the value of ``binding`` comes from; UNKNOWN for an alias that leads back to a binding being
        looked up, or through more than ``MAX_ALIASES`` aliases. Only a lookup that started at this binding
        is kept, so a result cut short by a cycle never depends on which receiver was looked up first."""
        key = binding.node.id
        if key in self.origins:
            return self.origins[key]
        if key in seen or len(seen) >= MAX_ALIASES:
            return _Origin.UNKNOWN
        origin = self.origin(binding.value, binding.node, seen | {key})
        if not seen:
            self.origins[key] = origin
        return origin


def _unwrap_object(function: tree_sitter.Node) -> tree_sitter.Node | None:
    """The receiver of the method call target ``function`` (``receiver.method``), unwrapped."""
    receiver = function.child_by_field_name("object")
    return None if receiver is None else _unwrap(receiver)


def _absorbed(found: list[_Found], reader: "_Reader") -> set[int]:
    """The ids of matched nodes that another match takes in through its ``absorbs`` argument."""
    by_node = {f.node.id for f in found}
    absorbed: set[int] = set()
    for f in found:
        check()
        sig = f.match.signature
        if sig.absorbs is None:
            continue
        value = reader.keyword(f.node, sig.absorbs)
        if value is None and sig.absorbs_position is not None:
            value = reader.positional(f.node, sig.absorbs_position)
        if value is None:
            continue
        if value.id in by_node:
            absorbed.add(value.id)
            continue
        key = reader.reference_part(value)
        for scope in _enclosing_scopes(f.node) if key is not None else ():
            earlier = [
                g for g in found if g.variable == key and g.scope == scope and g.node.start_byte < f.node.start_byte
            ]
            if earlier:
                absorbed.add(max(earlier, key=lambda g: g.node.start_byte).node.id)
                break
    return absorbed


def _enclosing_scopes(node: tree_sitter.Node) -> list[int]:
    """The ids of the scopes whose variables ``node`` can see, innermost first: its own scope, then the
    functions around it and the module. A class body around a function is skipped: its names are not
    variables of its methods."""
    ids = [_scope_id(node)]
    parent = node.parent
    while parent is not None:
        if (parent.type == "function_definition" or parent.parent is None) and parent.id not in ids:
            ids.append(parent.id)
        check()
        parent = parent.parent
    return ids


def _innermost(node: tree_sitter.Node, kind: str) -> tree_sitter.Node | None:
    """The nearest ``kind`` node (a function or class definition) enclosing ``node``, or None."""
    parent = node.parent
    while parent is not None:
        if parent.type == kind:
            return parent
        check()
        parent = parent.parent
    return None


def _owner(function: tree_sitter.Node) -> tree_sitter.Node | None:
    """The class a function is a method of (defined straight in its body), or None."""
    parent = function.parent
    if parent is not None and parent.type == "decorated_definition":
        parent = parent.parent
    if parent is not None and parent.type == "block":
        parent = parent.parent
    return parent if parent is not None and parent.type == "class_definition" else None


def _link_crews(
    found: list[_Found], reader: "_Reader", imports: ImportTable, rules: RuleSet
) -> tuple[list[_Found], list[tuple[_Found, tuple[CrewMember, ...]]]]:
    """``found`` with each linked agent given its crew, and the crews that link an agent left out; and the
    crews that name agents from other modules, with those agents."""
    crews = [f for f in found if f.match.signature.condition == Condition.CREW]
    if not crews:
        return found, []
    agents = [f for f in found if f.match.signature.condition != Condition.CREW]
    labels: dict[int, str] = {}
    linking: set[int] = set()
    imported: list[tuple[_Found, tuple[CrewMember, ...]]] = []
    for crew in crews:
        members, elsewhere = _Crew(reader, imports, rules, agents, crew).members()
        if members:
            linking.add(crew.node.id)
            for member in members:
                labels.setdefault(member.node.id, crew.match.name)
        if elsewhere:
            imported.append((crew, elsewhere))
    kept = [
        dataclasses.replace(f, match=dataclasses.replace(f.match, crew=labels[f.node.id])) if f.node.id in labels else f
        for f in found
        if f.node.id not in linking
    ]
    return kept, imported


@dataclass(frozen=True)
class _Crew:
    """Finds the agents one crew links (see the module docstring)."""

    reader: "_Reader"
    imports: ImportTable
    rules: RuleSet
    agents: list[_Found]
    crew: _Found

    def members(self) -> tuple[list[_Found], tuple[CrewMember, ...]]:
        """The agents of the file the crew links, and those it names from other modules."""
        linked: dict[int, _Found] = {}
        elsewhere: dict[CrewMember, None] = {}
        elements: list[tree_sitter.Node] = []
        value = self.reader.keyword(self.crew.node, "agents")
        if value is not None and value.type == "identifier":
            value = self.assigned_list(self.reader.text(value)) or value
        if value is not None and value.type in ("list", "tuple"):
            elements.extend(value.named_children)
        elif value is not None and self.reader.reference_part(value) == "self.agents":
            owner = _innermost(self.crew.node, "class_definition")
            if owner is not None and self.is_project(owner):
                linked.update((a.node.id, a) for a in self.agents if self.agent_method(a, owner) is not None)
        manager = self.reader.keyword(self.crew.node, "manager_agent")
        if manager is not None:
            elements.append(manager)
        for element in elements:
            agents = self.element(element)
            for agent in agents:
                linked.setdefault(agent.node.id, agent)
            if not agents:
                elsewhere.update(dict.fromkeys(self.imported(element)))
        return list(linked.values()), tuple(elsewhere)

    def assigned_list(self, name: str) -> tree_sitter.Node | None:
        """The list or tuple that ``name`` was last assigned, in the crew's own scope, before the crew."""
        scope = self.crew.node.parent
        while scope is not None and scope.type not in _SCOPES and scope.parent is not None:
            check()
            scope = scope.parent
        if scope is None:
            return None
        latest = _last_assignment(self.reader, scope, name, self.crew.node.start_byte)
        return latest if latest is not None and latest.type in ("list", "tuple") else None

    def imported(self, element: tree_sitter.Node) -> list[CrewMember]:
        """The agents of other modules one element of the ``agents=`` list, or ``manager_agent=``, names."""
        reference = self.reader.reference_part(element)
        value = element if reference is None else (self.value(reference, element) or element)
        if value.type != "call":
            return self.resolved(self.reader.reference_part(value), "", value)
        function = value.child_by_field_name("function")
        if function is not None and function.type == "attribute":
            instance, method = function.child_by_field_name("object"), function.child_by_field_name("attribute")
            reference = self.reader.reference_part(instance)
            if reference is not None and instance is not None:
                instance = self.value(reference, instance) or instance
            if instance is not None and method is not None and instance.type == "call":
                found = self.resolved(self.reader.reference(instance.child_by_field_name("function")), "", instance)
                return [CrewMember(m.module, f"{m.place}.{self.reader.text(method)}()") for m in found]
        return self.resolved(self.reader.reference(function), "()", value)

    def resolved(self, reference: str | None, suffix: str, at: tree_sitter.Node) -> list[CrewMember]:
        """What an imported name or dotted name, used at ``at``, stands for, as places in modules (``suffix``
        added). Nothing when its first name is a variable or parameter there, which hides the import."""
        if reference is None or self.binding(reference.split(".", 1)[0], at)[0]:
            return []
        return [CrewMember(s.module, f"{s.name}{suffix}") for s in self.imports.resolve(reference) if s.name]

    def value(self, reference: str, at: tree_sitter.Node) -> tree_sitter.Node | None:
        """What a variable (``x``) or attribute (``self.x``) used at ``at`` was assigned (see ``binding``); the
        last assignment of ``self.x`` in ``at``'s class. None when there is none, or for a parameter."""
        if reference.startswith("self.") and reference.count(".") == 1:
            owner = _innermost(at, "class_definition")
            return None if owner is None else _last_assignment(self.reader, owner, reference, None, methods=True)
        return None if "." in reference else self.binding(reference, at)[1]

    def binding(self, name: str, at: tree_sitter.Node) -> tuple[bool, tree_sitter.Node | None]:
        """Whether ``name``, used at ``at``, is a variable or parameter, and the value it was last assigned.
        The scopes are looked in from ``at``'s own outwards (its enclosing functions, then the module); the
        first that assigns it (before ``at`` in ``at``'s own scope) or has it as a parameter binds it. A
        parameter has no value (None)."""
        scope = at.parent
        while scope is not None and scope.type not in _SCOPES and scope.parent is not None:
            check()
            scope = scope.parent
        outer: list[tree_sitter.Node] = []
        parent = None if scope is None else scope.parent
        while parent is not None:
            if parent.type == "function_definition" or parent.parent is None:
                outer.append(parent)
            check()
            parent = parent.parent
        for i, candidate in enumerate([] if scope is None else [scope, *outer]):
            value = _last_assignment(self.reader, candidate, name, at.start_byte if i == 0 else None)
            if value is not None:
                return True, value
            if candidate.type == "function_definition" and name in self.reader.parameters(candidate):
                return True, None
        return False, None

    @functools.cached_property
    def by_node(self) -> dict[int, list[_Found]]:
        """The agents by the id of their node, to find an agent written in the list in place."""
        found: dict[int, list[_Found]] = {}
        for agent in self.agents:
            found.setdefault(agent.node.id, []).append(agent)
        return found

    def element(self, element: tree_sitter.Node) -> list[_Found]:
        """The agents one element of the ``agents=`` list, or the ``manager_agent=`` value, refers to."""
        check()
        inline = self.by_node.get(element.id, [])
        if inline:
            return inline
        owner = _innermost(self.crew.node, "class_definition")
        if element.type == "call":
            method = self.reader.reference_part(element.child_by_field_name("function"))
            if owner is None or method is None or not method.startswith("self.") or method.count(".") != 1:
                return []
            name = method.removeprefix("self.")
            return [a for a in self.agents if self.agent_method(a, owner) == name]
        reference = self.reader.reference_part(element)
        if reference is None:
            return []
        if reference.startswith("self.") and reference.count(".") == 1:
            if owner is None:
                return []
            return [
                a for a in self.agents if a.variable == reference and _innermost(a.node, "class_definition") == owner
            ]
        if "." in reference:
            return []
        named = [a for a in self.agents if a.variable == reference]
        earlier = [a for a in named if a.scope == self.crew.scope and a.node.start_byte < self.crew.node.start_byte]
        if earlier:
            return [max(earlier, key=lambda a: a.node.start_byte)]
        root = self.crew.node
        while root.parent is not None:
            check()
            root = root.parent
        module = [a for a in named if a.scope == root.id]
        return [max(module, key=lambda a: a.node.start_byte)] if module else []

    def agent_method(self, agent: _Found, owner: tree_sitter.Node) -> str | None:
        """The name of the agent-decorated method of ``owner`` that ``agent`` is in, or None."""
        function = _innermost(agent.node, "function_definition")
        if (
            function is None
            or _owner(function) != owner
            or not self.decorated(function, self.rules.crews.agent_decorators)
        ):
            return None
        name = function.child_by_field_name("name")
        return None if name is None else self.reader.text(name)

    def is_project(self, owner: tree_sitter.Node) -> bool:
        return self.decorated(owner, self.rules.crews.project_decorators)

    def decorated(self, definition: tree_sitter.Node, decorators: frozenset[Symbol]) -> bool:
        """Whether a function or class definition has a decorator that resolves to one of ``decorators``."""
        parent = definition.parent
        if parent is None or parent.type != "decorated_definition":
            return False
        for decorator in parent.named_children:
            if decorator.type != "decorator" or not decorator.named_children:
                continue
            expression = decorator.named_children[0]
            if expression.type == "call":  # ``@agent()``
                expression = expression.child_by_field_name("function") or expression
            reference = self.reader.reference_part(expression)
            if reference is not None and any(s in decorators for s in self.imports.resolve(reference)):
                return True
        return False


def _last_assignment(
    reader: "_Reader", scope: tree_sitter.Node, target: str, before: int | None, *, methods: bool = False
) -> tree_sitter.Node | None:
    """The value of the last assignment to ``target`` (a name, or an attribute chain such as ``self.x``) in
    ``scope``, before byte ``before`` when given. Nested functions and classes are other scopes, not looked
    in, except the methods of a class ``scope`` with ``methods``."""
    latest: tree_sitter.Node | None = None
    latest_start = -1
    stack = list(scope.children)
    steps = 0
    while stack:
        steps += 1
        if steps % WALK_CHECK_EVERY == 0:
            check()
        node = stack.pop()
        if before is not None and node.start_byte >= before:
            continue  # Later code.
        if node.type in _SCOPES and not (methods and node.type == "function_definition" and _owner(node) == scope):
            continue  # A nested function or class: another scope.
        if node.type == "assignment":
            left, right = node.child_by_field_name("left"), node.child_by_field_name("right")
            if (
                left is not None
                and left.type in ("identifier", "attribute")
                and reader.reference_part(left) == target
                and node.start_byte > latest_start
            ):
                latest, latest_start = right, node.start_byte
        stack.extend(node.children)
    return latest


@dataclass(frozen=True)
class _Reader:
    source: bytes

    def text(self, node: tree_sitter.Node) -> str:
        return self.source[node.start_byte : node.end_byte].decode("utf-8", errors="replace")

    def reference(self, node: tree_sitter.Node | None) -> str | None:
        """A name or dotted name (``a.b.C``), seen through a subscript (``Agent[Deps]``); None for anything else,
        or for a name of more than ``MAX_REFERENCE_PARTS`` parts."""
        if node is not None and node.type == "subscript":
            node = node.child_by_field_name("value")
        return self.reference_part(node)

    def reference_part(self, node: tree_sitter.Node | None) -> str | None:
        """Like ``reference`` but without the subscript: ``a[0].B`` is not a dotted name."""
        parts: list[str] = []
        while node is not None and node.type == "attribute":
            attr = node.child_by_field_name("attribute")
            if attr is None or len(parts) >= MAX_REFERENCE_PARTS - 1:
                return None
            parts.append(self.text(attr))
            node = node.child_by_field_name("object")
        if node is None or node.type != "identifier":
            return None
        parts.append(self.text(node))
        return ".".join(reversed(parts))

    def find(
        self, reference: str | None, imports: ImportTable, rules: RuleSet, shapes: tuple[Shape, ...]
    ) -> Signature | None:
        if reference is None:
            return None
        for symbol in imports.resolve(reference):
            sig = rules.find(symbol, shapes)
            if sig is not None:
                return sig
        return None

    def scope_names(self, scopes: list[tree_sitter.Node]) -> list[str]:
        names = (s.child_by_field_name("name") for s in scopes)
        return [self.text(n) if n is not None else "_" for n in names]

    def call(
        self,
        node: tree_sitter.Node,
        path: str,
        imports: ImportTable,
        rules: RuleSet,
        is_local: Callable[[str], bool] | None = None,
        extensions: Mapping[str, Signature] | None = None,
        receivers: "_Receivers | None" = None,
    ) -> _Found | None:
        function = node.child_by_field_name("function")
        sig = self.find(self.reference(function), imports, rules, _CALL_SHAPES)
        if sig is None and extensions and function is not None and function.type == "attribute":
            sig = self.extension(function, imports, rules, extensions, receivers)
        if sig is None:
            return None
        if sig.condition == Condition.DEPENDENCY and is_local is not None:
            parts = sig.symbol.module.split(".")
            if any(is_local(".".join(parts[:n])) for n in range(1, len(parts) + 1)):
                return None
        if sig.requires is not None:
            required = self.keyword(node, sig.requires)
            if required is None or required.type in ("false", "none"):
                return None
        scopes = _scopes(node)
        path_names = self.scope_names(scopes)
        literal = self.literal(self.keyword(node, "name"))
        name = literal or self.assigned_to(node)
        if name is not None:
            qualified = ".".join([*path_names, name])
        else:
            functions = [i for i, s in enumerate(scopes) if s.type == "function_definition"]
            crew = sig.condition == Condition.CREW
            method_of = _owner(scopes[functions[-1]]) if crew and functions else None
            if method_of is not None:  # A crew built in a method is named after its class.
                at = scopes.index(method_of)
                name, qualified = path_names[at], ".".join(path_names[: at + 1])
            elif functions:
                name, qualified = path_names[functions[-1]], ".".join(path_names[: functions[-1] + 1])
            elif crew and scopes:
                name, qualified = path_names[-1], ".".join(path_names)
            else:
                name = f"{sig.framework}-{'crew' if crew else 'agent'}"
                qualified = ".".join([*path_names, name])
        model = self.model(self.keyword(node, "model")) or self.model(self.keyword(node, "llm"))
        tools = self.tool_names(self.keyword(node, "tools"))
        match = Match(sig, path, node.start_point[0] + 1, name, qualified, model, tools, named=literal is not None)
        return _Found(node, match, _scope_id(node), self.assigned_target(node))

    def extension(
        self,
        function: tree_sitter.Node,
        imports: ImportTable,
        rules: RuleSet,
        extensions: Mapping[str, Signature],
        receivers: "_Receivers | None",
    ) -> Signature | None:
        """The ``Shape.EXTENSION`` signature that the method call target ``function`` (``receiver.method``)
        names, or None when there is none or the receiver is another package's client (``RuleSet.others``),
        as ``receivers`` judges it where it is used."""
        method = function.child_by_field_name("attribute")
        receiver = function.child_by_field_name("object")
        sig = None if method is None else extensions.get(self.text(method))
        if sig is None or receiver is None:
            return None
        if receivers is None:
            return None if self.other_client(receiver, imports, rules) else sig
        return None if receivers.origin(receiver, function) is _Origin.OTHER else sig

    def other_client(self, node: tree_sitter.Node, imports: ImportTable, rules: RuleSet) -> bool:
        """Whether the expression ``node`` is another package's client (``RuleSet.others``) by its own text:
        its last name is listed (``agents``, ``project_client.agents``), or it constructs a listed class
        (``AgentsClient(...)``), also awaited. ``_Receivers`` looks at its binding first."""
        node = _unwrap(node)
        if node.type in ("identifier", "attribute"):
            last = node if node.type == "identifier" else node.child_by_field_name("attribute")
            return last is not None and self.text(last) in rules.others.names
        if node.type == "call" and rules.others.classes:
            reference = self.reference(node.child_by_field_name("function"))
            return reference is not None and any(s in rules.others.classes for s in imports.resolve(reference))
        return False

    def wires(self, call: tree_sitter.Node, imports: ImportTable, rules: RuleSet) -> Wiring | None:
        """What ``call`` wires tools as: a call of a ``wiring.calls`` symbol or of a ``wiring.methods`` method."""
        function = call.child_by_field_name("function")
        if function is None:
            return None
        if function.type == "attribute":
            attribute = function.child_by_field_name("attribute")
            if attribute is not None and self.text(attribute) in rules.wiring.methods:
                return Wiring.BIND_TOOLS
        reference = self.reference(function)
        if reference is not None and any(s in rules.wiring.calls for s in imports.resolve(reference)):
            return Wiring.TOOL_NODE
        return None

    def wiring_reference(
        self,
        node: tree_sitter.Node,
        parent: tree_sitter.Node | None,
        imports: ImportTable,
        rules: RuleSet,
        bound: set[str],
        wildcard: bool,
    ) -> bool:
        """Whether a whole name or dotted name (not part of a longer one, nor in an import) refers to a
        ``wiring.references`` symbol. Only names an import binds, or any with a wildcard import, are resolved.
        ``parent`` is the node's parent, from the walk."""
        if parent is not None and parent.type in ("attribute", *_IMPORT_PARTS):
            return False
        leading = node
        while leading.type == "attribute" and (inner := leading.child_by_field_name("object")) is not None:
            leading = inner
        if leading.type != "identifier" or (not wildcard and self.text(leading) not in bound):
            return False
        reference = self.reference_part(node)
        return reference is not None and any(s in rules.wiring.references for s in imports.resolve(reference))

    def subclass(self, node: tree_sitter.Node, path: str, imports: ImportTable, rules: RuleSet) -> _Found | None:
        name_node, bases = node.child_by_field_name("name"), node.child_by_field_name("superclasses")
        if name_node is None or bases is None:
            return None
        for base in bases.named_children:
            if base.type == "keyword_argument":  # metaclass=...
                continue
            sig = self.find(self.reference(base), imports, rules, _CLASS_SHAPES)
            if sig is not None:
                name = self.text(name_node)
                qualified = ".".join([*self.scope_names(_scopes(node)), name])
                return _Found(node, Match(sig, path, node.start_point[0] + 1, name, qualified), _scope_id(node))
        return None

    def parameters(self, function: tree_sitter.Node) -> set[str]:
        """The names of a function definition's parameters (``x``, ``x: T``, ``x=1``, ``*args``, ``**kw``)."""
        names: set[str] = set()
        parameters = function.child_by_field_name("parameters")
        for parameter in parameters.named_children if parameters is not None else ():
            node: tree_sitter.Node | None = parameter
            while node is not None and node.type != "identifier":
                node = node.child_by_field_name("name") or next(
                    (c for c in node.named_children if c.type in ("identifier", *_SPLATS)), None
                )
            if node is not None:
                names.add(self.text(node))
        return names

    def keyword(self, call: tree_sitter.Node, name: str) -> tree_sitter.Node | None:
        """The value of keyword argument ``name`` in a call, or None."""
        arguments = call.child_by_field_name("arguments")
        if arguments is None or arguments.type != "argument_list":
            return None
        for argument in arguments.named_children:
            if argument.type == "keyword_argument":
                key = argument.child_by_field_name("name")
                if key is not None and self.text(key) == name:
                    return argument.child_by_field_name("value")
        return None

    def positional(self, call: tree_sitter.Node, index: int) -> tree_sitter.Node | None:
        """The positional argument at ``index`` in a call, or None."""
        arguments = call.child_by_field_name("arguments")
        if arguments is None or arguments.type != "argument_list":
            return None
        values = [a for a in arguments.named_children if a.type not in ("keyword_argument", "comment")]
        return values[index] if index < len(values) else None

    def assigned_target(self, call: tree_sitter.Node) -> str | None:
        """What ``call`` is assigned to, as written: ``x`` or an attribute chain such as ``self.x``, also as a
        value of a conditional expression (``x = call if test else other``) and awaited (``x = await call``)."""
        node, parent = call, call.parent
        while parent is not None and (
            parent.type == "await" or (parent.type == "conditional_expression" and _outcome(parent, node))
        ):
            check()
            node, parent = parent, parent.parent
        if parent is None or parent.type != "assignment" or parent.child_by_field_name("right") != node:
            return None
        return self.reference_part(parent.child_by_field_name("left"))

    def assigned_to(self, call: tree_sitter.Node) -> str | None:
        """The name ``call`` is assigned to: ``x = call`` and ``self.x = call`` both give ``x``."""
        target = self.assigned_target(call)
        return None if target is None else target.rsplit(".", 1)[-1]

    def model(self, node: tree_sitter.Node | None) -> str | None:
        """A model name from a string literal; None for a URL, an address or anything with whitespace."""
        value = self.literal(node)
        if value is None or "://" in value or "@" in value or any(c.isspace() for c in value):
            return None
        return value

    def literal(self, node: tree_sitter.Node | None) -> str | None:
        """The value of a short, single-line, plain string literal, or None for anything else."""
        if node is None or node.type != "string" or not node.children:
            return None
        prefix = self.text(node.children[0]).lower()
        if "b" in prefix or any(c.type == "interpolation" for c in node.named_children):
            return None
        value = "".join(self.text(c) for c in node.named_children if c.type == "string_content").strip()
        if not plain_literal(value):
            return None
        return value

    def tool_names(self, node: tree_sitter.Node | None) -> tuple[str, ...]:
        """The plain identifiers in a ``tools=[...]`` list, in order, without repeats."""
        if node is None or node.type != "list":
            return ()
        names = dict.fromkeys(self.text(c) for c in node.named_children if c.type == "identifier")
        return tuple(names)[:MAX_TOOLS]

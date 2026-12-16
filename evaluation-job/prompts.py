# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs LLC licenses this file to you under the Apache License,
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

"""
Fills in custom judge prompts. A prompt is text with {field} placeholders from a fixed list:
{trace.output}, {agent_trace.format_steps()}, {len(llm_span.input)}, or a setting of the evaluator
such as {domain}. {{ and }} stand for { and }.

Nothing in a prompt is evaluated. A placeholder that isn't on the list is refused. Trace content is
fenced as untrusted; numbers and the evaluator's own settings are not.
"""

from typing import Any, Callable, Dict, List, Mapping, Optional, Tuple

from amp_evaluation.evaluators.base import MAX_UNTRUSTED_BLOCK_CHARS, MAX_UNTRUSTED_CHARS, fence_untrusted
from amp_evaluation.trace.models import AgentTrace, LLMSpan, Trace

# The variable each level's prompt uses, and the attributes and methods it may name.
_VARIABLES = {
    "trace": "trace",
    "agent": "agent_trace",
    "llm": "llm_span",
}
_FIELDS = {
    "trace": (
        "input output spans metrics trace_id",
        "format_evidence format_spans get_agents get_llm_calls get_retrievals get_tool_calls",
    ),
    "agent": (
        "input output steps agent_name model system_prompt available_tools metrics",
        "format_steps format_tools get_error_steps get_llm_steps get_sub_agents get_tool_steps",
    ),
    "llm": (
        "input output available_tools model vendor temperature metrics",
        "format_messages format_tools get_assistant_messages get_system_messages get_tool_messages get_user_messages",
    ),
}
_BLOCKS = {"format_evidence", "format_spans", "format_steps", "format_messages"}
# The most characters a filled-in prompt may have.
MAX_PROMPT_CHARS = 500_000


class PromptError(ValueError):
    """The prompt can't be filled in."""


Getter = Callable[[Any], Any]


def _attribute(name: str) -> Getter:
    return lambda obj: getattr(obj, name)


def _method(name: str) -> Getter:
    return lambda obj: getattr(obj, name)()


def _length(get: Getter) -> Getter:
    return lambda obj: len(get(obj))


def _getters(level: str) -> Dict[str, Tuple[Getter, int]]:
    """Each placeholder a level's prompt may use, with how to read it and how much of it to show."""
    variable = _VARIABLES[level]
    attributes, methods = _FIELDS[level]
    getters: Dict[str, Tuple[Getter, int]] = {}
    for name in attributes.split():
        getters[f"{variable}.{name}"] = (_attribute(name), MAX_UNTRUSTED_CHARS)
    for name in methods.split():
        getters[f"{variable}.{name}()"] = (
            _method(name),
            MAX_UNTRUSTED_BLOCK_CHARS if name in _BLOCKS else MAX_UNTRUSTED_CHARS,
        )
    for key, (get, _) in list(getters.items()):
        getters[f"len({key})"] = (_length(get), 0)
    return getters


def _split(template: str) -> List[Tuple[bool, str]]:
    """The template as (is_field, text) parts."""
    parts: List[Tuple[bool, str]] = []
    text: List[str] = []
    i = 0
    while i < len(template):
        c = template[i]
        if c in "{}" and template.startswith(c * 2, i):
            text.append(c)
            i += 2
        elif c == "{":
            end = template.find("}", i + 1)
            if end == -1:
                raise PromptError("a { in the prompt has no matching }")
            name = template[i + 1 : end].strip()
            if "{" in name:
                raise PromptError("a { in the prompt has no matching }")
            parts.append((False, "".join(text)))
            parts.append((True, name))
            text = []
            i = end + 1
        elif c == "}":
            raise PromptError("a } in the prompt has no matching {; write }} for a brace")
        else:
            text.append(c)
            i += 1
    parts.append((False, "".join(text)))
    return parts


def _show(value: Any, limit: int) -> str:
    if isinstance(value, (int, float)) and not isinstance(value, bool):
        return str(value)
    return fence_untrusted(value, limit or MAX_UNTRUSTED_CHARS)


def compile_prompt(template: str, level: str, settings: Mapping[str, Any]) -> Callable[[Any], str]:
    """Checks every placeholder now, and gives a function that fills the prompt in for one trace or span."""
    if not template or not template.strip():
        raise PromptError("the prompt is empty")
    if level not in _VARIABLES:
        raise PromptError(f"unknown level {level!r}")
    getters = _getters(level)
    pieces: List[Tuple[Optional[Tuple[Getter, int]], str]] = []
    for is_field, text in _split(template):
        if not is_field:
            pieces.append((None, text))
        elif text in getters:
            pieces.append((getters[text], text))
        elif text.isidentifier() and text in settings:
            pieces.append((None, str(settings[text])))
        else:
            known = ", ".join(f"{{{name}}}" for name in getters if not name.startswith("len("))
            raise PromptError(f"{{{text[:80]}}} is not a field a {level} prompt can use. Fields: {known}")

    def fill(obj: Any) -> str:
        out, size = [], 0
        for getter, text in pieces:
            if getter is not None:
                get, limit = getter
                try:
                    text = _show(get(obj), limit)
                except Exception as e:
                    raise PromptError(f"{{{text}}} could not be read: {type(e).__name__}") from None
            size += len(text)
            if size > MAX_PROMPT_CHARS:
                raise PromptError(f"the filled-in prompt is longer than {MAX_PROMPT_CHARS} characters")
            out.append(text)
        return "".join(out)

    return fill


def judge_function(fill: Callable[[Any], str], level: str) -> Callable[..., str]:
    """A prompt function whose first parameter's type tells the library the level."""
    if level == "agent":

        def build_agent(agent_trace: AgentTrace, task=None) -> str:
            return fill(agent_trace)

        return build_agent
    if level == "llm":

        def build_llm(llm_span: LLMSpan, task=None) -> str:
            return fill(llm_span)

        return build_llm

    def build_trace(trace: Trace, task=None) -> str:
        return fill(trace)

    return build_trace

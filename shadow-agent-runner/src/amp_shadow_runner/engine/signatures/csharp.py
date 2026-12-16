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

"""C# agent signatures: Semantic Kernel agents and the Microsoft Agent Framework.

A class counts as the framework's only when its namespace is imported (see ``Condition.NAMESPACE``): the
file's ``using`` directives, the ``global using`` directives of every ``.cs`` file of its project, and the
``<Using Include="..."/>`` items of its ``.csproj``, or a fully qualified name. The same class name with
none of these is Not sure: a lookalike class of the codebase's own. The .NET SDK's implicit usings never
include these namespaces, so they are not added.

Extension methods cannot be resolved by type, so one counts only with a ``using`` of its signature's
namespace (or a namespace under it) in scope, and is no match without one. The Agent Framework's
``CreateAIAgent`` and ``AsAIAgent`` (on a chat client), ``AsHarnessAgent`` and the hosting
``AddAIAgent(name, instructions)`` count with a ``using`` of ``Microsoft.Agents.AI``. ``AddAIAgent`` counts
only when its second argument is a string literal (``INSTRUCTION_OVERLOADS``): its other overloads take a
delegate or a service key, and an agent built in a delegate is found on its own. The framework declares
most of its client extensions in the client libraries' own namespaces (``Microsoft.Extensions.AI``,
``OpenAI`` and the namespaces under it, ``Anthropic``, ``GitHub.Copilot`` and the namespaces under them), so
code may call them with only such a ``using``; under those namespaces ``CreateAIAgent``, ``AsAIAgent`` and
``AsHarnessAgent`` are ``Condition.DEPENDENCY`` signatures: proven only when the nearest project file
declares a ``Microsoft.Agents.AI`` package, else Not sure. With both kinds of ``using`` in scope, the
``Microsoft.Agents.AI`` signature, listed first, applies. The Azure AI client namespaces
(``Azure.AI.Projects``, ``Azure.AI.Agents.Persistent``) are not among them: there ``AsAIAgent`` mostly wraps
an agent already hosted in Foundry, which the platform scan lists.

An extension called on a variable the file assigns an agent it found to (Semantic Kernel's
``skAgent.AsAIAgent()`` bridge) wraps that agent, so it is not counted again. ``AsAIAgent`` on another
client of an agent hosted elsewhere (an A2A client, or a Foundry agent record under ``using
Microsoft.Agents.AI``) still counts: the receiver's type cannot be told.

Left out on purpose: orchestration (Semantic Kernel ``AgentGroupChat`` and the orchestration classes, Agent
Framework workflows), whose agents are found on their own; and classes deriving from an agent class.

Every signature is from rule pack 1 (``Signature.since``) except those pack 5 added: ``HarnessAgent``,
``AsHarnessAgent``, ``AddAIAgent``, and the Agent Framework extensions under the client namespaces.
"""

from amp_shadow_runner.engine.imports import Symbol
from amp_shadow_runner.engine.signatures import (
    Condition,
    Framework,
    RuleSet,
    Shape,
    Signature,
    added_in,
    conditional_calls,
)

_SK_OPENAI = "Microsoft.SemanticKernel.Agents.OpenAI"
_MAF = "Microsoft.Agents.AI"
_MAF_CLIENT_NAMESPACES = ("Microsoft.Extensions.AI", "OpenAI", "Anthropic", "GitHub.Copilot")
"""The namespaces of the client libraries whose Agent Framework extensions build an agent from a client. Each
also covers the namespaces under it (``OpenAI.Chat``, ``OpenAI.Responses``, ``Anthropic.Services``,
``GitHub.Copilot.SDK``), as an extension signature's namespace does."""

INSTRUCTION_OVERLOADS = frozenset({"AddAIAgent"})
"""Extension methods that count only when their second argument is a string literal: the hosting
``AddAIAgent(name, instructions)``, not ``AddAIAgent(name, (sp, key) => agent)``."""

CSHARP = RuleSet(
    frameworks=(
        Framework(
            "semantic-kernel", ("Microsoft.SemanticKernel",), ("Microsoft.SemanticKernel", "Microsoft.SemanticKernel.*")
        ),
        Framework("microsoft-agent-framework", (_MAF,), (_MAF, f"{_MAF}.*")),
    ),
    signatures=(
        # Semantic Kernel agents (Microsoft.SemanticKernel.Agents.Core, .OpenAI and .AzureAI packages).
        *conditional_calls(
            "semantic-kernel", "Microsoft.SemanticKernel.Agents", "ChatCompletionAgent", condition=Condition.NAMESPACE
        ),
        *conditional_calls(
            "semantic-kernel", _SK_OPENAI, "OpenAIAssistantAgent", "OpenAIResponseAgent", condition=Condition.NAMESPACE
        ),
        Signature(
            "semantic-kernel",
            Symbol(f"{_SK_OPENAI}.OpenAIAssistantAgent", "CreateAsync"),
            Shape.FACTORY,
            condition=Condition.NAMESPACE,
        ),
        *conditional_calls(
            "semantic-kernel", "Microsoft.SemanticKernel.Agents.AzureAI", "AzureAIAgent", condition=Condition.NAMESPACE
        ),
        # Microsoft Agent Framework: the agent class, and the extension methods that build one from a chat client.
        *conditional_calls("microsoft-agent-framework", _MAF, "ChatClientAgent", condition=Condition.NAMESPACE),
        Signature("microsoft-agent-framework", Symbol(_MAF, "CreateAIAgent"), Shape.EXTENSION),
        Signature("microsoft-agent-framework", Symbol(_MAF, "AsAIAgent"), Shape.EXTENSION),
        *added_in(
            5,
            # The harness agent (Microsoft.Agents.AI.Harness), and the hosting registration of an agent.
            *conditional_calls("microsoft-agent-framework", _MAF, "HarnessAgent", condition=Condition.NAMESPACE),
            Signature("microsoft-agent-framework", Symbol(_MAF, "AsHarnessAgent"), Shape.EXTENSION),
            Signature("microsoft-agent-framework", Symbol(_MAF, "AddAIAgent"), Shape.EXTENSION),
            # The same extensions under the namespaces they are declared in, with an Agent Framework package.
            *(
                Signature(
                    "microsoft-agent-framework",
                    Symbol(namespace, method),
                    Shape.EXTENSION,
                    condition=Condition.DEPENDENCY,
                )
                for namespace in _MAF_CLIENT_NAMESPACES
                for method in ("AsAIAgent", "CreateAIAgent")
            ),
            Signature(
                "microsoft-agent-framework",
                Symbol("Microsoft.Extensions.AI", "AsHarnessAgent"),
                Shape.EXTENSION,
                condition=Condition.DEPENDENCY,
            ),
        ),
    ),
)
"""The C# signatures."""

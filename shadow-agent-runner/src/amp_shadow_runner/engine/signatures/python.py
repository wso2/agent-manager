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

"""Python agent signatures.

Each symbol is listed at the paths code imports it from: the public path, and the defining module where
code commonly imports that instead. Old and new paths are both listed, since ``ImportTable`` keeps every
fallback import.

Most signatures always prove an agent. The conditional ones (see ``Condition``):

- a LangGraph ``StateGraph`` or ``MessageGraph`` is proven only when wired to tools: a ``ToolNode(...)``
  call or a ``tools_condition`` reference in its file or one import hop away, or a ``.bind_tools(...)`` call
  in its own file, in a file that imports a ``langchain*`` or ``langgraph*`` module. A plain workflow graph
  may be no agent;
- an OpenAI Agents SDK ``Agent``, ``SandboxAgent`` (``agents.sandbox``) or ``RealtimeAgent``
  (``agents.realtime``) is imported from the ``agents`` package, a name local packages use too, so it is proven
  only when the nearest manifest declares ``openai-agents``, and is no match when ``agents`` is a module of the
  repository. ``Runner.run(...)`` only runs an agent, so it is not one;
- a CrewAI ``Crew`` labels the agents it links with ``crew``; one that links none is Not sure itself;
- a CrewAI loader (``load_crew``, ``load_agent``, ``load_agent_project`` and the like, from ``crewai.project``)
  builds a crew or agent from JSON or YAML files that are not read, so it is proven only when the nearest
  manifest declares ``crewai``. The files themselves are not found without such a call.

The Microsoft Agent Framework builds an agent with its ``Agent`` or ``RawAgent`` class (``ChatAgent`` before
1.0.0b260210), a class derived from ``BaseAgent`` (a custom agent, as for Google ADK), or a chat client's
``as_agent`` method (``create_agent`` before 1.0.0b260116); its Azure AI providers (``AzureAIAgentsProvider``,
``AzureAIProjectAgentProvider``) have both methods. Those methods cannot be resolved by type, so they are
``Shape.EXTENSION`` signatures: any object's ``.create_agent(...)`` or ``.as_agent(...)`` counts, but only in a
file that imports ``agent_framework`` (or a module under it), and is no match without one. That includes a
workflow's ``as_agent()``, which runs the workflow as an agent, so an orchestrating workflow and the agents in
it are each found. The Azure AI Agents client's own ``create_agent`` (``AgentsClient``, or
``project_client.agents``), which such a file often calls too, is no match (``RuleSet.others``).

Left out on purpose:

- classes that do not need a model: AutoGen ``UserProxyAgent`` and ``CodeExecutorAgent``, and AutoGen
  ``ConversableAgent`` unless it is constructed with an ``llm_config`` (a human proxy has none or ``False``);
- orchestrators whose sub-agents are found on their own: ADK ``SequentialAgent``, ``ParallelAgent`` and
  ``LoopAgent``, and the LlamaIndex ``AgentWorkflow`` constructor. ``AgentWorkflow.from_tools_or_functions``
  stays: it builds its own agent from the tools and an LLM;
- the LangChain ``create_*_agent`` functions other than the common ones and the toolkit agents above:
  ``create_json_chat_agent``, ``create_xml_agent`` and the like, which an ``AgentExecutor`` that is found
  runs. The vectorstore and conversational retrieval agents (``create_vectorstore_agent``,
  ``create_vectorstore_router_agent``, ``create_conversational_retrieval_agent``) build their own
  ``AgentExecutor``, so they are not found yet;
- Semantic Kernel's orchestrations and group chats, whose agents are found on their own; its
  ``AutoGenConversableAgent``, which wraps an AutoGen agent found on its own; and its ``BedrockAgent`` and
  ``CopilotStudioAgent``, clients of agents hosted elsewhere. The C# rules leave out the same classes. Agents
  built from a YAML spec (``AgentRegistry.create_from_yaml``, ``<Agent>.from_yaml``) are not found either;
- the Microsoft Agent Framework's clients of agents hosted elsewhere (``FoundryAgent``, ``A2AAgent``), as for
  Semantic Kernel.

Every signature is from rule pack 1 (``Signature.since``) except the Semantic Kernel ones (pack 2), the
OpenAI Agents SDK ``SandboxAgent`` and ``RealtimeAgent`` (pack 3), the Microsoft Agent Framework ones
(pack 4), and those pack 5 added: Deep Agents ``create_deep_agent``, the LangChain toolkit agents of
langchain-community and langchain-experimental, the LangGraph supervisor, the CrewAI loaders, the AG2 ``Agent``
(``ag2``, and ``autogen.beta``), LlamaIndex ``CodeActAgent`` from ``llama_index.core.agent``, the Microsoft
Agent Framework's ``create_harness_agent``, and the Claude Agent SDK's ``query``, which runs an agent.
"""

from amp_shadow_runner.engine.imports import Symbol
from amp_shadow_runner.engine.signatures import (
    Condition,
    CrewLinking,
    Framework,
    OtherClients,
    RuleSet,
    Shape,
    Signature,
    ToolWiring,
    added_in,
    agent_class,
    agent_classes,
    base_classes,
    classmethod_factories,
    conditional_calls,
    conditional_class,
    factories,
)

_LANGCHAIN_FACTORIES = (
    "create_react_agent",
    "create_tool_calling_agent",
    "create_openai_functions_agent",
    "create_openai_tools_agent",
    "create_structured_chat_agent",
    "initialize_agent",
)
# The LangChain toolkit agents of langchain-community, each defined in its own module under agent_toolkits.
_COMMUNITY_TOOLKIT_AGENTS = {
    "create_sql_agent": "sql.base",
    "create_json_agent": "json.base",
    "create_openapi_agent": "openapi.base",
    "create_spark_sql_agent": "spark_sql.base",
    "create_pbi_agent": "powerbi.base",
    "create_pbi_chat_agent": "powerbi.chat_base",
}
# The LangChain toolkit agents of langchain-experimental (create_python_agent is not in its agents package).
_EXPERIMENTAL_TOOLKIT_AGENTS = {
    "create_pandas_dataframe_agent": "pandas.base",
    "create_csv_agent": "csv.base",
    "create_python_agent": "python.base",
    "create_spark_dataframe_agent": "spark.base",
    "create_xorbits_agent": "xorbits.base",
}
_LANGCHAIN_TOOLKIT_EXPORTS = (
    "langchain.agents",
    "langchain.agents.agent_toolkits",
    "langchain_classic.agents",
    "langchain_classic.agents.agent_toolkits",
)
_CREWAI_LOADERS = {
    "load_crew": "crew_loader",
    "load_crew_and_kickoff": "crew_loader",
    "load_agent": "json_loader",
    "load_agent_from_definition": "json_loader",
    "load_agent_project": "agent_project",
}

PYTHON = RuleSet(
    frameworks=(
        Framework(
            "langchain",
            (
                "langchain",
                "langchain_classic",
                "langchain_core",
                "langchain_community",
                "langchain_experimental",
                "deepagents",
            ),
            ("langchain", "langchain-classic", "langchain-community", "langchain-experimental", "deepagents"),
        ),
        Framework(
            "langgraph",
            ("langgraph", "langgraph_supervisor"),
            ("langgraph", "langgraph-prebuilt", "langgraph-supervisor"),
        ),
        Framework("crewai", ("crewai",), ("crewai",)),
        Framework("strands", ("strands",), ("strands-agents",)),
        Framework("google-adk", ("google.adk",), ("google-adk",)),
        Framework(
            "autogen", ("autogen", "autogen_agentchat", "ag2"), ("pyautogen", "autogen", "ag2", "autogen-agentchat")
        ),
        Framework("llama-index", ("llama_index",), ("llama-index", "llama-index-core", "llama-index-agent-openai")),
        Framework("pydantic-ai", ("pydantic_ai",), ("pydantic-ai", "pydantic-ai-slim")),
        Framework("smolagents", ("smolagents",), ("smolagents",)),
        Framework("semantic-kernel", ("semantic_kernel",), ("semantic-kernel",)),
        Framework("openai-agents", ("agents",), ("openai-agents",)),
        Framework("microsoft-agent-framework", ("agent_framework",), ("agent-framework", "agent-framework-*")),
        Framework("claude-agent-sdk", ("claude_agent_sdk",), ("claude-agent-sdk",)),
    ),
    signatures=(
        # LangChain: the legacy agents (langchain 0.x, and langchain_classic since 1.0), and create_agent (1.0).
        *agent_class(
            "langchain", "langchain.agents", "AgentExecutor", factories=("from_agent_and_tools",), absorbs="agent"
        ),
        *agent_class(
            "langchain", "langchain.agents.agent", "AgentExecutor", factories=("from_agent_and_tools",), absorbs="agent"
        ),
        *agent_class(
            "langchain",
            "langchain_classic.agents",
            "AgentExecutor",
            factories=("from_agent_and_tools",),
            absorbs="agent",
        ),
        *factories("langchain", "langchain.agents", "create_agent", *_LANGCHAIN_FACTORIES),
        *factories("langchain", "langchain_classic.agents", *_LANGCHAIN_FACTORIES),
        *factories("langchain", "langchain.agents.react.agent", "create_react_agent"),
        *factories("langchain", "langchain.agents.tool_calling_agent.base", "create_tool_calling_agent"),
        *factories("langchain", "langchain.agents.openai_functions_agent.base", "create_openai_functions_agent"),
        *factories("langchain", "langchain.agents.openai_tools.base", "create_openai_tools_agent"),
        *factories("langchain", "langchain.agents.structured_chat.base", "create_structured_chat_agent"),
        *factories("langchain", "langchain.agents.initialize", "initialize_agent"),
        # LangGraph's prebuilt ReAct agent, and graphs (proven only when wired to tools).
        *factories("langgraph", "langgraph.prebuilt", "create_react_agent"),
        *factories("langgraph", "langgraph.prebuilt.chat_agent_executor", "create_react_agent"),
        *conditional_calls("langgraph", "langgraph.graph", "StateGraph", "MessageGraph", condition=Condition.TOOLS),
        *conditional_calls("langgraph", "langgraph.graph.state", "StateGraph", condition=Condition.TOOLS),
        *conditional_calls("langgraph", "langgraph.graph.message", "MessageGraph", condition=Condition.TOOLS),
        # CrewAI, and the crews that link its agents.
        *agent_classes("crewai", "crewai", "Agent"),
        *agent_classes("crewai", "crewai.agent", "Agent"),
        *conditional_calls("crewai", "crewai", "Crew", condition=Condition.CREW),
        *conditional_calls("crewai", "crewai.crew", "Crew", condition=Condition.CREW),
        # Strands Agents
        *agent_classes("strands", "strands", "Agent"),
        *agent_classes("strands", "strands.agent", "Agent"),
        *agent_classes("strands", "strands.agent.agent", "Agent"),
        # Google ADK. ``Agent`` is ``LlmAgent``; a custom agent derives from ``BaseAgent``.
        *agent_classes("google-adk", "google.adk", "Agent"),
        *agent_classes("google-adk", "google.adk.agents", "Agent", "LlmAgent"),
        *agent_classes("google-adk", "google.adk.agents.llm_agent", "Agent", "LlmAgent"),
        *base_classes("google-adk", "google.adk.agents", "BaseAgent"),
        *base_classes("google-adk", "google.adk.agents.base_agent", "BaseAgent"),
        # AutoGen 0.2 (pyautogen, ag2) and AgentChat 0.4+.
        *agent_classes("autogen", "autogen", "AssistantAgent"),
        *agent_classes("autogen", "autogen.agentchat", "AssistantAgent"),
        *agent_classes("autogen", "autogen.agentchat.assistant_agent", "AssistantAgent"),
        *conditional_class("autogen", "autogen", "ConversableAgent", requires="llm_config"),
        *conditional_class("autogen", "autogen.agentchat", "ConversableAgent", requires="llm_config"),
        *conditional_class("autogen", "autogen.agentchat.conversable_agent", "ConversableAgent", requires="llm_config"),
        *agent_classes("autogen", "autogen_agentchat.agents", "AssistantAgent"),
        # LlamaIndex: the workflow agents (0.12+, exported from llama_index.core.agent since 0.13), the
        # earlier ReActAgent and FunctionCallingAgent, and the legacy OpenAIAgent.
        *agent_class("llama-index", "llama_index.core.agent", "ReActAgent", factories=("from_tools",)),
        *agent_class("llama-index", "llama_index.core.agent", "FunctionCallingAgent", factories=("from_tools",)),
        *agent_classes("llama-index", "llama_index.core.agent", "FunctionAgent"),
        *classmethod_factories("llama-index", "llama_index.core.agent", "AgentWorkflow", "from_tools_or_functions"),
        *agent_class("llama-index", "llama_index.core.agent.react", "ReActAgent", factories=("from_tools",)),
        *agent_classes("llama-index", "llama_index.core.agent.workflow", "FunctionAgent", "ReActAgent", "CodeActAgent"),
        *classmethod_factories(
            "llama-index", "llama_index.core.agent.workflow", "AgentWorkflow", "from_tools_or_functions"
        ),
        *agent_class("llama-index", "llama_index.agent.openai", "OpenAIAgent", factories=("from_tools",)),
        *agent_class("llama-index", "llama_index.agent", "OpenAIAgent", factories=("from_tools",)),
        *agent_class("llama-index", "llama_index.agent", "ReActAgent", factories=("from_tools",)),
        # Pydantic AI
        *agent_classes("pydantic-ai", "pydantic_ai", "Agent"),
        *agent_classes("pydantic-ai", "pydantic_ai.agent", "Agent"),
        # smolagents
        *agent_classes("smolagents", "smolagents", "CodeAgent", "ToolCallingAgent"),
        *agent_classes("smolagents", "smolagents.agents", "CodeAgent", "ToolCallingAgent"),
        # Semantic Kernel agents: exported from semantic_kernel.agents, and the modules that define them. The 1.2x
        # releases exported the assistants and AzureAIAgent only from semantic_kernel.agents.open_ai and .azure_ai
        # (both empty now), defined the OpenAI assistant in open_ai_assistant_agent, and built the assistants with
        # ``await <Agent>.create(...)``.
        *added_in(
            2,
            *agent_classes(
                "semantic-kernel",
                "semantic_kernel.agents",
                "ChatCompletionAgent",
                "AzureAIAgent",
                "OpenAIAssistantAgent",
                "AzureAssistantAgent",
                "OpenAIResponsesAgent",
                "AzureResponsesAgent",
            ),
            *agent_classes(
                "semantic-kernel", "semantic_kernel.agents.chat_completion.chat_completion_agent", "ChatCompletionAgent"
            ),
            *agent_classes("semantic-kernel", "semantic_kernel.agents.azure_ai", "AzureAIAgent"),
            *agent_classes("semantic-kernel", "semantic_kernel.agents.azure_ai.azure_ai_agent", "AzureAIAgent"),
            *agent_class(
                "semantic-kernel", "semantic_kernel.agents.open_ai", "OpenAIAssistantAgent", factories=("create",)
            ),
            *agent_class(
                "semantic-kernel", "semantic_kernel.agents.open_ai", "AzureAssistantAgent", factories=("create",)
            ),
            *agent_classes(
                "semantic-kernel", "semantic_kernel.agents.open_ai.openai_assistant_agent", "OpenAIAssistantAgent"
            ),
            *agent_class(
                "semantic-kernel",
                "semantic_kernel.agents.open_ai.open_ai_assistant_agent",
                "OpenAIAssistantAgent",
                factories=("create",),
            ),
            *agent_class(
                "semantic-kernel",
                "semantic_kernel.agents.open_ai.azure_assistant_agent",
                "AzureAssistantAgent",
                factories=("create",),
            ),
            *agent_classes(
                "semantic-kernel", "semantic_kernel.agents.open_ai.openai_responses_agent", "OpenAIResponsesAgent"
            ),
            *agent_classes(
                "semantic-kernel", "semantic_kernel.agents.open_ai.azure_responses_agent", "AzureResponsesAgent"
            ),
        ),
        # OpenAI Agents SDK (the package openai-agents, imported as agents).
        *conditional_calls("openai-agents", "agents", "Agent", condition=Condition.DEPENDENCY),
        *conditional_calls("openai-agents", "agents.agent", "Agent", condition=Condition.DEPENDENCY),
        # Its sandbox and realtime (voice) agents, exported from their subpackages only, not from agents.
        *added_in(
            3,
            *conditional_calls("openai-agents", "agents.sandbox", "SandboxAgent", condition=Condition.DEPENDENCY),
            *conditional_calls(
                "openai-agents", "agents.sandbox.sandbox_agent", "SandboxAgent", condition=Condition.DEPENDENCY
            ),
            *conditional_calls("openai-agents", "agents.realtime", "RealtimeAgent", condition=Condition.DEPENDENCY),
            *conditional_calls(
                "openai-agents", "agents.realtime.agent", "RealtimeAgent", condition=Condition.DEPENDENCY
            ),
        ),
        # Microsoft Agent Framework (the package agent-framework, imported as agent_framework): the agent classes
        # (``ChatAgent`` before 1.0.0b260210), a custom agent's base class, and the chat-client methods that
        # build one (``as_agent``, and ``create_agent`` before 1.0.0b260116).
        *added_in(
            4,
            *agent_classes("microsoft-agent-framework", "agent_framework", "Agent", "RawAgent", "ChatAgent"),
            *base_classes("microsoft-agent-framework", "agent_framework", "BaseAgent"),
            Signature("microsoft-agent-framework", Symbol("agent_framework", "create_agent"), Shape.EXTENSION),
            Signature("microsoft-agent-framework", Symbol("agent_framework", "as_agent"), Shape.EXTENSION),
        ),
        *added_in(
            5,
            # LangChain: Deep Agents, and the toolkit agents, which build their AgentExecutor themselves. The
            # community ones are also exported from langchain.agents (0.x) and langchain_classic.agents (1.x).
            *factories("langchain", "deepagents", "create_deep_agent"),
            *factories("langchain", "deepagents.graph", "create_deep_agent"),
            *(
                sig
                for module in ("langchain_community.agent_toolkits", *_LANGCHAIN_TOOLKIT_EXPORTS)
                for sig in factories("langchain", module, *_COMMUNITY_TOOLKIT_AGENTS)
            ),
            *(
                sig
                for name, module in _COMMUNITY_TOOLKIT_AGENTS.items()
                for sig in factories("langchain", f"langchain_community.agent_toolkits.{module}", name)
            ),
            *factories("langchain", "langchain_experimental.agents.agent_toolkits", *_EXPERIMENTAL_TOOLKIT_AGENTS),
            *factories(
                "langchain",
                "langchain_experimental.agents",
                *(n for n in _EXPERIMENTAL_TOOLKIT_AGENTS if n != "create_python_agent"),
            ),
            *(
                sig
                for name, module in _EXPERIMENTAL_TOOLKIT_AGENTS.items()
                for sig in factories("langchain", f"langchain_experimental.agents.agent_toolkits.{module}", name)
            ),
            # LangGraph's supervisor, an LLM agent of its own that hands off to the agents it is given.
            *factories("langgraph", "langgraph_supervisor", "create_supervisor"),
            *factories("langgraph", "langgraph_supervisor.supervisor", "create_supervisor"),
            # CrewAI's loaders of a crew or agent defined in JSON or YAML files (see the module docstring).
            *conditional_calls("crewai", "crewai.project", *_CREWAI_LOADERS, condition=Condition.DEPENDENCY),
            *(
                sig
                for name, module in _CREWAI_LOADERS.items()
                for sig in conditional_calls("crewai", f"crewai.project.{module}", name, condition=Condition.DEPENDENCY)
            ),
            # AG2 1.x (import ag2), and its beta in AutoGen 0.11.3 to 0.14 (autogen.beta). Not autogen.Agent, a
            # Protocol.
            *agent_classes("autogen", "ag2", "Agent"),
            *agent_classes("autogen", "ag2.agent", "Agent"),
            *agent_classes("autogen", "autogen.beta", "Agent"),
            *agent_classes("autogen", "autogen.beta.agent", "Agent"),
            # LlamaIndex's CodeActAgent, exported from llama_index.core.agent since 0.13.
            *agent_classes("llama-index", "llama_index.core.agent", "CodeActAgent"),
            # Microsoft Agent Framework's harness agent (1.7.0+), an Agent with the harness's tools and prompt.
            *factories("microsoft-agent-framework", "agent_framework", "create_harness_agent"),
            *factories("microsoft-agent-framework", "agent_framework._harness._agent", "create_harness_agent"),
            # Claude Agent SDK: query() runs an agent loop with Claude Code's tools.
            *factories("claude-agent-sdk", "claude_agent_sdk", "query"),
        ),
    ),
    wiring=ToolWiring(
        calls=frozenset({Symbol("langgraph.prebuilt", "ToolNode"), Symbol("langgraph.prebuilt.tool_node", "ToolNode")}),
        references=frozenset(
            {Symbol("langgraph.prebuilt", "tools_condition"), Symbol("langgraph.prebuilt.tool_node", "tools_condition")}
        ),
        methods=frozenset({"bind_tools"}),
        modules=("langchain", "langgraph"),
    ),
    crews=CrewLinking(
        agent_decorators=frozenset({Symbol("crewai.project", "agent"), Symbol("crewai.project.annotations", "agent")}),
        project_decorators=frozenset(
            {Symbol("crewai.project", "CrewBase"), Symbol("crewai.project.crew_base", "CrewBase")}
        ),
    ),
    # The Azure AI Agents client (azure-ai-agents, and AIProjectClient.agents in azure-ai-projects 1.x) has a
    # create_agent of its own, which creates an agent hosted in Azure AI Foundry.
    others=OtherClients(
        names=frozenset({"agents"}),
        classes=frozenset({Symbol("azure.ai.agents", "AgentsClient"), Symbol("azure.ai.agents.aio", "AgentsClient")}),
    ),
)
"""The Python signatures, and what their conditions look for."""

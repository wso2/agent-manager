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

"""amp_shadow_runner.engine.match and signatures: Python agent signatures, names and facts."""

import time
from collections.abc import Callable

import pytest

from amp_shadow_runner.engine.imports import Symbol, extract_imports
from amp_shadow_runner.engine.languages import Language, parse
from amp_shadow_runner.engine.match import MAX_TOOLS, CrewMember, ImportedCrew, Match, PythonMatches, match_python_file
from amp_shadow_runner.engine.signatures import Condition, Framework, RuleSet, Shape, Signature, Wiring, agent_class
from amp_shadow_runner.engine.signatures.python import PYTHON


def _matches(source: str) -> tuple[Match, ...]:
    data = source.encode()
    tree = parse(Language.PYTHON, data)
    assert tree is not None
    return match_python_file("app/agent.py", tree, data, extract_imports(Language.PYTHON, tree, data)).matches


def _found(source: str) -> list[tuple[str, int, str]]:
    return [(m.framework, m.line, m.name) for m in _matches(source)]


# One case per always-proven signature shape: (source, framework).
SIGNATURE_CASES = [
    ("from langchain.agents import AgentExecutor\nx = AgentExecutor(agent=a, tools=t)", "langchain"),
    (
        "from langchain.agents import AgentExecutor\nx = AgentExecutor.from_agent_and_tools(agent=a, tools=t)",
        "langchain",
    ),
    ("from langchain.agents.agent import AgentExecutor\nx = AgentExecutor(agent=a)", "langchain"),
    ("from langchain_classic.agents import AgentExecutor\nx = AgentExecutor(agent=a)", "langchain"),
    ("from langchain.agents import create_agent\nx = create_agent(model, tools)", "langchain"),
    ("from langchain.agents import create_react_agent\nx = create_react_agent(llm, tools, prompt)", "langchain"),
    ("from langchain.agents import create_tool_calling_agent\nx = create_tool_calling_agent(l, t, p)", "langchain"),
    (
        "from langchain.agents import create_openai_functions_agent\nx = create_openai_functions_agent(l, t, p)",
        "langchain",
    ),
    ("from langchain.agents import create_openai_tools_agent\nx = create_openai_tools_agent(l, t, p)", "langchain"),
    (
        "from langchain.agents import create_structured_chat_agent\nx = create_structured_chat_agent(l, t, p)",
        "langchain",
    ),
    ("from langchain.agents import initialize_agent\nx = initialize_agent(tools, llm)", "langchain"),
    ("from langchain_classic.agents import create_react_agent\nx = create_react_agent(l, t, p)", "langchain"),
    ("from langchain.agents.react.agent import create_react_agent\nx = create_react_agent(l, t, p)", "langchain"),
    ("from langgraph.prebuilt import create_react_agent\nx = create_react_agent(model, tools)", "langgraph"),
    (
        "from langgraph.prebuilt.chat_agent_executor import create_react_agent\nx = create_react_agent(m, t)",
        "langgraph",
    ),
    ("from crewai import Agent\nx = Agent(role='r', goal='g', backstory='b')", "crewai"),
    ("from crewai.agent import Agent\nx = Agent(role='r')", "crewai"),
    ("from strands import Agent\nx = Agent(tools=[t])", "strands"),
    ("from strands.agent import Agent\nx = Agent()", "strands"),
    ("from strands.agent.agent import Agent\nx = Agent()", "strands"),
    ("from google.adk.agents import Agent\nx = Agent(name='x', model='gemini-2.0-flash')", "google-adk"),
    ("from google.adk.agents import LlmAgent\nx = LlmAgent(name='x')", "google-adk"),
    ("from google.adk.agents.llm_agent import LlmAgent\nx = LlmAgent(name='x')", "google-adk"),
    ("from google.adk import Agent\nx = Agent(name='x')", "google-adk"),
    ("from google.adk.agents import BaseAgent\nclass x(BaseAgent):\n    pass", "google-adk"),
    ("import autogen\nx = autogen.AssistantAgent('assistant', llm_config=c)", "autogen"),
    ("from autogen import ConversableAgent\nx = ConversableAgent('c', llm_config={'model': 'gpt-4o'})", "autogen"),
    ("from autogen import ConversableAgent\nx = ConversableAgent('c', llm_config=llm_config)", "autogen"),
    ("from autogen.agentchat import AssistantAgent\nx = AssistantAgent('a')", "autogen"),
    ("from autogen_agentchat.agents import AssistantAgent\nx = AssistantAgent('a', model_client=m)", "autogen"),
    ("from llama_index.core.agent import ReActAgent\nx = ReActAgent.from_tools(tools, llm=llm)", "llama-index"),
    ("from llama_index.core.agent import ReActAgent\nx = ReActAgent(tools=tools)", "llama-index"),
    ("from llama_index.core.agent.workflow import FunctionAgent\nx = FunctionAgent(tools=t)", "llama-index"),
    ("from llama_index.core.agent.workflow import ReActAgent\nx = ReActAgent(tools=t)", "llama-index"),
    (
        "from llama_index.core.agent.workflow import AgentWorkflow\nx = AgentWorkflow.from_tools_or_functions(t)",
        "llama-index",
    ),
    ("from llama_index.agent.openai import OpenAIAgent\nx = OpenAIAgent.from_tools(tools)", "llama-index"),
    ("from pydantic_ai import Agent\nx = Agent('openai:gpt-4o')", "pydantic-ai"),
    ("from pydantic_ai import Agent\nx = Agent[None, str]('openai:gpt-4o')", "pydantic-ai"),
    ("from smolagents import CodeAgent\nx = CodeAgent(tools=[], model=m)", "smolagents"),
    ("from smolagents import ToolCallingAgent\nx = ToolCallingAgent(tools=[], model=m)", "smolagents"),
    ("from semantic_kernel.agents import ChatCompletionAgent\nx = ChatCompletionAgent(service=s)", "semantic-kernel"),
    ("from semantic_kernel.agents import AzureAIAgent\nx = AzureAIAgent(client=c, definition=d)", "semantic-kernel"),
    (
        "from semantic_kernel.agents import OpenAIAssistantAgent\nx = OpenAIAssistantAgent(client=c, definition=d)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents import AzureAssistantAgent\nx = AzureAssistantAgent(client=c, definition=d)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents import OpenAIResponsesAgent\nx = OpenAIResponsesAgent(ai_model_id=m, client=c)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents import AzureResponsesAgent\nx = AzureResponsesAgent(ai_model_id=m, client=c)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents.chat_completion.chat_completion_agent import ChatCompletionAgent\n"
        "x = ChatCompletionAgent(service=s)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents.azure_ai.azure_ai_agent import AzureAIAgent\nx = AzureAIAgent(client=c)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents.open_ai.openai_responses_agent import OpenAIResponsesAgent\n"
        "x = OpenAIResponsesAgent(client=c)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents.open_ai.azure_responses_agent import AzureResponsesAgent\n"
        "x = AzureResponsesAgent(client=c)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents.open_ai.openai_assistant_agent import OpenAIAssistantAgent\n"
        "x = OpenAIAssistantAgent(client=c)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents.open_ai.azure_assistant_agent import AzureAssistantAgent\n"
        "x = AzureAssistantAgent(client=c)",
        "semantic-kernel",
    ),
    ("import semantic_kernel.agents as sk\nx = sk.ChatCompletionAgent(service=s)", "semantic-kernel"),
    # The import paths and the factory of Semantic Kernel 1.2x.
    (
        "from semantic_kernel.agents.open_ai import OpenAIAssistantAgent\nx = OpenAIAssistantAgent(client=c)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents.open_ai import AzureAssistantAgent\nx = await AzureAssistantAgent.create(kernel=k)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents.open_ai.open_ai_assistant_agent import OpenAIAssistantAgent\n"
        "x = await OpenAIAssistantAgent.create(kernel=k)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents.azure_ai import AzureAIAgent\nx = AzureAIAgent(client=c, definition=d)",
        "semantic-kernel",
    ),
    (
        "from semantic_kernel.agents import ChatCompletionAgent\nclass x(ChatCompletionAgent):\n    pass",
        "semantic-kernel",
    ),
    # Microsoft Agent Framework: the agent classes (ChatAgent before 1.0.0b260210), and the chat-client methods.
    (
        "from agent_framework import Agent\nx = Agent(client=OpenAIChatClient(), instructions='i', tools=[f])",
        "microsoft-agent-framework",
    ),
    (
        "from agent_framework import ChatAgent\nx = ChatAgent(chat_client=c, instructions='i')",
        "microsoft-agent-framework",
    ),
    ("import agent_framework as af\nx = af.Agent(client=c)", "microsoft-agent-framework"),
    ("from agent_framework import Agent\nclass x(Agent):\n    pass", "microsoft-agent-framework"),
    (
        "from agent_framework.openai import OpenAIChatClient\nx = OpenAIChatClient().create_agent(instructions='i')",
        "microsoft-agent-framework",
    ),
    (
        "from agent_framework.openai import OpenAIChatClient\nx = client.as_agent(instructions='i')",
        "microsoft-agent-framework",
    ),
    ("import agent_framework\nx = make_client().create_agent()", "microsoft-agent-framework"),
    ("from agent_framework import RawAgent\nx = RawAgent(client=c)", "microsoft-agent-framework"),
    ("from agent_framework import BaseAgent\nclass x(BaseAgent):\n    pass", "microsoft-agent-framework"),
    ("import agent_framework.openai as afo\nx = afo.OpenAIChatClient().as_agent()", "microsoft-agent-framework"),
    ("from agent_framework import openai\nx = openai.OpenAIChatClient().as_agent()", "microsoft-agent-framework"),
    (
        "from agent_framework import WorkflowBuilder\nx = WorkflowBuilder(start_executor=e).build().as_agent()",
        "microsoft-agent-framework",
    ),
    (
        "from agent_framework.azure import AzureAIAgentsProvider\nx = provider.create_agent(model=m)",
        "microsoft-agent-framework",
    ),
    # Rule pack 5. Deep Agents, and the LangChain toolkit agents, which return a ready AgentExecutor.
    (
        "from deepagents import create_deep_agent\n"
        "x = create_deep_agent(model='anthropic:claude-sonnet-4-5', tools=[internet_search], system_prompt=p)",
        "langchain",
    ),
    ("from deepagents.graph import create_deep_agent\nx = create_deep_agent(tools=[t], instructions=p)", "langchain"),
    (
        "from langchain_community.agent_toolkits import create_sql_agent\n"
        "x = create_sql_agent(llm, db=db, agent_type='openai-tools', verbose=True)",
        "langchain",
    ),
    (
        "from langchain_community.agent_toolkits.sql.base import create_sql_agent\nx = create_sql_agent(llm, toolkit=tk)",
        "langchain",
    ),
    ("from langchain.agents import create_sql_agent\nx = create_sql_agent(llm, db=db)", "langchain"),
    (
        "from langchain.agents.agent_toolkits import create_json_agent\nx = create_json_agent(llm, toolkit=json_toolkit)",
        "langchain",
    ),
    (
        "from langchain_classic.agents import create_openapi_agent\nx = create_openapi_agent(llm, toolkit=tk)",
        "langchain",
    ),
    (
        "from langchain_classic.agents.agent_toolkits import create_spark_sql_agent\n"
        "x = create_spark_sql_agent(llm, toolkit=tk)",
        "langchain",
    ),
    (
        "from langchain_community.agent_toolkits.powerbi.base import create_pbi_agent\n"
        "x = create_pbi_agent(llm, toolkit=tk)",
        "langchain",
    ),
    (
        "from langchain_community.agent_toolkits.powerbi.chat_base import create_pbi_chat_agent\n"
        "x = create_pbi_chat_agent(llm, toolkit=tk)",
        "langchain",
    ),
    (
        "from langchain_experimental.agents import create_pandas_dataframe_agent\n"
        "x = create_pandas_dataframe_agent(llm, df, agent_type='tool-calling', allow_dangerous_code=True)",
        "langchain",
    ),
    (
        "from langchain_experimental.agents.agent_toolkits import create_csv_agent\n"
        "x = create_csv_agent(llm, 'titanic.csv', allow_dangerous_code=True)",
        "langchain",
    ),
    (
        "from langchain_experimental.agents.agent_toolkits.python.base import create_python_agent\n"
        "x = create_python_agent(llm, tool=PythonREPLTool())",
        "langchain",
    ),
    (
        "from langchain_experimental.agents.agent_toolkits.spark.base import create_spark_dataframe_agent\n"
        "x = create_spark_dataframe_agent(llm, df)",
        "langchain",
    ),
    (
        "from langchain_experimental.agents import create_xorbits_agent\nx = create_xorbits_agent(llm, data)",
        "langchain",
    ),
    # The LangGraph supervisor.
    (
        "from langgraph_supervisor import create_supervisor\n"
        "x = create_supervisor([research_agent, math_agent], model=model, prompt='p')",
        "langgraph",
    ),
    (
        "from langgraph_supervisor.supervisor import create_supervisor\nx = create_supervisor([a, b], model=m)",
        "langgraph",
    ),
    # AG2 1.x, and its beta in AutoGen.
    (
        "from ag2 import Agent\nx = Agent('assistant', prompt='p', config=OpenAICompletionsConfig(model=m))",
        "autogen",
    ),
    ("from ag2.agent import Agent\nx = Agent('assistant', prompt='p', tools=[t])", "autogen"),
    ("import ag2\nclass x(ag2.Agent):\n    pass", "autogen"),
    ("from autogen.beta import Agent\nx = Agent('assistant', prompt='p', config=config)", "autogen"),
    ("from autogen.beta.agent import Agent\nclass x(Agent):\n    pass", "autogen"),
    # LlamaIndex's CodeActAgent from its public path.
    (
        "from llama_index.core.agent import CodeActAgent\nx = CodeActAgent(code_execute_fn=run, llm=llm, tools=[f])",
        "llama-index",
    ),
    ("from llama_index.core.agent import CodeActAgent\nclass x(CodeActAgent):\n    pass", "llama-index"),
    # The Microsoft Agent Framework's harness agent.
    (
        "from agent_framework import create_harness_agent\n"
        "x = create_harness_agent(client, description='d', agent_instructions='i')",
        "microsoft-agent-framework",
    ),
    (
        "from agent_framework._harness._agent import create_harness_agent\nx = create_harness_agent(client)",
        "microsoft-agent-framework",
    ),
    # The Claude Agent SDK's query(), which runs an agent.
    (
        "from claude_agent_sdk import ClaudeAgentOptions, query\n"
        "x = query(prompt='p', options=ClaudeAgentOptions(allowed_tools=['Read']))",
        "claude-agent-sdk",
    ),
]


@pytest.mark.parametrize(("source", "framework"), SIGNATURE_CASES)
def test_always_proven_signature(source: str, framework: str) -> None:
    assert _found(source) == [(framework, 2, "x")]


@pytest.mark.parametrize(
    "source",
    [
        # Aliases, module references and fallback imports.
        "from crewai import Agent as A\nx = A(role='r')",
        "import crewai\nx = crewai.Agent(role='r')",
        "import crewai as c\nx = c.Agent(role='r')",
        "import crewai.agent\nx = crewai.agent.Agent(role='r')",
        "from crewai import *\nx = Agent(role='r')",
        "try:\n    from crewai import Agent\nexcept ImportError:\n    Agent = None\nx = Agent(role='r')",
        "def build():\n    from crewai import Agent\n    x = Agent(role='r')\n    return x",
    ],
)
def test_resolves_through_imports(source: str) -> None:
    assert [(m.framework, m.name) for m in _matches(source)] == [("crewai", "x")]


@pytest.mark.parametrize(
    "source",
    [
        # A same-named local class or function, with no import, never matches.
        "class Agent:\n    pass\nx = Agent()",
        "def create_react_agent():\n    pass\nx = create_react_agent()",
        "from myapp.agents import Agent\nx = Agent()",
        "from .agents import Agent\nx = Agent()",
        # Semantic Kernel classes left out on purpose: orchestration, wrappers and remote agent clients, and
        # the client helpers of its agent classes.
        "from semantic_kernel.agents import AgentGroupChat\nx = AgentGroupChat(agents=[a, b])",
        "from semantic_kernel.agents import SequentialOrchestration\nx = SequentialOrchestration(members=[a])",
        "from semantic_kernel.agents import BedrockAgent\nx = BedrockAgent(agent_model=m)",
        "from semantic_kernel.agents import CopilotStudioAgent\nx = CopilotStudioAgent(client=c)",
        "from semantic_kernel.agents import AutoGenConversableAgent\nx = AutoGenConversableAgent(conversable_agent=a)",
        "from semantic_kernel.agents import AzureAIAgent\nx = AzureAIAgent.create_client(credential=c)",
        # A subpackage that never exported the class.
        "from semantic_kernel.agents.chat_completion import ChatCompletionAgent\nx = ChatCompletionAgent(service=s)",
        # The OpenAI Agents SDK exports its sandbox and realtime agents from their subpackages only, and a
        # same-named class of another package or of the file itself is not the SDK's.
        "from agents import SandboxAgent\nx = SandboxAgent(instructions='i')",
        "from agents import RealtimeAgent\nx = RealtimeAgent(instructions='i')",
        "from myapp.sandbox import SandboxAgent\nx = SandboxAgent()",
        "class RealtimeAgent:\n    pass\nx = RealtimeAgent()",
        # A type-only import is no evidence of running code.
        "from typing import TYPE_CHECKING\nif TYPE_CHECKING:\n    from crewai import Agent\nx = Agent()",
        # Using the symbol without calling or deriving from it.
        "from crewai import Agent\nisinstance(x, Agent)",
        "from crewai import Agent\nx = Agent.model_validate(data)",
        "from crewai import Agent\ndef f(a: Agent) -> Agent:\n    return a",
        # A base class that proves an agent only when derived from is not one when called.
        "from google.adk.agents import BaseAgent\nx = BaseAgent(name='b')",
        # Orchestrators: their sub-agents are found on their own.
        "from google.adk.agents import SequentialAgent\nx = SequentialAgent(name='s', sub_agents=[a])",
        "from google.adk.agents import ParallelAgent\nx = ParallelAgent(name='p', sub_agents=[a])",
        "from google.adk.agents import LoopAgent\nx = LoopAgent(name='l', sub_agents=[a])",
        "from llama_index.core.agent.workflow import AgentWorkflow\nx = AgentWorkflow(agents=[a, b])",
        "from llama_index.core.agent import AgentWorkflow\nx = AgentWorkflow(agents=[a, b])",
        "from llama_index.core.agent.workflow import AgentWorkflow\nclass W(AgentWorkflow):\n    pass",
        # AutoGen ConversableAgent without a model: a human proxy, or no llm_config at all.
        "from autogen import ConversableAgent\nhuman = ConversableAgent('human', llm_config=False, human_input_mode='ALWAYS')",
        "from autogen import ConversableAgent\nx = ConversableAgent('x', llm_config=None)",
        "from autogen import ConversableAgent\nx = ConversableAgent('x')",
        "from autogen import ConversableAgent\nclass X(ConversableAgent):\n    pass",
        # A subscripted value is not a dotted name.
        "import crewai\nx = agents[0].Agent()",
        # Microsoft Agent Framework: a same-named class of another package or of the file itself, its methods
        # in a file that does not import it (or imports it only for type checking, or relatively), its remote
        # agent clients, and a bare call of a method name.
        "from myapp.agents import Agent\nx = Agent(client=c)",
        "class Agent:\n    pass\nx = Agent(client=c)",
        "class ChatAgent:\n    pass\nx = ChatAgent(chat_client=c)",
        "from openai import OpenAI\nx = client.create_agent(name='x')",
        "x = client.as_agent(name='x')",
        "from typing import TYPE_CHECKING\nif TYPE_CHECKING:\n    from agent_framework import Agent\nx = Agent(client=c)",
        "from typing import TYPE_CHECKING\nif TYPE_CHECKING:\n    import agent_framework\nx = client.create_agent(name='x')",
        "from .agent_framework import Agent\nx = client.create_agent(name='x')",
        "from agent_framework_like import Agent\nx = client.create_agent(name='x')",
        "from agent_framework import FoundryAgent\nx = FoundryAgent(agent_name='x')",
        "from agent_framework.a2a import A2AAgent\nx = A2AAgent(name='x', url=u)",
        "from agent_framework import Agent\nx = create_agent(name='x')",
        "from agent_framework import Agent\nx = client.create_agent",
        "from agent_framework import BaseAgent\nx = BaseAgent(name='x')",
        # The Azure AI Agents client's own create_agent, in a file that imports agent_framework: on the
        # project client's agents, on an AgentsClient, or on a name or attribute bound to either.
        "import agent_framework\nx = project_client.agents.create_agent(model=m, name='x')",
        "import agent_framework\nx = await self.project.agents.create_agent(model=m)",
        "import agent_framework\nx = agents.create_agent(model=m)",
        "import agent_framework\nfrom azure.ai.projects import AIProjectClient\n"
        "x = AIProjectClient(e, c).agents.create_agent(model=m)",
        "import agent_framework\nfrom azure.ai.agents import AgentsClient\nx = AgentsClient(e, c).create_agent(model=m)",
        "import agent_framework\nfrom azure.ai.agents import AgentsClient\n"
        "agents_client = AgentsClient(endpoint=e, credential=c)\nx = agents_client.create_agent(model=m)",
        "import agent_framework\nfrom azure.ai.agents.aio import AgentsClient\n"
        "async def f():\n    async with AgentsClient(endpoint=e, credential=c) as ac:\n"
        "        x = await ac.create_agent(model=m)",
        "import agent_framework\nagents_client = project_client.agents\nx = agents_client.create_agent(model=m)",
        "import agent_framework\nfrom azure.ai.agents import AgentsClient\nclass B:\n"
        "    def __init__(self):\n        self.ac = AgentsClient(e, c)\n"
        "    def run(self):\n        return self.ac.create_agent(model=m)",
        # Same-named functions of other packages, and what the new frameworks export that is no agent: the
        # AutoGen Agent Protocol, a Deep Agents sub-agent spec, the toolkits and the CrewAI project helpers.
        "from myapp.db import query\nrows = query('select 1')",
        "from sqlalchemy.orm import Query\nq = Query(User)",
        "from langchain.agents import load_agent\nx = load_agent('agent.json')",
        "from autogen import Agent\nclass X(Agent):\n    pass",
        "from autogen import Agent\nx = Agent()",
        "from deepagents import SubAgent\nx = SubAgent(name='r', description='d', system_prompt='p')",
        "from langchain_community.agent_toolkits import SQLDatabaseToolkit\ntk = SQLDatabaseToolkit(db=db, llm=llm)",
        "from crewai.project import CrewBase\nx = CrewBase(cls)",
        "from langgraph_swarm import create_swarm\nx = create_swarm([a, b], default_active_agent='a')",
        "from claude_agent_sdk import ClaudeAgentOptions\nx = ClaudeAgentOptions(allowed_tools=['Read'])",
    ],
)
def test_no_match(source: str) -> None:
    assert _matches(source) == ()


@pytest.mark.parametrize(
    "source",
    [
        "from agent_framework import Agent\nagent = Agent(client=c, name='Writer', instructions='i', tools=[get_weather])",
        "from agent_framework import ChatAgent\nagent = ChatAgent(chat_client=c, name='Writer', tools=[get_weather])",
        "from agent_framework.openai import OpenAIChatClient\n"
        "agent = OpenAIChatClient().create_agent(name='Writer', instructions='i', tools=[get_weather])",
        "from agent_framework.openai import OpenAIChatClient\nclient = OpenAIChatClient()\n"
        "agent = client.as_agent(name='Writer', instructions='i', tools=[get_weather])",
    ],
)
def test_microsoft_agent_framework_name_and_tools(source: str) -> None:
    (match,) = _matches(source)
    assert (match.framework, match.name, match.named, match.tools) == (
        "microsoft-agent-framework",
        "Writer",
        True,
        ("get_weather",),
    )
    assert match.signature.since == 4


def test_microsoft_agent_framework_methods_are_named_after_their_variable() -> None:
    source = (
        "from agent_framework.openai import OpenAIChatClient\nwriter = OpenAIChatClient().as_agent(instructions='i')\n"
    )
    assert _found(source) == [("microsoft-agent-framework", 2, "writer")]


def test_microsoft_agent_framework_skips_the_azure_ai_agents_client() -> None:
    # The framework's own sample: an agent created with the Azure AI Agents client, then wrapped by the provider.
    source = (
        "from agent_framework.azure import AzureAIAgentsProvider\nfrom azure.ai.agents.aio import AgentsClient\n"
        "async def main():\n    async with (\n"
        "        AgentsClient(endpoint=e, credential=c) as agents_client,\n"
        "        AzureAIAgentsProvider(agents_client=agents_client) as provider,\n    ):\n"
        "        azure_ai_agent = await agents_client.create_agent(model=m, name='Joker')\n"
        "        agent = provider.as_agent(azure_ai_agent)\n"
    )
    assert _found(source) == [("microsoft-agent-framework", 9, "agent")]


@pytest.mark.parametrize(
    ("source", "expected"),
    [
        # An alias of an Azure AI Agents client is that client too.
        (
            "import agent_framework\nfrom azure.ai.agents import AgentsClient\n"
            "original = AgentsClient(e, c)\nalias = original\nremote = alias.create_agent(model=m)\n",
            [],
        ),
        (
            "import agent_framework\nalias = project_client.agents\nother = alias\nx = other.create_agent(model=m)\n",
            [],
        ),
        # Another function's Azure client of the same name does not hide this function's agent.
        (
            "from agent_framework.openai import OpenAIChatClient\nfrom azure.ai.agents import AgentsClient\n"
            "def remote():\n    client = AgentsClient(e, c)\n    return client.create_agent(model=m)\n"
            "def local():\n    client = OpenAIChatClient()\n    return client.as_agent(name='Writer')\n",
            [("microsoft-agent-framework", 8, "Writer")],
        ),
        # A reassignment replaces the Azure client, and the Azure client still hides calls made before it.
        (
            "from agent_framework.openai import OpenAIChatClient\nfrom azure.ai.agents import AgentsClient\n"
            "def f():\n    client = AgentsClient(e, c)\n    a = client.create_agent(model=m)\n"
            "    client = OpenAIChatClient()\n    return client.as_agent(name='Writer')\n",
            [("microsoft-agent-framework", 7, "Writer")],
        ),
        # A module's Azure client is the client of a function that does not bind the name, unless it is a
        # parameter of that function.
        (
            "import agent_framework\nfrom azure.ai.agents import AgentsClient\nclient = AgentsClient(e, c)\n"
            "def f():\n    return client.create_agent(model=m)\n"
            "def g(client):\n    return client.as_agent(name='Writer')\n",
            [("microsoft-agent-framework", 7, "Writer")],
        ),
        # A Microsoft Agent Framework client named agents is not the Azure one.
        (
            "from agent_framework.openai import OpenAIChatClient\n"
            "agents = OpenAIChatClient()\nwriter = agents.as_agent(instructions='i')\n",
            [("microsoft-agent-framework", 3, "writer")],
        ),
        (
            "from agent_framework.openai import OpenAIChatClient\nclass B:\n"
            "    def __init__(self):\n        self.agents = OpenAIChatClient()\n"
            "    def run(self):\n        return self.agents.as_agent(name='Writer')\n",
            [("microsoft-agent-framework", 6, "Writer")],
        ),
        # A comment inside the parentheses does not hide the Azure client.
        (
            "import agent_framework\nfrom azure.ai.agents import AgentsClient\n"
            "remote = (\n    # the Azure client\n    AgentsClient(e, c)\n).create_agent(model=m)\n",
            [],
        ),
        # A parameter is the receiver until an assignment replaces it, and an assignment takes effect only
        # after its value: a call in it still uses the client before it.
        (
            "from agent_framework.openai import OpenAIChatClient\nfrom azure.ai.agents import AgentsClient\n"
            "def build(client):\n    agent = client.as_agent(name='Writer')\n    client = AgentsClient(e, c)\n"
            "    return agent\n",
            [("microsoft-agent-framework", 4, "Writer")],
        ),
        (
            "import agent_framework\nfrom azure.ai.agents import AgentsClient\n"
            "client = AgentsClient(e, c)\nclient = client.create_agent(model=m)\n",
            [],
        ),
        # An agents of unknown origin is still taken for the Azure one.
        ("import agent_framework\nagents = make_client()\nx = agents.create_agent(model=m)\n", []),
    ],
)
def test_microsoft_agent_framework_judges_a_receiver_by_its_binding(
    source: str, expected: list[tuple[str, int, str]]
) -> None:
    assert _found(source) == expected


def test_a_receiver_origin_does_not_depend_on_lookup_order() -> None:
    # self.a and self.b are aliases of each other, and self.a was an AgentsClient: whichever receiver is looked
    # up first, the call on self.a is the Azure client's.
    body = (
        "    def __init__(self):\n        self.a = AgentsClient(e, c)\n"
        "    def copy_b(self):\n        self.b = self.a\n"
        "    def copy_a_and_call(self):\n        self.a = self.b\n        return self.a.create_agent(model=m)\n"
    )
    head = "import agent_framework\nfrom azure.ai.agents import AgentsClient\nclass A:\n"
    b_first = "    def early(self):\n        return self.b.create_agent(model=m)\n"
    assert _found(head + b_first + body) == []
    assert _found(head + body + b_first) == []


def test_a_long_alias_chain_does_not_exhaust_the_stack() -> None:
    chain = "".join(f"c{i + 1} = c{i}\n" for i in range(600))
    source = (
        "from agent_framework.openai import OpenAIChatClient\nc0 = OpenAIChatClient()\n"
        f"{chain}writer = c600.as_agent(instructions='i')\n"
    )
    assert _found(source) == [("microsoft-agent-framework", 603, "writer")]


def test_a_resolved_call_wins_over_a_method_name() -> None:
    # LangChain's create_agent, called through its module, stays LangChain's in a file that imports agent_framework.
    source = "import agent_framework\nimport langchain.agents\nx = langchain.agents.create_agent(model, tools)\n"
    assert _found(source) == [("langchain", 3, "x")]


def test_subclass_is_named_after_its_class() -> None:
    source = "from autogen import AssistantAgent\n\nclass Planner(AssistantAgent, metaclass=M):\n    pass\n"
    assert _found(source) == [("autogen", 3, "Planner")]


def test_subclass_of_generic_and_dotted_bases() -> None:
    source = (
        "import pydantic_ai\nfrom crewai import Agent\n"
        "class A(pydantic_ai.Agent[None, str]):\n    pass\nclass B(Base, Agent):\n    pass\n"
    )
    assert _found(source) == [("pydantic-ai", 3, "A"), ("crewai", 5, "B")]


NAME_CASES = [
    ("support = Agent(role='r')", "support"),
    ("support: Agent = Agent(role='r')", "support"),
    ("self.support = Agent(role='r')", "support"),
    ("support = Agent(name='Support Bot')", "Support Bot"),
    ('support = Agent(name="  padded  ")', "padded"),
    ("Agent(name='Support')", "Support"),
    ("agents = [Agent(role='r')]", "strands-agent"),
    ("Agent()", "strands-agent"),
    ("a, b = Agent(), Agent()", "strands-agent"),
    ("support = Agent(name=NAME)", "support"),
    ("support = Agent(name=f'{x}-bot')", "support"),
    ("support = Agent(name=b'bot')", "support"),
    ("support = Agent(name='a' 'b')", "support"),
    ("support = Agent(name='''multi\nline''')", "support"),
    ("support = Agent(name='" + "n" * 101 + "')", "support"),
    ("support = Agent(name='')", "support"),
    ("support = Agent(name='a\\tb')", "support"),
    ("support = Agent(name=f'plain')", "plain"),
]


@pytest.mark.parametrize(("line", "name"), NAME_CASES)
def test_name(line: str, name: str) -> None:
    assert [m.name for m in _matches(f"from strands import Agent\n{line}\n")][:1] == [name]


@pytest.mark.parametrize(
    ("arguments", "model", "tools"),
    [
        ("model='gemini-2.0-flash'", "gemini-2.0-flash", ()),
        ("llm='gpt-4o'", "gpt-4o", ()),
        ("model=MODEL", None, ()),
        ("model=LiteLlm(model='x')", None, ()),
        ("tools=[search, lookup, search]", None, ("search", "lookup")),
        ("tools=[search, Tool(name='x'), mod.fn, 'str']", None, ("search",)),
        ("tools=TOOLS", None, ()),
        ("model='http://localhost:11434/llama3'", None, ()),
        ("model='user@example.com'", None, ()),
        ("model='gpt 4o'", None, ()),
        ("model='openai:gpt-4o'", "openai:gpt-4o", ()),
        ("instruction='You are a support agent', tools=[]", None, ()),
    ],
)
def test_model_and_tools(arguments: str, model: str | None, tools: tuple[str, ...]) -> None:
    (match,) = _matches(f"from google.adk.agents import Agent\nx = Agent({arguments})\n")
    assert (match.model, match.tools) == (model, tools)


def test_tools_are_capped() -> None:
    names = ", ".join(f"t{i}" for i in range(MAX_TOOLS + 5))
    (match,) = _matches(f"from strands import Agent\nx = Agent(tools=[{names}])\n")
    assert len(match.tools) == MAX_TOOLS


def test_executor_absorbs_the_agent_it_runs() -> None:
    source = (
        "from langchain.agents import AgentExecutor, create_react_agent\n"
        "agent = create_react_agent(llm, tools, prompt)\n"
        "executor = AgentExecutor(agent=agent, tools=tools)\n"
        "inline = AgentExecutor.from_agent_and_tools(agent=create_react_agent(llm, tools, prompt), tools=tools)\n"
        "other = create_react_agent(llm, tools, prompt)\n"
    )
    assert _found(source) == [("langchain", 3, "executor"), ("langchain", 4, "inline"), ("langchain", 5, "other")]


def test_absorbs_the_nearest_earlier_assignment_in_the_same_scope() -> None:
    source = (
        "from langchain.agents import AgentExecutor, create_react_agent\n"
        "def build():\n"
        "    agent = create_react_agent(llm, tools, first)\n"
        "    agent = create_react_agent(llm, tools, second)\n"
        "    executor = AgentExecutor(agent=agent, tools=tools)\n"
        "    agent = create_react_agent(llm, tools, later)\n"
        "    return executor\n"
        "def other():\n"
        "    agent = create_react_agent(llm, tools, prompt)\n"
    )
    assert _found(source) == [
        ("langchain", 3, "agent"),
        ("langchain", 5, "executor"),
        ("langchain", 6, "agent"),
        ("langchain", 9, "agent"),
    ]


def test_absorbs_from_an_enclosing_function_or_the_module() -> None:
    source = (
        "from langchain.agents import AgentExecutor, create_react_agent\n"
        "agent = create_react_agent(llm, tools, prompt)\n"
        "def run():\n"
        "    return AgentExecutor(agent=agent, tools=tools)\n"
        "class Svc:\n"
        "    agent = create_react_agent(llm, tools, prompt)\n"
        "    def run(self):\n"
        "        return AgentExecutor(agent=agent, tools=tools)\n"
        "def other():\n"
        "    agent = create_react_agent(llm, tools, prompt)\n"
        "def last():\n"
        "    return AgentExecutor(agent=agent, tools=tools)\n"
    )
    # A class attribute is no variable of its methods; another function's variable is not in scope.
    assert _found(source) == [
        ("langchain", 4, "run"),
        ("langchain", 6, "agent"),
        ("langchain", 8, "run"),
        ("langchain", 10, "agent"),
        ("langchain", 12, "last"),
    ]


def test_absorbs_an_attribute_by_its_chain() -> None:
    source = (
        "from langchain.agents import AgentExecutor, create_react_agent\n"
        "class Bot:\n"
        "    def __init__(self):\n"
        "        agent = create_react_agent(llm, tools, local)\n"
        "        self.agent = create_react_agent(llm, tools, prompt)\n"
        "        self.executor = AgentExecutor(agent=self.agent, tools=tools)\n"
    )
    assert _found(source) == [("langchain", 4, "agent"), ("langchain", 6, "executor")]


@pytest.mark.parametrize(
    "call",
    [
        "AgentExecutor.from_agent_and_tools(agent, tools)",
        "AgentExecutor.from_agent_and_tools(agent, tools=tools)",
        "AgentExecutor.from_agent_and_tools(agent=agent, tools=tools)",
    ],
)
def test_factory_absorbs_its_first_positional_argument(call: str) -> None:
    source = (
        "from langchain.agents import AgentExecutor, create_react_agent\n"
        f"agent = create_react_agent(llm, tools, prompt)\nexecutor = {call}\n"
    )
    assert _found(source) == [("langchain", 3, "executor")]


def test_constructor_does_not_absorb_a_positional_argument() -> None:
    source = (
        "from langchain.agents import AgentExecutor, create_react_agent\n"
        "agent = create_react_agent(llm, tools, prompt)\nexecutor = AgentExecutor(agent)\n"
    )
    assert _found(source) == [("langchain", 2, "agent"), ("langchain", 3, "executor")]


QUALIFIED_CASES = [
    ("agent = Agent()", ("agent", "agent")),
    ("def support():\n    agent = Agent()", ("agent", "support.agent")),
    ("class Bot:\n    def __init__(self):\n        self.agent = Agent()", ("agent", "Bot.__init__.agent")),
    ("def build():\n    return Agent(name='Support')", ("Support", "build.Support")),
    ("def researcher():\n    return Agent()", ("researcher", "researcher")),
    ("def team():\n    return [Agent(), 1]", ("team", "team")),
    ("class Crew:\n    def writer(self):\n        Agent()", ("writer", "Crew.writer")),
    ("def outer():\n    class Inner:\n        x = [Agent()]", ("outer", "outer")),
    ("class Holder:\n    items = [Agent()]", ("strands-agent", "Holder.strands-agent")),
    ("Agent()", ("strands-agent", "strands-agent")),
    ("def f():\n    class Mine(Agent):\n        pass", ("Mine", "f.Mine")),
]


@pytest.mark.parametrize(("code", "expected"), QUALIFIED_CASES)
def test_name_and_qualified_name(code: str, expected: tuple[str, str]) -> None:
    (match,) = _matches(f"from strands import Agent\n{code}\n")
    assert (match.name, match.qualified) == expected


def test_crewai_project_template() -> None:
    source = (
        "from crewai import Agent, Crew, Task\n"
        "from crewai.project import CrewBase, agent, crew\n\n"
        "@CrewBase\n"
        "class ResearchCrew:\n"
        "    @agent\n"
        "    def researcher(self) -> Agent:\n"
        "        return Agent(config=self.agents_config['researcher'], verbose=True)\n\n"
        "    @agent\n"
        "    def reporting_analyst(self) -> Agent:\n"
        "        return Agent(config=self.agents_config['reporting_analyst'])\n"
    )
    assert [(m.name, m.qualified, m.line) for m in _matches(source)] == [
        ("researcher", "ResearchCrew.researcher", 8),
        ("reporting_analyst", "ResearchCrew.reporting_analyst", 12),
    ]


def test_every_match_in_source_order() -> None:
    source = (
        "from crewai import Agent\nfrom crewai import Agent as A\n"
        "researcher = Agent(role='r')\nwriter = A(role='w')\n[Agent(), Agent()]\n"
    )
    assert _found(source) == [
        ("crewai", 3, "researcher"),
        ("crewai", 4, "writer"),
        ("crewai", 5, "crewai-agent"),
        ("crewai", 5, "crewai-agent"),
    ]


def test_signature_helpers() -> None:
    sigs = agent_class("f", "pkg", "Agent", factories=("build",), absorbs="agent")
    assert {(s.symbol, s.shape, s.absorbs) for s in sigs} == {
        (Symbol("pkg", "Agent"), Shape.CALL, "agent"),
        (Symbol("pkg", "Agent"), Shape.SUBCLASS, None),
        (Symbol("pkg.Agent", "build"), Shape.FACTORY, "agent"),
    }


@pytest.mark.parametrize(
    ("frameworks", "signatures"),
    [
        ((Framework("f", ("f",), ("f",)),), (Signature("g", Symbol("f", "A"), Shape.CALL),)),
        ((Framework("f", ("f",), ("f",)), Framework("f", ("f",), ("f",))), ()),
        (
            (Framework("f", ("f",), ("f",)),),
            (Signature("f", Symbol("f", "A"), Shape.CALL), Signature("f", Symbol("f", "A"), Shape.CALL)),
        ),
    ],
)
def test_rule_set_rejects_bad_data(frameworks: tuple[Framework, ...], signatures: tuple[Signature, ...]) -> None:
    with pytest.raises(ValueError):
        RuleSet(frameworks, signatures)


def test_python_framework_ids_are_lowercase_hyphenated() -> None:
    for framework in PYTHON.frameworks:
        assert framework.id == framework.id.lower()
        assert "_" not in framework.id


def _file(source: str, is_local: Callable[[str], bool] | None = None) -> PythonMatches:
    data = source.encode()
    tree = parse(Language.PYTHON, data)
    assert tree is not None
    return match_python_file(
        "app/graph.py", tree, data, extract_imports(Language.PYTHON, tree, data), is_local=is_local
    )


@pytest.mark.parametrize(
    "source",
    [
        "from langgraph.graph import StateGraph\nworkflow = StateGraph(State)",
        "from langgraph.graph.state import StateGraph\nworkflow = StateGraph(State)",
        "from langgraph.graph import MessageGraph\nworkflow = MessageGraph()",
        "import langgraph.graph as lg\nworkflow = lg.StateGraph(State)",
    ],
)
def test_graph_is_a_conditional_match(source: str) -> None:
    (match,) = _matches(source)
    assert (match.framework, match.name, match.signature.condition) == ("langgraph", "workflow", Condition.TOOLS)


NODE, CONDITION, BIND = Wiring.TOOL_NODE, Wiring.TOOLS_CONDITION, Wiring.BIND_TOOLS


@pytest.mark.parametrize(
    ("source", "wired"),
    [
        ("from langgraph.prebuilt import ToolNode\nnode = ToolNode(tools)", {NODE}),
        ("from langgraph.prebuilt.tool_node import ToolNode as TN\nnode = TN(tools)", {NODE}),
        ("from langgraph import prebuilt\nnode = prebuilt.ToolNode(tools)", {NODE}),
        (
            "from langgraph.prebuilt import tools_condition\ng.add_conditional_edges('agent', tools_condition)",
            {CONDITION},
        ),
        ("from langgraph.prebuilt import tools_condition as tc\ng.add_conditional_edges('agent', tc)", {CONDITION}),
        (
            "import langgraph.prebuilt\ng.add_conditional_edges('agent', langgraph.prebuilt.tools_condition)",
            {CONDITION},
        ),
        ("from langgraph.prebuilt import *\ng.add_conditional_edges('agent', tools_condition)", {CONDITION}),
        (
            "from langgraph.prebuilt import ToolNode, tools_condition\n"
            "node = ToolNode(tools)\ng.add_conditional_edges('agent', tools_condition)",
            {NODE, CONDITION},
        ),
        ("from langchain_openai import ChatOpenAI\nllm = ChatOpenAI().bind_tools(TOOLS)", {BIND}),
        ("from langgraph.graph import StateGraph\ndef call(state, model):\n    return model.bind_tools(T)", {BIND}),
        # .bind_tools needs a langchain or langgraph import: any class may have such a method.
        ("def call(state, model):\n    return model.bind_tools(TOOLS).invoke(state)", set()),
        ("from myapp.registry import Registry\nRegistry().bind_tools(handlers)", set()),
        # Importing is not using; a name that no import binds, or a local class of the same name, is not wiring.
        ("from langgraph.prebuilt import tools_condition, ToolNode", set()),
        ("from langgraph.prebuilt import ToolNode\nisinstance(n, ToolNode)", set()),
        ("from langgraph.graph import StateGraph\nclass ToolNode:\n    pass\nnode = ToolNode(tools)", set()),
        ("from langgraph.graph import StateGraph\ng.add_conditional_edges('agent', tools_condition)", set()),
        ("from langgraph.graph import END\nfrom myapp import router\ng.add_edge('a', router.tools_condition)", set()),
        (
            "from typing import TYPE_CHECKING\nif TYPE_CHECKING:\n    from langgraph.prebuilt import ToolNode\nToolNode(t)",
            set(),
        ),
        ("from langchain_core.tools import tool\nmodel.bind(tools=TOOLS)", set()),
    ],
)
def test_tool_wiring(source: str, wired: set[Wiring]) -> None:
    assert _file(source).wiring == wired


OPENAI_AGENT = "from agents import Agent, Runner\nsupport = Agent(name='Support', instructions='x')\n"
SANDBOX_AGENT = "from agents.sandbox import SandboxAgent\nx = SandboxAgent(instructions='x')\n"
REALTIME_AGENT = "from agents.realtime.agent import RealtimeAgent\nx = RealtimeAgent(instructions='x')\n"


def test_openai_agent_is_a_conditional_match() -> None:
    (match,) = _file(OPENAI_AGENT).matches
    assert (match.framework, match.name, match.signature.condition) == (
        "openai-agents",
        "Support",
        Condition.DEPENDENCY,
    )
    (other,) = _matches("import agents\nbot = agents.Agent(name='Bot')\n")
    assert other.framework == "openai-agents"


@pytest.mark.parametrize(
    "source",
    [
        # The SDK's sandbox and realtime agents, from their subpackages and defining modules.
        "from agents.sandbox import Manifest, SandboxAgent\nx = SandboxAgent(instructions='i')",
        "from agents.sandbox.sandbox_agent import SandboxAgent\nx = SandboxAgent(instructions='i')",
        "from agents.realtime import RealtimeAgent\nx = RealtimeAgent(instructions='i')",
        "from agents.realtime.agent import RealtimeAgent\nx = RealtimeAgent(instructions='i')",
        "from agents.sandbox import SandboxAgent as SA\nx = SA(instructions='i')",
        "import agents.sandbox as sb\nx = sb.SandboxAgent(instructions='i')",
        "import agents.realtime as rt\nx = rt.RealtimeAgent(instructions='i')",
        "from agents import realtime\nx = realtime.RealtimeAgent(instructions='i')",
        "import agents\nx = agents.sandbox.SandboxAgent(instructions='i')",
    ],
)
def test_openai_sandbox_and_realtime_agents_are_conditional_matches(source: str) -> None:
    (match,) = _matches(source)
    assert (match.framework, match.name, match.signature.condition) == ("openai-agents", "x", Condition.DEPENDENCY)


@pytest.mark.parametrize(
    ("source", "local", "matched", "asked"),
    [
        (OPENAI_AGENT, {"agents"}, False, ["agents"]),
        (OPENAI_AGENT, set(), True, ["agents"]),
        # The whole module and every module above it are asked about: a local agents package, or a local
        # agents/agent.py in a namespace folder.
        ("from agents.agent import Agent\nx = Agent(name='x')\n", {"agents"}, False, ["agents"]),
        ("from agents.agent import Agent\nx = Agent(name='x')\n", {"agents.agent"}, False, ["agents", "agents.agent"]),
        ("from agents.agent import Agent\nx = Agent(name='x')\n", set(), True, ["agents", "agents.agent"]),
        (SANDBOX_AGENT, {"agents"}, False, ["agents"]),
        (SANDBOX_AGENT, {"agents.sandbox"}, False, ["agents", "agents.sandbox"]),
        (SANDBOX_AGENT, set(), True, ["agents", "agents.sandbox"]),
        (REALTIME_AGENT, {"agents"}, False, ["agents"]),
        (REALTIME_AGENT, {"agents.realtime.agent"}, False, ["agents", "agents.realtime", "agents.realtime.agent"]),
        (REALTIME_AGENT, set(), True, ["agents", "agents.realtime", "agents.realtime.agent"]),
    ],
)
def test_openai_agent_from_a_local_module_is_no_match(
    source: str, local: set[str], matched: bool, asked: list[str]
) -> None:
    seen: list[str] = []

    def is_local(module: str) -> bool:
        seen.append(module)
        return module in local

    assert bool(_file(source, is_local).matches) is matched
    assert seen == asked


def test_only_the_dependency_condition_asks_whether_a_module_is_local() -> None:
    assert len(_file("from crewai import Agent\nx = Agent()\n", lambda _: True).matches) == 1


@pytest.mark.parametrize(
    "source",
    [
        "from crewai.project import load_crew\nx, inputs = load_crew('crew.jsonc')",
        "from crewai.project import load_crew_and_kickoff\nx = load_crew_and_kickoff('crew.jsonc', inputs={})",
        "from crewai.project import load_agent\nx = load_agent('agents/researcher.jsonc')",
        "from crewai.project import load_agent_from_definition\nx = load_agent_from_definition(d, project_root=r)",
        "from crewai.project import load_agent_project\nx = load_agent_project('./support_agent')",
        "from crewai.project.crew_loader import load_crew\nx = load_crew('crew.jsonc')",
        "from crewai.project.json_loader import load_agent\nx = load_agent('agent.json')",
        "from crewai.project.agent_project import load_agent_project\nx = load_agent_project('.')",
    ],
)
def test_crewai_loaders_are_conditional_matches(source: str) -> None:
    (match,) = _matches(source)
    assert (match.framework, match.signature.condition, match.signature.since) == ("crewai", Condition.DEPENDENCY, 5)


def test_harness_agent_is_named_by_its_name_literal() -> None:
    source = (
        "from agent_framework import create_harness_agent\n"
        "from agent_framework.openai import OpenAIChatClient\n"
        "agent = create_harness_agent(OpenAIChatClient(), name='orchestrator', agent_instructions='i')\n"
    )
    (match,) = _matches(source)
    assert (match.framework, match.name, match.named, match.signature.since) == (
        "microsoft-agent-framework",
        "orchestrator",
        True,
        5,
    )


def test_claude_agent_sdk_query_is_named_after_its_function() -> None:
    source = (
        "from claude_agent_sdk import ClaudeAgentOptions, query\n"
        "async def review_code():\n"
        "    options = ClaudeAgentOptions(allowed_tools=['Read', 'Grep'], permission_mode='plan')\n"
        "    async for message in query(prompt='Review utils.py', options=options):\n"
        "        print(message)\n"
    )
    assert _found(source) == [("claude-agent-sdk", 4, "review_code")]


def test_runner_is_not_an_agent() -> None:
    assert _matches("from agents import Runner\nresult = Runner.run_sync(starting_agent, 'hi')\n") == ()
    assert _matches("from agents import Runner\nawait Runner.run(agent, 'hi')\n") == ()


def _crews(source: str) -> list[tuple[str, str, str | None]]:
    return [(m.framework if m.signature.condition is None else "crew", m.name, m.crew) for m in _matches(source)]


CREW_IMPORTS = "from crewai import Agent, Crew, Task\nfrom crewai.project import CrewBase, agent, crew, task\n"


def test_crew_links_variables_and_inline_agents() -> None:
    source = (
        "from crewai import Agent, Crew\n"
        "researcher = Agent(role='r')\n"
        "def main():\n"
        "    writer = Agent(role='w')\n"
        "    team = Crew(agents=[researcher, writer, Agent(role='inline')], tasks=[])\n"
        "    other = Agent(role='o')\n"
    )
    assert _crews(source) == [
        ("crewai", "researcher", "team"),
        ("crewai", "writer", "team"),
        ("crewai", "main", "team"),
        ("crewai", "other", None),
    ]


@pytest.mark.parametrize(
    ("crew", "name"),
    [
        ("Crew(name='Research Team', agents=[researcher])", "Research Team"),
        ("team = Crew(agents=[researcher])", "team"),
        ("def build():\n    return Crew(agents=[researcher])", "build"),
        # A crew built in a method is named after its class, unless named or assigned.
        ("class Team:\n    def crew(self):\n        return Crew(agents=[researcher])", "Team"),
        (
            "class Team:\n    def crew(self):\n        def inner():\n            return Crew(agents=[researcher])",
            "inner",
        ),
        ("class Team:\n    def crew(self):\n        return Crew(name='Research', agents=[researcher])", "Research"),
        ("class Team:\n    def crew(self):\n        team = Crew(agents=[researcher])", "team"),
        ("class Holder:\n    crews = [Crew(agents=[researcher])]", "Holder"),
        ("Crew(agents=[researcher])", "crewai-crew"),
    ],
)
def test_crew_name(crew: str, name: str) -> None:
    source = f"from crewai import Agent, Crew\nresearcher = Agent(role='r')\n{crew}\n"
    assert _crews(source) == [("crewai", "researcher", name)]


def test_crew_links_self_attributes_and_methods() -> None:
    source = (
        CREW_IMPORTS + "class Team:\n"
        "    def __init__(self):\n"
        "        self.researcher = Agent(role='r')\n"
        "    @agent\n"
        "    def writer(self) -> Agent:\n"
        "        return Agent(role='w')\n"
        "    def helper(self) -> Agent:\n"
        "        return Agent(role='h')\n"
        "    def crew(self) -> Crew:\n"
        "        return Crew(agents=[self.researcher, self.writer(), self.helper()], tasks=[])\n"
    )
    assert _crews(source) == [
        ("crewai", "researcher", "Team"),
        ("crewai", "writer", "Team"),
        ("crewai", "helper", None),
    ]


def test_crew_base_class_links_every_agent_method() -> None:
    source = (
        CREW_IMPORTS + "@CrewBase\n"
        "class ResearchCrew:\n"
        "    @agent\n"
        "    def researcher(self) -> Agent:\n"
        "        return Agent(config=self.agents_config['researcher'])\n"
        "    @agent\n"
        "    def reporting_analyst(self) -> Agent:\n"
        "        return Agent(config=self.agents_config['reporting_analyst'])\n"
        "    def not_an_agent_method(self) -> Agent:\n"
        "        return Agent(role='x')\n"
        "    @crew\n"
        "    def crew(self) -> Crew:\n"
        "        return Crew(agents=self.agents, tasks=self.tasks)\n"
    )
    assert _crews(source) == [
        ("crewai", "researcher", "ResearchCrew"),
        ("crewai", "reporting_analyst", "ResearchCrew"),
        ("crewai", "not_an_agent_method", None),
    ]


@pytest.mark.parametrize(
    "source",
    [
        # self.agents outside a @CrewBase class links nothing.
        "from crewai import Agent, Crew\nfrom crewai.project import agent\nclass T:\n"
        "    @agent\n    def a(self):\n        return Agent()\n    def crew(self):\n        return Crew(agents=self.agents)\n",
        # Agents built elsewhere, or dynamically.
        "from crewai import Crew\nfrom myapp.agents import researcher\nteam = Crew(agents=[researcher])\n",
        "from crewai import Crew\nteam = Crew(agents=build_agents(), tasks=[])\n",
        "from crewai import Agent, Crew\ndef f():\n    a = Agent()\ndef g():\n    team = Crew(agents=[a])\n",
    ],
)
def test_crew_linking_no_agent_is_a_match(source: str) -> None:
    assert [m for m in _matches(source) if m.signature.condition == Condition.CREW][0].crew is None
    assert all(m.crew is None for m in _matches(source))


def test_an_agent_in_two_crews_keeps_the_first() -> None:
    source = (
        "from crewai import Agent, Crew\nresearcher = Agent(role='r')\n"
        "first = Crew(agents=[researcher])\nsecond = Crew(agents=[researcher])\n"
    )
    assert _crews(source) == [("crewai", "researcher", "first")]


def test_crew_links_a_list_variable_of_its_scope() -> None:
    source = (
        "from crewai import Agent, Crew\n"
        "def main():\n"
        "    researcher = Agent(role='r')\n"
        "    writer = Agent(role='w')\n"
        "    members = [writer]\n"
        "    members = [researcher]\n"
        "    team = Crew(agents=members)\n"
        "    members = [writer]\n"
        "def other():\n"
        "    members = [x]\n"
    )
    assert _crews(source) == [("crewai", "researcher", "team"), ("crewai", "writer", None)]


def test_crew_list_variable_from_another_scope_links_nothing() -> None:
    source = (
        "from crewai import Agent, Crew\nresearcher = Agent(role='r')\nmembers = [researcher]\n"
        "def main():\n    team = Crew(agents=members)\n"
    )
    assert _crews(source) == [("crewai", "researcher", None), ("crew", "team", None)]


@pytest.mark.parametrize(
    "manager",
    ["manager_agent=boss", "manager_agent=Agent(role='boss')"],
)
def test_crew_links_its_manager_agent(manager: str) -> None:
    source = (
        "from crewai import Agent, Crew\nboss = Agent(role='m')\n"
        f"team = Crew(agents=build(), {manager}, process=Process.hierarchical)\n"
    )
    found = _crews(source)
    assert found[-1][2] == "team"
    assert ("crew", "team", None) not in found


@pytest.mark.parametrize("parts", [1000, 5000])
def test_a_long_dotted_name_is_read_without_recursion(parts: int) -> None:
    assert _matches("import x\nfoo" + ".x" * parts + "()\n") == ()
    assert _matches("import strands\nbot = strands" + ".x" * parts + ".Agent()\n") == ()


def test_a_dotted_name_of_up_to_64_parts_resolves() -> None:
    longest = "import a\nbot = a" + ".b" * 62 + ".Agent()\n"  # 64 parts with ``a`` and ``Agent``.
    rules = RuleSet((Framework("f", ("a",), ("a",)),), (Signature("f", Symbol("a" + ".b" * 62, "Agent"), Shape.CALL),))
    data = longest.encode()
    tree = parse(Language.PYTHON, data)
    assert tree is not None
    imports = extract_imports(Language.PYTHON, tree, data)
    assert [m.name for m in match_python_file("a.py", tree, data, imports, rules).matches] == ["bot"]
    # One part more (65) is no reference, so it never resolves.
    rules = RuleSet((Framework("f", ("a",), ("a",)),), (Signature("f", Symbol("a" + ".b" * 63, "Agent"), Shape.CALL),))
    data = longest.replace(".Agent", ".b.Agent").encode()
    tree = parse(Language.PYTHON, data)
    assert tree is not None
    assert match_python_file("a.py", tree, data, imports, rules).matches == ()


def test_a_name_literal_that_is_not_utf8_is_no_name() -> None:
    data = b'from strands import Agent\nsupport = Agent(name="B\xffot", model="gpt\xff-4o")\n'
    tree = parse(Language.PYTHON, data)
    assert tree is not None
    (match,) = match_python_file("a.py", tree, data, extract_imports(Language.PYTHON, tree, data)).matches
    assert (match.name, match.named, match.model) == ("support", False, None)


# One agent written once in each branch of a conditional: only the first is kept. (code, its line)
ONE_AGENT_IN_BRANCHES = [
    ("if fast:\n    graph = Agent(model=a)\nelse:\n    graph = Agent(model=b)\n", 3),
    ("if a:\n    graph = Agent()\nelif b:\n    graph = Agent()\nelse:\n    graph = Agent()\n", 3),
    ("if a:\n    graph = Agent()\nelse:\n    if b:\n        graph = Agent()\n    else:\n        graph = Agent()\n", 3),
    (
        "try:\n    graph = Agent()\nexcept ImportError:\n    graph = Agent()\nexcept Exception:\n    graph = Agent()\n",
        3,
    ),
    ("graph = Agent() if fast else Agent()\n", 2),
    ("match mode:\n    case 'fast':\n        graph = Agent()\n    case _:\n        graph = Agent()\n", 4),
    (
        "class Bot:\n    def __init__(self, fast):\n        if fast:\n            self.graph = Agent()\n"
        "        else:\n            self.graph = Agent()\n",
        5,
    ),
]


@pytest.mark.parametrize(("code", "line"), ONE_AGENT_IN_BRANCHES)
def test_one_variable_in_exclusive_branches_is_one_agent(code: str, line: int) -> None:
    (match,) = _matches(f"from strands import Agent\n{code}")
    assert (match.name, match.line) == ("graph", line)


def test_a_conditional_expression_is_named_after_its_variable() -> None:
    (match,) = _matches("from strands import Agent\ngraph = Agent() if fast else Agent()\n")
    assert (match.name, match.qualified, match.named) == ("graph", "graph", False)


# Still two agents: a reassignment in one block, two scopes, ``try`` and ``else`` (both run), two
# frameworks, ``name=`` literals, or no variable at all.
TWO_AGENTS = [
    "graph = Agent()\ngraph = Agent()\n",
    "if fast:\n    graph = Agent()\n    graph = Agent()\n",
    "def a():\n    graph = Agent()\ndef b():\n    graph = Agent()\n",
    "if x:\n    def a():\n        graph = Agent()\nelse:\n    def a():\n        graph = Agent()\n",
    "try:\n    graph = Agent()\nexcept E:\n    pass\nelse:\n    graph = Agent()\n",
    "if fast:\n    graph = Agent()\nelse:\n    graph = crewai.Agent(role='r')\n",
    "if fast:\n    Agent(name='Fast')\nelse:\n    Agent(name='Slow')\n",
    "if fast:\n    graph = Agent(name='Bot')\nelse:\n    graph = Agent(name='Bot')\n",
    "if fast:\n    Agent()\nelse:\n    Agent()\n",
    # The ``else`` path builds two agents.
    "if a:\n    graph = Agent()\nelse:\n    graph = Agent()\n    graph = Agent()\n",
]


@pytest.mark.parametrize("code", TWO_AGENTS)
def test_two_agents_stay_two(code: str) -> None:
    assert len(_matches(f"from strands import Agent\nimport crewai\n{code}")) == 2


def test_a_reassignment_after_a_conditional_is_another_agent() -> None:
    source = (
        "from strands import Agent\n"
        "if fast:\n    graph = Agent()\nelse:\n    graph = Agent()\n"
        "graph = Agent()\n"
        "if slow:\n    graph = Agent()\nelse:\n    graph = Agent()\n"
    )
    assert [m.line for m in _matches(source)] == [3, 6, 8]


def test_the_kept_branch_agent_is_the_one_an_executor_absorbs() -> None:
    source = (
        "from langchain.agents import AgentExecutor, create_react_agent\n"
        "if fast:\n    agent = create_react_agent(llm, tools, a)\n"
        "else:\n    agent = create_react_agent(llm, tools, b)\n"
        "executor = AgentExecutor(agent=agent, tools=tools)\n"
    )
    assert _found(source) == [("langchain", 6, "executor")]


def test_many_reassignments_are_matched_quickly() -> None:
    source = "from strands import Agent\ndef f():\n" + "    graph = Agent()\n" * 2000
    started = time.monotonic()
    assert len(_matches(source)) == 2000
    assert time.monotonic() - started < 2


def test_crews_in_branches_are_never_merged() -> None:
    source = (
        "from crewai import Agent, Crew\n"
        "researcher = Agent(role='r')\nwriter = Agent(role='w')\n"
        "if fast:\n    crew = Crew(agents=[researcher])\nelse:\n    crew = Crew(agents=[writer])\n"
    )
    assert _crews(source) == [("crewai", "researcher", "crew"), ("crewai", "writer", "crew")]


@pytest.mark.parametrize(
    ("code", "places"),
    [
        ("researcher = Agent(role='r')", [("researcher",)]),
        ("researcher = Agent(name='Researcher')", [("researcher",)]),
        ("def build():\n    return Agent(role='r')", [("build()",)]),
        ("def build():\n    a = Agent(role='r')\n    return a", [("build()",)]),
        ("class Agents:\n    def researcher(self):\n        return Agent(role='r')", [("Agents.researcher()",)]),
        ("class Agents:\n    def __init__(self):\n        self.a = Agent(role='r')", [("Agents.__init__()",)]),
        ("class Researcher(Agent):\n    pass", [("Researcher()",)]),
        ("if x:\n    researcher = Agent(role='r')", [("researcher",)]),
        ("team = Crew(agents=[x])", [()]),
    ],
)
def test_places_an_agent_can_be_named_by(code: str, places: list[tuple[str, ...]]) -> None:
    assert [m.places for m in _matches(f"from crewai import Agent, Crew\n{code}\n")] == places


def test_same_file_crews_name_no_imported_agents() -> None:
    source = "from crewai import Agent, Crew\nresearcher = Agent(role='r')\nteam = Crew(agents=[researcher])\n"
    assert _file(source).crews == ()


@pytest.mark.parametrize(
    ("code", "members"),
    [
        ("from agents import researcher\nteam = Crew(agents=[researcher])", [("agents", "researcher")]),
        ("from .agents import researcher as r\nteam = Crew(agents=[r])", [(".agents", "researcher")]),
        ("import agents\nteam = Crew(agents=[agents.researcher])", [("agents", "researcher")]),
        ("from . import agents\nteam = Crew(agents=[agents.researcher])", [(".agents", "researcher")]),
        ("from agents import build\nteam = Crew(agents=[build()])", [("agents", "build()")]),
        ("from agents import researcher\nteam = [researcher]\ncrew = Crew(agents=team)", [("agents", "researcher")]),
        ("from agents import boss\nteam = Crew(agents=make(), manager_agent=boss)", [("agents", "boss")]),
        # Methods of an imported agent factory class, called on an instance or straight on the class.
        (
            "from agents import Agents\nagents = Agents()\nr = agents.researcher()\nteam = Crew(agents=[r])",
            [("agents", "Agents.researcher()")],
        ),
        ("from agents import Agents\nteam = Crew(agents=[Agents().researcher()])", [("agents", "Agents.researcher()")]),
        (
            "from agents import Agents\ndef run():\n    a = Agents()\n    r = a.researcher()\n"
            "    return Crew(agents=[r, a.writer()])",
            [("agents", "Agents.researcher()"), ("agents", "Agents.writer()")],
        ),
        (
            "from .agents import Agents\nclass Team:\n    def __init__(self):\n        agents = Agents()\n"
            "        self.r = agents.researcher()\n    def kickoff(self):\n        return Crew(agents=[self.r])",
            [(".agents", "Agents.researcher()")],
        ),
        # A local variable is what it was assigned, not the import of the same name.
        ("from agents import r\nr = build()\nteam = Crew(agents=[r])", []),
        # Nothing an import names.
        ("team = Crew(agents=[researcher])", []),
        ("from agents import Agents\nteam = Crew(agents=[x.researcher()])", []),
    ],
)
def test_crew_names_agents_of_other_modules(code: str, members: list[tuple[str, str]]) -> None:
    found = _file(f"from crewai import Crew\n{code}\n")
    assert [(m.module, m.place) for crew in found.crews for m in crew.members] == members
    if members:
        (crew,) = found.crews
        assert crew.match is not None and found.matches[crew.match].signature.condition == Condition.CREW


def test_a_crew_linking_an_agent_of_its_file_still_names_the_imported_ones() -> None:
    source = (
        "from crewai import Agent, Crew\nfrom agents import writer\n"
        "researcher = Agent(role='r')\nteam = Crew(agents=[researcher, writer])\n"
    )
    found = _file(source)
    assert found.crews == (ImportedCrew("team", (CrewMember("agents", "writer"),), None),)
    assert [(m.name, m.crew) for m in found.matches] == [("researcher", "team")]


@pytest.mark.parametrize(
    "code",
    [
        "def mk(researcher):\n    return Crew(agents=[researcher])",
        "def mk(*, researcher=None):\n    return Crew(agents=[researcher])",
        "def mk(researcher: Agent):\n    return Crew(agents=[researcher])",
        "def mk(*researcher):\n    return Crew(agents=[researcher])",
        "def mk(agents_mod):\n    return Crew(agents=[agents_mod.researcher])",
        "def mk(build):\n    return Crew(agents=[build()])",
        "def mk(researcher):\n    def inner():\n        return Crew(agents=[researcher])\n    return inner",
    ],
)
def test_a_parameter_hides_the_import_of_its_name(code: str) -> None:
    source = f"from crewai import Agent, Crew\nimport agents_mod\nfrom agents_mod import researcher, build\n{code}\n"
    assert _file(source).crews == ()


def test_a_parameter_of_another_function_hides_nothing() -> None:
    source = (
        "from crewai import Crew\nfrom agents_mod import researcher\n"
        "def other(researcher):\n    pass\ndef mk():\n    return Crew(agents=[researcher])\n"
    )
    assert [m.place for crew in _file(source).crews for m in crew.members] == ["researcher"]

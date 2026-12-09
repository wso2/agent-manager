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
Comprehensive tests for trace/models.py

Tests the evaluation-friendly Trace interface including:
- Typed AgentStep union (UserInputStep, LLMReasoningStep, ToolExecutionStep)
- Typed Message union (SystemMessage, UserMessage, AssistantMessage, ToolMessage)
- Trace reconstruction with _get_agent_steps()
- Filtered span access (get_llm_calls, get_tool_calls, etc.)
- Various scenarios: simple, parallel, nested, multi-agent
"""

import pytest
from datetime import datetime

from amp_evaluation.trace.models import (
    # Core types
    Trace,
    TokenUsage,
    # Span types
    LLMSpan,
    ToolSpan,
    RetrieverSpan,
    AgentSpan,
    LLMMetrics,
    ToolMetrics,
    RetrieverMetrics,
    AgentMetrics,
    # Typed messages
    SystemMessage,
    UserMessage,
    AssistantMessage,
    ToolMessage,
    UserInputStep,
    LLMReasoningStep,
    ToolExecutionStep,
    ToolCallInfo,
    ToolDefinition,
    ToolCall,
    RetrievedDoc,
    # Backward compatibility
    TraceMetrics,
    _hash_message,
)


# ============================================================================
# FIXTURES - Common test data
# ============================================================================


@pytest.fixture
def simple_llm_span():
    """A simple LLM span with messages and response."""
    return LLMSpan(
        span_id="llm-1",
        parent_span_id=None,
        start_time=datetime(2026, 1, 1, 12, 0, 0),
        input=[
            SystemMessage(content="You are a helpful assistant."),
            UserMessage(content="What is 2+2?"),
        ],
        output="2+2 equals 4.",
        model="gpt-4",
        vendor="openai",
        metrics=LLMMetrics(
            duration_ms=150.0,
            token_usage=TokenUsage(input_tokens=20, output_tokens=10, total_tokens=30),
        ),
    )


@pytest.fixture
def llm_span_with_tool_calls():
    """An LLM span that requests tool calls."""
    return LLMSpan(
        span_id="llm-2",
        parent_span_id=None,
        start_time=datetime(2026, 1, 1, 12, 0, 0),
        input=[
            UserMessage(content="What's the weather in NYC?"),
        ],
        output="I'll check the weather for you.",
        _tool_calls=[
            ToolCall(id="tc-1", name="get_weather", arguments={"city": "NYC"}),
        ],
        model="gpt-4",
        metrics=LLMMetrics(duration_ms=200.0),
    )


@pytest.fixture
def tool_span():
    """A simple tool execution span."""
    return ToolSpan(
        span_id="tool-1",
        parent_span_id="llm-2",
        start_time=datetime(2026, 1, 1, 12, 0, 1),
        name="get_weather",
        arguments={"city": "NYC"},
        result="72°F and sunny",
        metrics=ToolMetrics(duration_ms=500.0),
    )


@pytest.fixture
def nested_llm_in_tool():
    """An LLM span nested inside a tool (tool calls LLM)."""
    return LLMSpan(
        span_id="llm-nested",
        parent_span_id="tool-complex",
        start_time=datetime(2026, 1, 1, 12, 0, 2),
        input=[
            UserMessage(content="Confirm the reservation"),
        ],
        output="Reservation confirmed for 7pm.",
        model="gpt-4",
        metrics=LLMMetrics(duration_ms=100.0),
    )


@pytest.fixture
def retriever_span():
    """A retrieval span with documents."""
    return RetrieverSpan(
        span_id="retriever-1",
        parent_span_id=None,
        start_time=datetime(2026, 1, 1, 12, 0, 0),
        query="machine learning basics",
        documents=[
            RetrievedDoc(id="doc-1", content="Machine learning is...", score=0.95),
            RetrievedDoc(id="doc-2", content="Deep learning is a subset...", score=0.87),
        ],
        vector_db="pinecone",
        top_k=5,
        metrics=RetrieverMetrics(duration_ms=50.0, documents_retrieved=2),
    )


@pytest.fixture
def agent_span():
    """An agent orchestration span."""
    return AgentSpan(
        span_id="agent-1",
        parent_span_id=None,
        start_time=datetime(2026, 1, 1, 12, 0, 0),
        name="CustomerServiceAgent",
        framework="langchain",
        model="gpt-4",
        system_prompt="You are a customer service agent.",
        available_tools=[ToolDefinition(name="get_order_status"), ToolDefinition(name="refund_order")],
        input="I want to check my order status",
        output="Your order #123 is being shipped.",
        metrics=AgentMetrics(duration_ms=2000.0),
    )


# ============================================================================
# TESTS: Basic Dataclass Functionality
# ============================================================================


class TestTokenUsage:
    """Tests for TokenUsage dataclass."""

    def test_creation(self):
        usage = TokenUsage(input_tokens=100, output_tokens=50, total_tokens=150)
        assert usage.input_tokens == 100
        assert usage.output_tokens == 50
        assert usage.total_tokens == 150

    def test_default_values(self):
        usage = TokenUsage()
        assert usage.input_tokens == 0
        assert usage.output_tokens == 0
        assert usage.total_tokens == 0
        assert usage.cache_read_tokens == 0

    def test_addition(self):
        usage1 = TokenUsage(input_tokens=100, output_tokens=50, total_tokens=150)
        usage2 = TokenUsage(input_tokens=200, output_tokens=100, total_tokens=300)
        combined = usage1 + usage2
        assert combined.input_tokens == 300
        assert combined.output_tokens == 150
        assert combined.total_tokens == 450


class TestTrajectoryMetrics:
    """Tests for TraceMetrics dataclass."""

    def test_creation(self):
        metrics = TraceMetrics(
            total_duration_ms=1000.0,
            token_usage=TokenUsage(input_tokens=100, output_tokens=50, total_tokens=150),
        )
        assert metrics.total_duration_ms == 1000.0

    def test_has_errors(self):
        metrics = TraceMetrics(error_count=0)
        assert not metrics.has_errors

        metrics_with_errors = TraceMetrics(error_count=2)
        assert metrics_with_errors.has_errors


class TestAgentStep:
    """Tests for typed AgentStep union types (UserInputStep, LLMReasoningStep, ToolExecutionStep)."""

    def test_creation_assistant(self):
        step = LLMReasoningStep(
            content="Hello, how can I help?",
            tool_calls=[ToolCallInfo(id="1", name="search", arguments={"q": "test"})],
        )
        assert isinstance(step, LLMReasoningStep)
        assert step.content == "Hello, how can I help?"
        assert len(step.tool_calls) == 1
        assert step.tool_calls[0].name == "search"

    def test_creation_tool_result(self):
        step = ToolExecutionStep(
            tool_name="get_weather",
            tool_input={"city": "NYC"},
            tool_output="72°F",
        )
        assert isinstance(step, ToolExecutionStep)
        assert step.tool_name == "get_weather"
        assert step.tool_output == "72°F"

    def test_nested_steps(self):
        nested_llm = LLMSpan(
            span_id="nested-llm-1",
            input=[UserMessage(content="Confirming...")],
            output="Confirmed.",
        )
        step = ToolExecutionStep(
            tool_name="book_restaurant",
            nested_traces=[nested_llm],
        )
        assert len(step.nested_traces) == 1
        assert isinstance(step.nested_traces[0], LLMSpan)
        assert step.nested_traces[0].output == "Confirmed."


# ============================================================================
# TESTS: Span Types with New Fields
# ============================================================================


class TestLLMSpan:
    """Tests for LLMSpan with new fields."""

    def test_new_fields(self, simple_llm_span):
        assert simple_llm_span.parent_span_id is None
        assert simple_llm_span.start_time == datetime(2026, 1, 1, 12, 0, 0)

    def test_metrics_access(self, simple_llm_span):
        assert simple_llm_span.metrics.duration_ms == 150.0
        assert simple_llm_span.metrics.error is False
        assert simple_llm_span.metrics.token_usage.total_tokens == 30


class TestToolSpan:
    """Tests for ToolSpan with new fields."""

    def test_new_fields(self, tool_span):
        assert tool_span.parent_span_id == "llm-2"
        assert tool_span.start_time == datetime(2026, 1, 1, 12, 0, 1)

    def test_metrics_access(self, tool_span):
        assert tool_span.metrics.duration_ms == 500.0
        assert tool_span.metrics.error is False


class TestRetrieverSpan:
    """Tests for RetrieverSpan with new fields."""

    def test_new_fields(self, retriever_span):
        assert retriever_span.parent_span_id is None
        assert retriever_span.start_time == datetime(2026, 1, 1, 12, 0, 0)

    def test_documents(self, retriever_span):
        assert len(retriever_span.documents) == 2
        assert retriever_span.documents[0].content == "Machine learning is..."


class TestAgentSpanType:
    """Tests for AgentSpan with new fields."""

    def test_new_fields(self, agent_span):
        assert agent_span.parent_span_id is None
        assert agent_span.start_time == datetime(2026, 1, 1, 12, 0, 0)

    def test_content(self, agent_span):
        assert agent_span.name == "CustomerServiceAgent"
        assert agent_span.framework == "langchain"
        assert len(agent_span.available_tools) == 2


# ============================================================================
# TESTS: Trace - Simple Scenarios
# ============================================================================


class TestTrajectorySimple:
    """Tests for basic Trace functionality."""

    def test_creation(self, simple_llm_span):
        trajectory = Trace(
            trace_id="trace-1",
            input="What is 2+2?",
            output="2+2 equals 4.",
            spans=[simple_llm_span],
            metrics=TraceMetrics(),
        )
        assert trajectory.trace_id == "trace-1"
        assert trajectory.input == "What is 2+2?"
        assert trajectory.output == "2+2 equals 4."

    def test_metrics_access(self, simple_llm_span):
        trajectory = Trace(
            trace_id="trace-1",
            input="test",
            output="result",
            spans=[simple_llm_span],
            metrics=TraceMetrics(error_count=0),
        )
        assert not trajectory.metrics.has_errors


class TestTrajectoryGetLLMCalls:
    """Tests for get_llm_calls() method."""

    def test_simple(self, simple_llm_span):
        trajectory = Trace(trace_id="trace-1", spans=[simple_llm_span])
        llm_calls = trajectory.get_llm_calls()
        assert len(llm_calls) == 1
        assert llm_calls[0].span_id == "llm-1"

    def test_include_nested(self, llm_span_with_tool_calls, tool_span, nested_llm_in_tool):
        # Create a tool that has a nested LLM
        complex_tool = ToolSpan(
            span_id="tool-complex",
            parent_span_id="llm-2",
            start_time=datetime(2026, 1, 1, 12, 0, 1),
            name="complex_operation",
            result="done",
        )
        trajectory = Trace(
            trace_id="trace-1",
            spans=[llm_span_with_tool_calls, complex_tool, nested_llm_in_tool],
        )

        # Include nested (default)
        all_llm = trajectory.get_llm_calls(include_nested=True)
        assert len(all_llm) == 2

        # Exclude nested
        root_llm = trajectory.get_llm_calls(include_nested=False)
        assert len(root_llm) == 1
        assert root_llm[0].span_id == "llm-2"


class TestTrajectoryGetToolCalls:
    """Tests for get_tool_calls() method."""

    def test_simple(self, tool_span):
        trajectory = Trace(trace_id="trace-1", spans=[tool_span])
        tools = trajectory.get_tool_calls()
        assert len(tools) == 1
        assert tools[0].name == "get_weather"

    def test_include_nested(self):
        parent_tool = ToolSpan(
            span_id="tool-parent",
            parent_span_id=None,
            name="parent_op",
        )
        nested_tool = ToolSpan(
            span_id="tool-nested",
            parent_span_id="tool-parent",
            name="nested_op",
        )
        trajectory = Trace(trace_id="trace-1", spans=[parent_tool, nested_tool])

        all_tools = trajectory.get_tool_calls(include_nested=True)
        assert len(all_tools) == 2

        root_tools = trajectory.get_tool_calls(include_nested=False)
        assert len(root_tools) == 1
        assert root_tools[0].name == "parent_op"


class TestTrajectoryGetRetrievals:
    """Tests for get_retrievals() method."""

    def test_simple(self, retriever_span):
        trajectory = Trace(trace_id="trace-1", spans=[retriever_span])
        retrievals = trajectory.get_retrievals()
        assert len(retrievals) == 1
        assert retrievals[0].query == "machine learning basics"


class TestTrajectoryFormatEvidence:
    """Tests for format_evidence() method."""

    def test_simple(self, retriever_span):
        trajectory = Trace(trace_id="trace-1", spans=[retriever_span])
        evidence = trajectory.format_evidence()
        assert "Machine learning is..." in evidence
        assert "Deep learning is a subset..." in evidence

    def test_multiple_retrievals(self):
        retrieval1 = RetrieverSpan(
            span_id="r1",
            query="q1",
            documents=[RetrievedDoc(content="Doc 1")],
        )
        retrieval2 = RetrieverSpan(
            span_id="r2",
            query="q2",
            documents=[RetrievedDoc(content="Doc 2")],
        )
        trajectory = Trace(trace_id="trace-1", spans=[retrieval1, retrieval2])
        evidence = trajectory.format_evidence()
        assert "Doc 1" in evidence
        assert "Doc 2" in evidence


class TestTrajectoryGetAgents:
    """Tests for get_agents() method."""

    def test_simple(self, agent_span):
        trajectory = Trace(trace_id="trace-1", spans=[agent_span])
        agents = trajectory.get_agents()
        assert len(agents) == 1
        assert agents[0].name == "CustomerServiceAgent"

    def test_multi_agent(self):
        agent1 = AgentSpan(span_id="a1", name="Manager")
        agent2 = AgentSpan(span_id="a2", name="Worker", parent_span_id="a1")
        trajectory = Trace(trace_id="trace-1", spans=[agent1, agent2])
        agents = trajectory.get_agents()
        assert len(agents) == 2

    def test_io_falls_back_to_llm_spans_when_agent_span_empty(self):
        """Agent-rooted traces (e.g. a LangGraph invoke_agent wrapper) record no
        input/output on the agent span itself. _create_agent_trace must derive
        them from the agent's LLM spans — first user message as the goal, last
        LLM response as the final output — so agent-level judges receive real
        content instead of an empty response."""
        agent = AgentSpan(
            span_id="a1",
            parent_span_id=None,
            start_time=datetime(2026, 1, 1, 12, 0, 0),
            name="LangGraph",
            input="",  # invoke_agent wrapper carries neither
            output="",
        )
        llm1 = LLMSpan(
            span_id="llm-1",
            parent_span_id="a1",
            start_time=datetime(2026, 1, 1, 12, 0, 1),
            input=[UserMessage(content="find accommodations in Spain")],
            output="Let me look that up.",
        )
        llm2 = LLMSpan(
            span_id="llm-2",
            parent_span_id="a1",
            start_time=datetime(2026, 1, 1, 12, 0, 2),
            input=[UserMessage(content="continue")],
            output="Here are five hotels in Spain.",
        )
        # Spans intentionally out of order to prove the fallback sorts by start_time.
        trajectory = Trace(trace_id="t1", spans=[agent, llm2, llm1])
        agent_trace = trajectory._create_agent_trace("a1")
        assert agent_trace.input == "find accommodations in Spain"  # first user msg, earliest span
        assert agent_trace.output == "Here are five hotels in Spain."  # last LLM response

    def test_io_preserved_when_agent_span_has_them(self, agent_span):
        """When the agent span already carries input/output, they are used as-is
        (the LLM-span fallback must not override real agent I/O)."""
        llm = LLMSpan(
            span_id="llm-x",
            parent_span_id="agent-1",
            start_time=datetime(2026, 1, 1, 12, 0, 1),
            input=[UserMessage(content="unrelated turn")],
            output="unrelated response",
        )
        trajectory = Trace(trace_id="t1", spans=[agent_span, llm])
        agent_trace = trajectory._create_agent_trace("agent-1")
        assert agent_trace.input == "I want to check my order status"
        assert agent_trace.output == "Your order #123 is being shipped."

    def test_only_empty_input_falls_back_output_preserved(self):
        """Per-field fallback: an empty input is derived from the LLM spans while
        a pre-populated output is left untouched."""
        agent = AgentSpan(
            span_id="a1",
            parent_span_id=None,
            start_time=datetime(2026, 1, 1, 12, 0, 0),
            name="LangGraph",
            input="",  # only the input is missing
            output="Agent's own final answer.",
        )
        llm = LLMSpan(
            span_id="llm-1",
            parent_span_id="a1",
            start_time=datetime(2026, 1, 1, 12, 0, 1),
            input=[UserMessage(content="the real goal")],
            output="an intermediate llm response",
        )
        trajectory = Trace(trace_id="t1", spans=[agent, llm])
        agent_trace = trajectory._create_agent_trace("a1")
        assert agent_trace.input == "the real goal"  # derived from the LLM span
        assert agent_trace.output == "Agent's own final answer."  # preserved

    def test_only_empty_output_falls_back_input_preserved(self):
        """Per-field fallback: an empty output is derived from the LLM spans while
        a pre-populated input is left untouched."""
        agent = AgentSpan(
            span_id="a1",
            parent_span_id=None,
            start_time=datetime(2026, 1, 1, 12, 0, 0),
            name="LangGraph",
            input="Agent's own goal.",
            output="",  # only the output is missing
        )
        llm = LLMSpan(
            span_id="llm-1",
            parent_span_id="a1",
            start_time=datetime(2026, 1, 1, 12, 0, 1),
            input=[UserMessage(content="an intermediate turn")],
            output="the real final answer",
        )
        trajectory = Trace(trace_id="t1", spans=[agent, llm])
        agent_trace = trajectory._create_agent_trace("a1")
        assert agent_trace.input == "Agent's own goal."  # preserved
        assert agent_trace.output == "the real final answer"  # derived from the LLM span


# ============================================================================
# TESTS: Trace - _get_agent_steps() Reconstruction
# ============================================================================


class TestTrajectoryGetAgentSteps:
    """Tests for _get_agent_steps() conversation reconstruction."""

    def test_simple_llm(self, simple_llm_span):
        """Test reconstruction of a simple LLM conversation.

        System prompts are metadata, not steps. Only user and assistant steps
        are returned.
        """
        trajectory = Trace(trace_id="trace-1", spans=[simple_llm_span])
        steps = trajectory._get_agent_steps()

        # Should have: user, assistant (system is metadata, not a step)
        assert len(steps) >= 2  # At least user + assistant

        # Find the steps by type
        user_steps = [s for s in steps if isinstance(s, UserInputStep)]
        llm_steps = [s for s in steps if isinstance(s, LLMReasoningStep)]

        assert len(user_steps) >= 1
        assert len(llm_steps) >= 1

        # Verify content
        assert user_steps[0].content == "What is 2+2?"
        assert llm_steps[0].content == "2+2 equals 4."

    def test_llm_with_tool_calls(self, llm_span_with_tool_calls, tool_span):
        """Test reconstruction with tool calls."""
        trajectory = Trace(
            trace_id="trace-1",
            spans=[llm_span_with_tool_calls, tool_span],
        )
        steps = trajectory._get_agent_steps()

        # Should have: user, assistant (with tool_calls), tool_result
        assistant_steps = [s for s in steps if isinstance(s, LLMReasoningStep)]
        assert len(assistant_steps) >= 1
        assert len(assistant_steps[0].tool_calls) == 1
        assert assistant_steps[0].tool_calls[0].name == "get_weather"

        tool_steps = [s for s in steps if isinstance(s, ToolExecutionStep)]
        assert len(tool_steps) >= 1
        assert tool_steps[0].tool_name == "get_weather"
        assert tool_steps[0].tool_output == "72°F and sunny"

    def test_nested_tool_with_llm(self):
        """Test reconstruction when a tool calls an LLM internally."""
        parent_llm = LLMSpan(
            span_id="llm-parent",
            input=[UserMessage(content="Book a restaurant")],
            output="I'll book that for you.",
            _tool_calls=[ToolCall(id="tc-1", name="book_restaurant", arguments={})],
        )
        tool = ToolSpan(
            span_id="tool-book",
            parent_span_id="llm-parent",
            name="book_restaurant",
            arguments={"restaurant": "Luigi's"},
            result="Booked!",
        )
        nested_llm = LLMSpan(
            span_id="llm-nested",
            parent_span_id="tool-book",
            input=[UserMessage(content="Confirm booking")],
            output="Booking confirmed.",
        )

        trajectory = Trace(
            trace_id="trace-1",
            spans=[parent_llm, tool, nested_llm],
        )
        steps = trajectory._get_agent_steps()

        # Find the tool execution step
        tool_steps = [s for s in steps if isinstance(s, ToolExecutionStep)]
        assert len(tool_steps) >= 1

        # Check for nested traces
        book_step = next((s for s in tool_steps if s.tool_name == "book_restaurant"), None)
        assert book_step is not None
        assert len(book_step.nested_traces) > 0

    def test_parallel_tool_calls(self):
        """Test reconstruction with parallel tool calls."""
        llm = LLMSpan(
            span_id="llm-1",
            input=[UserMessage(content="Get weather and news")],
            output="I'll check both.",
            _tool_calls=[
                ToolCall(id="tc-1", name="get_weather", arguments={}),
                ToolCall(id="tc-2", name="get_news", arguments={}),
            ],
        )
        tool1 = ToolSpan(
            span_id="tool-weather",
            parent_span_id="llm-1",
            name="get_weather",
            result="Sunny",
            start_time=datetime(2026, 1, 1, 12, 0, 1),
        )
        tool2 = ToolSpan(
            span_id="tool-news",
            parent_span_id="llm-1",
            name="get_news",
            result="Headlines...",
            start_time=datetime(2026, 1, 1, 12, 0, 1),  # Same time (parallel)
        )

        trajectory = Trace(
            trace_id="trace-1",
            spans=[llm, tool1, tool2],
        )
        steps = trajectory._get_agent_steps()

        # Should have tool results for both
        tool_steps = [s for s in steps if isinstance(s, ToolExecutionStep)]
        tool_names = {s.tool_name for s in tool_steps}
        assert "get_weather" in tool_names
        assert "get_news" in tool_names

    def test_with_retrieval(self, retriever_span):
        """Test reconstruction with retrieval step.

        Retrieval is now a ToolExecutionStep with tool_name == 'retrieval'.
        The query is in tool_input and documents are in tool_output.
        """
        trajectory = Trace(trace_id="trace-1", spans=[retriever_span])
        steps = trajectory._get_agent_steps()

        # Retrieval is represented as a ToolExecutionStep with tool_name="retrieval"
        retrieval_steps = [s for s in steps if isinstance(s, ToolExecutionStep) and s.tool_name == "retrieval"]
        assert len(retrieval_steps) == 1

        # Check tool_input contains the query
        assert retrieval_steps[0].tool_input is not None
        assert retrieval_steps[0].tool_input.get("query") == "machine learning basics"

        # Check tool_output contains the documents
        assert retrieval_steps[0].tool_output is not None
        docs = retrieval_steps[0].tool_output.get("documents", [])
        assert len(docs) == 2

    def test_with_agent_system_prompt(self, agent_span, simple_llm_span):
        """Test that agent's system prompt is preserved as metadata, not as a step.

        System prompts are NOT steps anymore. The agent span's system_prompt
        field holds this metadata, and it can be accessed via _create_agent_trace().
        """
        simple_llm_span.parent_span_id = agent_span.span_id
        trajectory = Trace(
            trace_id="trace-1",
            spans=[agent_span, simple_llm_span],
        )
        steps = trajectory._get_agent_steps()

        # System prompts are NOT steps, so there should be no system steps
        # (AgentSpan is a marker, system prompt is metadata)
        # The agent span's system_prompt is accessible via the span itself
        assert agent_span.system_prompt == "You are a customer service agent."

        # Steps should only contain user and assistant steps (no system step type)
        for s in steps:
            assert isinstance(s, (UserInputStep, LLMReasoningStep, ToolExecutionStep))

    def test_for_specific_agent(self):
        """Test getting steps for a specific agent in multi-agent system."""
        agent1 = AgentSpan(
            span_id="agent-manager",
            name="Manager",
            system_prompt="You manage tasks.",
        )
        agent2 = AgentSpan(
            span_id="agent-worker",
            parent_span_id="agent-manager",
            name="Worker",
            system_prompt="You do the work.",
        )
        llm1 = LLMSpan(
            span_id="llm-1",
            parent_span_id="agent-manager",
            input=[UserMessage(content="Delegate task")],
            output="Delegating...",
        )
        llm2 = LLMSpan(
            span_id="llm-2",
            parent_span_id="agent-worker",
            input=[UserMessage(content="Do the work")],
            output="Done!",
        )

        trajectory = Trace(
            trace_id="trace-1",
            spans=[agent1, agent2, llm1, llm2],
        )

        # Get steps for worker agent only
        worker_steps = trajectory._get_agent_steps(agent_span_id="agent-worker")

        # Should include the worker's LLM call
        assert any(s.content == "Done!" for s in worker_steps if isinstance(s, LLMReasoningStep))


# ============================================================================
# TESTS: Edge Cases
# ============================================================================


class TestEdgeCases:
    """Tests for edge cases and error handling."""

    def test_empty_trajectory(self):
        trajectory = Trace(trace_id="trace-1")
        assert trajectory.get_llm_calls() == []
        assert trajectory.get_tool_calls() == []
        assert trajectory.get_retrievals() == []
        assert trajectory.get_agents() == []
        assert trajectory.format_evidence() == "(no evidence available)"
        assert trajectory._get_agent_steps() == []

    def test_missing_parent_span_id(self):
        """Test that missing parent_span_id is handled gracefully."""
        llm = LLMSpan(span_id="llm-1")  # No parent_span_id
        trajectory = Trace(trace_id="trace-1", spans=[llm])
        steps = trajectory._get_agent_steps()
        # Should not crash
        assert isinstance(steps, list)

    def test_llm_with_empty_messages(self):
        """Test LLM span with no messages."""
        llm = LLMSpan(span_id="llm-1", output="Just a response")
        trajectory = Trace(trace_id="trace-1", spans=[llm])
        steps = trajectory._get_agent_steps()
        assistant_steps = [s for s in steps if isinstance(s, LLMReasoningStep)]
        assert len(assistant_steps) == 1
        assert assistant_steps[0].content == "Just a response"

    def test_tool_with_error(self):
        """Test tool span with error."""
        tool = ToolSpan(
            span_id="tool-1",
            name="failing_tool",
            metrics=ToolMetrics(error=True, error_message="Connection failed"),
        )
        trajectory = Trace(trace_id="trace-1", spans=[tool])
        steps = trajectory._get_agent_steps()
        tool_steps = [s for s in steps if isinstance(s, ToolExecutionStep)]
        assert len(tool_steps) == 1
        assert tool_steps[0].error == "Connection failed"

    def test_deeply_nested_tools(self):
        """Test deeply nested tool calls (tool -> tool -> tool)."""
        tool1 = ToolSpan(span_id="t1", name="level1")
        tool2 = ToolSpan(span_id="t2", name="level2", parent_span_id="t1")
        tool3 = ToolSpan(span_id="t3", name="level3", parent_span_id="t2")

        trajectory = Trace(trace_id="trace-1", spans=[tool1, tool2, tool3])

        # All tools with nested
        all_tools = trajectory.get_tool_calls(include_nested=True)
        assert len(all_tools) == 3

        # Root only
        root_tools = trajectory.get_tool_calls(include_nested=False)
        assert len(root_tools) == 1
        assert root_tools[0].name == "level1"

        # Check reconstruction: only the root tool appears as a step
        # (nested tools are children with tool parent, so excluded from root steps).
        # nested_traces only stores LLMSpan and AgentTrace, not child ToolSpans.
        steps = trajectory._get_agent_steps()
        level1_step = next(
            (s for s in steps if isinstance(s, ToolExecutionStep) and s.tool_name == "level1"),
            None,
        )
        assert level1_step is not None
        # Child ToolSpans are not added to nested_traces (only LLMSpan/AgentTrace are)
        assert len(level1_step.nested_traces) == 0

    def test_deeply_nested_tool_with_llm(self):
        """Test nested tool containing an LLM call appears in nested_traces."""
        tool1 = ToolSpan(span_id="t1", name="level1")
        nested_llm = LLMSpan(
            span_id="llm-in-tool",
            parent_span_id="t1",
            input=[UserMessage(content="Nested question")],
            output="Nested answer",
        )

        trajectory = Trace(trace_id="trace-1", spans=[tool1, nested_llm])
        steps = trajectory._get_agent_steps()

        level1_step = next(
            (s for s in steps if isinstance(s, ToolExecutionStep) and s.tool_name == "level1"),
            None,
        )
        assert level1_step is not None
        assert len(level1_step.nested_traces) == 1
        assert isinstance(level1_step.nested_traces[0], LLMSpan)
        assert level1_step.nested_traces[0].output == "Nested answer"


# ============================================================================
# TESTS: Accumulated LLM history deduplication (CrewAI / LangGraph pattern)
# ============================================================================


class TestAccumulatedHistoryDeduplication:
    """
    Tests for the deduplication logic used when agents accumulate the full
    conversation history in each successive LLM call (CrewAI / LangGraph pattern).

    In these frameworks each LLM call contains all prior messages as input,
    so without deduplication UserInputStep and ToolExecutionStep would appear
    once per subsequent LLM call.
    """

    def _make_multi_turn_trace(self):
        """
        Simulate two tool-call turns where each LLM span re-includes the full
        accumulated history (LangGraph / CrewAI style):

          LLM call 1: [User]  → tool_call A
          LLM call 2: [User, AssistantMsg(A), ToolMsg(A_result)] → tool_call B
          LLM call 3: [User, AssistantMsg(A), ToolMsg(A_result),
                       AssistantMsg(B), ToolMsg(B_result)] → Final answer
        """
        tool_a = ToolSpan(span_id="tool-a", name="search", arguments={"q": "foo"}, result="result_A")
        tool_b = ToolSpan(span_id="tool-b", name="lookup", arguments={"id": 1}, result="result_B")
        llm1 = LLMSpan(
            span_id="llm-1",
            input=[UserMessage(content="Find me info")],
            output="",
            _tool_calls=[ToolCall(id="tc-a", name="search", arguments={"q": "foo"})],
        )
        llm2 = LLMSpan(
            span_id="llm-2",
            input=[
                UserMessage(content="Find me info"),
                AssistantMessage(
                    content="",
                    tool_calls=[ToolCall(id="tc-a", name="search", arguments={"q": "foo"})],
                ),
                ToolMessage(content="result_A", tool_call_id="tc-a"),
            ],
            output="",
            _tool_calls=[ToolCall(id="tc-b", name="lookup", arguments={"id": 1})],
        )
        llm3 = LLMSpan(
            span_id="llm-3",
            input=[
                UserMessage(content="Find me info"),
                AssistantMessage(
                    content="",
                    tool_calls=[ToolCall(id="tc-a", name="search", arguments={"q": "foo"})],
                ),
                ToolMessage(content="result_A", tool_call_id="tc-a"),
                AssistantMessage(
                    content="",
                    tool_calls=[ToolCall(id="tc-b", name="lookup", arguments={"id": 1})],
                ),
                ToolMessage(content="result_B", tool_call_id="tc-b"),
            ],
            output="Here is the final answer.",
        )
        return Trace(
            trace_id="trace-dedup",
            spans=[llm1, tool_a, llm2, tool_b, llm3],
        )

    def test_no_duplicate_user_steps(self):
        """UserInputStep must appear exactly once even with 3 LLM spans."""
        trace = self._make_multi_turn_trace()
        steps = trace._get_agent_steps(deduplicate_messages=True)
        user_steps = [s for s in steps if isinstance(s, UserInputStep)]
        assert len(user_steps) == 1
        assert user_steps[0].content == "Find me info"

    def test_no_duplicate_tool_steps(self):
        """Each ToolExecutionStep must appear exactly once."""
        trace = self._make_multi_turn_trace()
        steps = trace._get_agent_steps(deduplicate_messages=True)
        tool_steps = [s for s in steps if isinstance(s, ToolExecutionStep)]
        tool_names = [s.tool_name for s in tool_steps]
        assert tool_names.count("search") == 1
        assert tool_names.count("lookup") == 1

    def test_tool_steps_enriched_from_tool_spans(self):
        """ToolSpans must enrich steps with real tool_input and tool_output."""
        trace = self._make_multi_turn_trace()
        steps = trace._get_agent_steps(deduplicate_messages=True)
        tool_steps = {s.tool_name: s for s in steps if isinstance(s, ToolExecutionStep)}
        assert tool_steps["search"].tool_input == {"q": "foo"}
        assert tool_steps["search"].tool_output == "result_A"
        assert tool_steps["lookup"].tool_input == {"id": 1}
        assert tool_steps["lookup"].tool_output == "result_B"

    def test_correct_step_order(self):
        """Steps must follow User → LLMReasoning → Tool → LLMReasoning → Tool → LLMReasoning."""
        trace = self._make_multi_turn_trace()
        steps = trace._get_agent_steps(deduplicate_messages=True)
        types = [type(s).__name__ for s in steps]
        assert types == [
            "UserInputStep",
            "LLMReasoningStep",
            "ToolExecutionStep",
            "LLMReasoningStep",
            "ToolExecutionStep",
            "LLMReasoningStep",
        ]

    def test_three_llm_spans_produce_three_reasoning_steps(self):
        """One LLMReasoningStep per LLM call."""
        trace = self._make_multi_turn_trace()
        steps = trace._get_agent_steps(deduplicate_messages=True)
        llm_steps = [s for s in steps if isinstance(s, LLMReasoningStep)]
        assert len(llm_steps) == 3


# ============================================================================
# TESTS: Tool name resolution without tool_call_id (positional fallback)
# ============================================================================


class TestToolNameResolutionWithoutId:
    """
    Tests for positional tool name resolution when tool_call_id is absent.

    Some frameworks (LangGraph with certain instrumentation) emit ToolMessages
    without a tool_call_id.  The parser must fall back to matching by position
    against the preceding AssistantMessage's tool_calls list.
    """

    def test_single_tool_no_id(self):
        """Single tool call, no tool_call_id → resolved by position."""
        llm = LLMSpan(
            span_id="llm-1",
            input=[
                UserMessage(content="Help"),
                AssistantMessage(
                    content="",
                    tool_calls=[ToolCall(id="", name="do_thing", arguments={})],
                ),
                ToolMessage(content="done", tool_call_id=""),
            ],
            output="All done.",
        )
        trace = Trace(trace_id="t1", spans=[llm])
        steps = trace._get_agent_steps(deduplicate_messages=True)
        tool_steps = [s for s in steps if isinstance(s, ToolExecutionStep)]
        assert len(tool_steps) == 1
        assert tool_steps[0].tool_name == "do_thing"
        assert tool_steps[0].tool_output == "done"

    def test_two_tools_no_id_correct_order(self):
        """Two sequential tool calls with no tool_call_id → each gets correct name."""
        llm = LLMSpan(
            span_id="llm-1",
            input=[
                UserMessage(content="Help"),
                AssistantMessage(
                    content="",
                    tool_calls=[ToolCall(id="", name="first_tool", arguments={})],
                ),
                ToolMessage(content="result_1", tool_call_id=""),
                AssistantMessage(
                    content="",
                    tool_calls=[ToolCall(id="", name="second_tool", arguments={})],
                ),
                ToolMessage(content="result_2", tool_call_id=""),
            ],
            output="Done.",
        )
        trace = Trace(trace_id="t1", spans=[llm])
        steps = trace._get_agent_steps(deduplicate_messages=True)
        tool_steps = [s for s in steps if isinstance(s, ToolExecutionStep)]
        assert len(tool_steps) == 2
        assert tool_steps[0].tool_name == "first_tool"
        assert tool_steps[0].tool_output == "result_1"
        assert tool_steps[1].tool_name == "second_tool"
        assert tool_steps[1].tool_output == "result_2"

    def test_accumulated_history_positional_fallback(self):
        """
        When AssistantMessage is a duplicate (skipped by dedup) but the
        following ToolMessage is new, positional resolution must still work.
        """
        # LLM call 1: [User, AssistantMsg(A)] — tool result NOT yet in history
        llm1 = LLMSpan(
            span_id="llm-1",
            input=[
                UserMessage(content="Go"),
                AssistantMessage(
                    content="",
                    tool_calls=[ToolCall(id="", name="tool_A", arguments={})],
                ),
            ],
            output="",
            _tool_calls=[ToolCall(id="", name="tool_A", arguments={})],
        )
        # LLM call 2: full history including ToolMsg(A_result) — now new
        llm2 = LLMSpan(
            span_id="llm-2",
            input=[
                UserMessage(content="Go"),
                AssistantMessage(
                    content="",
                    tool_calls=[ToolCall(id="", name="tool_A", arguments={})],
                ),
                ToolMessage(content="A_result", tool_call_id=""),
            ],
            output="Final.",
        )
        trace = Trace(trace_id="t1", spans=[llm1, llm2])
        steps = trace._get_agent_steps(deduplicate_messages=True)
        tool_steps = [s for s in steps if isinstance(s, ToolExecutionStep)]
        assert len(tool_steps) == 1
        assert tool_steps[0].tool_name == "tool_A"
        assert tool_steps[0].tool_output == "A_result"


# ============================================================================
# TESTS: _hash_message distinguishes AssistantMessages by tool calls
# ============================================================================


class TestHashMessage:
    """
    Tests for _hash_message() ensuring AssistantMessages with the same (empty)
    text content but different tool calls produce different hashes.
    Without this, deduplication treats them as identical and skips the second
    one, breaking positional tool name resolution.
    """

    def test_same_content_different_tool_calls_differ(self):
        msg_a = AssistantMessage(
            content="",
            tool_calls=[ToolCall(id="1", name="tool_A", arguments={"x": 1})],
        )
        msg_b = AssistantMessage(
            content="",
            tool_calls=[ToolCall(id="2", name="tool_B", arguments={"y": 2})],
        )
        assert _hash_message(msg_a) != _hash_message(msg_b)

    def test_same_content_same_tool_calls_equal(self):
        msg_a = AssistantMessage(
            content="",
            tool_calls=[ToolCall(id="1", name="tool_A", arguments={"x": 1})],
        )
        msg_b = AssistantMessage(
            content="",
            tool_calls=[ToolCall(id="1", name="tool_A", arguments={"x": 1})],
        )
        assert _hash_message(msg_a) == _hash_message(msg_b)

    def test_no_tool_calls_uses_content(self):
        msg_a = AssistantMessage(content="hello")
        msg_b = AssistantMessage(content="world")
        assert _hash_message(msg_a) != _hash_message(msg_b)

    def test_two_empty_assistant_messages_no_tool_calls_equal(self):
        """Two empty assistant messages with no tool calls hash the same (legitimate dup)."""
        assert _hash_message(AssistantMessage(content="")) == _hash_message(AssistantMessage(content=""))


# ============================================================================
# TESTS: System prompt fallback from LLM SystemMessage
# ============================================================================


class TestSystemPromptFallback:
    """
    Tests for system_prompt fallback from LLM span's SystemMessage when the
    AgentSpan itself doesn't carry a system_prompt.
    """

    def test_system_prompt_from_llm_span_when_agent_span_missing(self):
        agent = AgentSpan(span_id="agent-1", name="MyAgent", system_prompt="")
        llm = LLMSpan(
            span_id="llm-1",
            parent_span_id="agent-1",
            input=[
                SystemMessage(content="You are a helpful assistant."),
                UserMessage(content="Hi"),
            ],
            output="Hello!",
        )
        trace = Trace(trace_id="t1", spans=[agent, llm])
        agent_trace = trace._create_agent_trace("agent-1")
        assert agent_trace.system_prompt == "You are a helpful assistant."

    def test_agent_span_system_prompt_takes_precedence(self):
        agent = AgentSpan(
            span_id="agent-1",
            name="MyAgent",
            system_prompt="Agent-level prompt.",
        )
        llm = LLMSpan(
            span_id="llm-1",
            parent_span_id="agent-1",
            input=[
                SystemMessage(content="LLM-level prompt."),
                UserMessage(content="Hi"),
            ],
            output="Hello!",
        )
        trace = Trace(trace_id="t1", spans=[agent, llm])
        agent_trace = trace._create_agent_trace("agent-1")
        assert agent_trace.system_prompt == "Agent-level prompt."

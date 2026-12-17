# Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
#
# WSO2 LLC. licenses this file to you under the Apache License,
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
Tests for the evaluation runners (Experiment and Monitor).

Tests:
1. Basic runner functionality with explicit evaluator lists
2. Aggregation of results
3. Validation (empty evaluators list raises ValueError)
"""

import pytest
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent.parent / "src"))

from amp_evaluation import evaluator, EvalResult
from amp_evaluation.models import EvaluatorSummary, EvaluatorScore
from amp_evaluation.runner import Monitor, RunResult
from amp_evaluation.evaluators.params import EvalMode
from amp_evaluation.trace import Trace, TraceLoader, parse_traces_for_evaluation

FIXTURES_DIR = Path(__file__).parent / "fixtures"


# ============================================================================
# TEST FIXTURES
# ============================================================================


@pytest.fixture
def sample_traces():
    """Load real traces from fixture file."""
    loader = TraceLoader(file_path=str(FIXTURES_DIR / "sample_traces.json"))
    otel_traces = loader.load_traces()
    return parse_traces_for_evaluation(otel_traces)


# ============================================================================
# TESTS: BASIC RUNNER FUNCTIONALITY
# ============================================================================


class TestMonitorBasic:
    """Test basic Monitor functionality with explicit evaluator lists."""

    def test_runs_all_provided_evaluators(self):
        """Monitor runs all evaluators passed explicitly."""

        @evaluator(name="eval_a")
        def eval_a(trace: Trace) -> EvalResult:
            return EvalResult(score=1.0)

        @evaluator(name="eval_b")
        def eval_b(trace: Trace) -> EvalResult:
            return EvalResult(score=0.5)

        runner = Monitor(evaluators=[eval_a, eval_b])
        assert runner.evaluator_count == 2
        assert set(runner.evaluator_names) == {"eval_a", "eval_b"}

    def test_run_returns_result(self, sample_traces):
        """Run returns a RunResult with proper structure."""

        @evaluator(name="simple_eval")
        def simple_eval(trace: Trace) -> EvalResult:
            return EvalResult(score=1.0 if trace.output else 0.0)

        runner = Monitor(evaluators=[simple_eval])
        result = runner.run(traces=sample_traces)

        assert isinstance(result, RunResult)
        assert result.traces_evaluated == len(sample_traces)
        assert result.evaluators_run == 1
        assert result.success
        assert "simple_eval" in result.scores

    def test_multiple_evaluators_run(self, sample_traces):
        """Multiple evaluators all produce scores."""

        @evaluator(name="length_eval")
        def length_eval(trace: Trace) -> EvalResult:
            return EvalResult(score=min(len(trace.output or "") / 10.0, 1.0))

        @evaluator(name="has_output_eval")
        def has_output_eval(trace: Trace) -> EvalResult:
            return EvalResult(score=1.0 if trace.output else 0.0)

        runner = Monitor(evaluators=[length_eval, has_output_eval])
        result = runner.run(traces=sample_traces)

        assert result.evaluators_run == 2
        assert "length_eval" in result.scores
        assert "has_output_eval" in result.scores


# ============================================================================
# TESTS: AGGREGATION
# ============================================================================


class TestMonitorAggregation:
    """Test result aggregation."""

    def test_default_mean_aggregation(self, sample_traces):
        """Default aggregation is MEAN when none specified."""

        @evaluator(name="constant_eval")
        def constant_eval(trace: Trace) -> EvalResult:
            # Always return 0.8 — deterministic, tests aggregation math
            return EvalResult(score=0.8)

        runner = Monitor(evaluators=[constant_eval])
        result = runner.run(traces=sample_traces)

        assert "constant_eval" in result.scores
        agg = result.scores["constant_eval"]
        assert agg.mean is not None
        assert abs(agg.mean - 0.8) < 0.001  # Mean of constant 0.8 must be 0.8

    def test_individual_scores_included(self, sample_traces):
        """Individual scores with trace_ids are included in results."""

        @evaluator(name="test_eval")
        def custom_eval(trace: Trace) -> EvalResult:
            return EvalResult(score=1.0)

        runner = Monitor(evaluators=[custom_eval])
        result = runner.run(traces=sample_traces)

        summary = result.scores["test_eval"]
        # One score per loaded trace
        assert len(summary.individual_scores) == len(sample_traces)
        # All trace IDs are non-empty strings from the real data
        trace_ids = [s.trace_id for s in summary.individual_scores]
        assert all(isinstance(tid, str) and len(tid) > 0 for tid in trace_ids)


# ============================================================================
# TESTS: VALIDATION
# ============================================================================


class TestMonitorValidation:
    """Test input validation."""

    def test_missing_evaluators_raises_error(self):
        """Monitor with empty evaluators list raises ValueError."""
        with pytest.raises(ValueError, match="At least one evaluator is required"):
            Monitor(evaluators=[])

    def test_single_evaluator_accepted(self):
        """Monitor accepts a single evaluator."""

        @evaluator(name="solo_eval")
        def solo_eval(trace: Trace) -> EvalResult:
            return EvalResult(score=1.0)

        runner = Monitor(evaluators=[solo_eval])
        assert runner.evaluator_count == 1
        assert runner.evaluator_names == ["solo_eval"]


# ============================================================================
# TESTS: Monitor fetch -> sample -> evaluate pipeline (lazy, via trace_fetcher)
# ============================================================================


class _FakeFetcher:
    """Stands in for a TraceFetcher: records the call args and yields lazily,
    like the real generator-based TraceFetcher.fetch_traces does."""

    def __init__(self, otel_traces):
        self._otel_traces = otel_traces
        self.calls = []

    def fetch_traces(self, start_time, end_time):
        self.calls.append((start_time, end_time))
        return iter(self._otel_traces)


@pytest.fixture
def otel_traces():
    """Raw OTELTrace objects (pre-parse), as a fetcher would return them."""
    loader = TraceLoader(file_path=str(FIXTURES_DIR / "sample_traces.json"))
    return loader.load_traces()


class TestMonitorFetchAndSamplePipeline:
    """Monitor.run() should fetch via the configured fetcher, optionally sample,
    then parse/evaluate lazily -- without requiring an explicit `traces=` list."""

    def test_fetches_via_time_range_and_evaluates_all(self, otel_traces):
        evaluated_ids = []

        @evaluator(name="record_trace_id")
        def record_trace_id(trace: Trace) -> EvalResult:
            evaluated_ids.append(trace.trace_id)
            return EvalResult(score=1.0)

        fetcher = _FakeFetcher(otel_traces)
        runner = Monitor(evaluators=[record_trace_id], trace_fetcher=fetcher)

        result = runner.run(start_time="2026-02-01T00:00:00Z", end_time="2026-02-10T00:00:00Z")

        assert fetcher.calls == [("2026-02-01T00:00:00Z", "2026-02-10T00:00:00Z")]
        assert result.traces_evaluated == len(otel_traces)
        assert sorted(evaluated_ids) == sorted(t.traceId for t in otel_traces)

    def test_sample_rate_filters_traces_before_evaluation(self, otel_traces):
        from amp_evaluation.trace.fetcher import sample_traces as deterministic_sample

        expected_ids = {t.traceId for t in deterministic_sample(otel_traces, sample_rate=0.5)}
        # Sanity: the fixture set is small, so make sure the sample isn't trivially
        # "all" or "none" -- otherwise this test wouldn't actually exercise filtering.
        assert 0 < len(expected_ids) < len(otel_traces)

        evaluated_ids = []

        @evaluator(name="record_trace_id")
        def record_trace_id(trace: Trace) -> EvalResult:
            evaluated_ids.append(trace.trace_id)
            return EvalResult(score=1.0)

        fetcher = _FakeFetcher(otel_traces)
        runner = Monitor(evaluators=[record_trace_id], trace_fetcher=fetcher)

        result = runner.run(start_time="s", end_time="e", sample_rate=0.5)

        assert set(evaluated_ids) == expected_ids
        assert result.traces_evaluated == len(expected_ids)

    def test_explicit_traces_param_bypasses_fetcher_and_sampling(self, sample_traces):
        evaluated_ids = []

        @evaluator(name="record_trace_id")
        def record_trace_id(trace: Trace) -> EvalResult:
            evaluated_ids.append(trace.trace_id)
            return EvalResult(score=1.0)

        fetcher = _FakeFetcher(otel_traces=[])
        runner = Monitor(evaluators=[record_trace_id], trace_fetcher=fetcher)

        result = runner.run(traces=sample_traces, sample_rate=0.1)

        assert fetcher.calls == []  # fetcher never invoked
        assert result.traces_evaluated == len(sample_traces)
        assert sorted(evaluated_ids) == sorted(t.trace_id for t in sample_traces)

    def test_unreadable_traces_are_recorded_on_the_result(self, otel_traces):
        @evaluator(name="always_one")
        def always_one(trace: Trace) -> EvalResult:
            return EvalResult(score=1.0)

        class _FetcherReportingFailuresWhileIterating(_FakeFetcher):
            """Like TraceFetcher: starts each fetch with an empty failure set and adds
            to it only while pages are read, so a count taken before iteration is 0."""

            def fetch_traces(self, start_time, end_time):
                self.calls.append((start_time, end_time))
                self.failed_trace_ids = set()
                for i, trace in enumerate(self._otel_traces):
                    if i == 0:
                        self.failed_trace_ids.update({"gone-1", "gone-2"})
                    yield trace

        fetcher = _FetcherReportingFailuresWhileIterating(otel_traces)
        result = Monitor(evaluators=[always_one], trace_fetcher=fetcher).run(start_time="s", end_time="e")

        assert result.metadata["unreadable_trace_count"] == 2
        assert result.traces_evaluated == len(otel_traces)

    def test_missing_trace_source_is_returned_not_raised(self):
        @evaluator(name="always_one")
        def always_one(trace: Trace) -> EvalResult:
            return EvalResult(score=1.0)

        result = Monitor(evaluators=[always_one]).run(start_time="s", end_time="e")

        assert result.errors
        assert "unreadable_trace_count" not in result.metadata


# ============================================================================
# REGRESSION TESTS: Bugs found during code review
# ============================================================================


class TestRunResultSuccess:
    """Regression: RunResult.success must be False when no traces were evaluated."""

    def test_success_false_with_zero_traces(self):
        """An empty run (0 traces evaluated) should NOT be reported as successful."""
        from datetime import datetime

        result = RunResult(
            run_id="test_empty",
            eval_mode=EvalMode.MONITOR,
            started_at=datetime.now(),
            traces_evaluated=0,
            evaluators_run=0,
        )
        assert result.success is False

    def test_success_true_with_traces_and_no_errors(self):
        """A run with evaluated traces and no errors should be successful."""
        from datetime import datetime

        result = RunResult(
            run_id="test_ok",
            eval_mode=EvalMode.MONITOR,
            started_at=datetime.now(),
            traces_evaluated=5,
            evaluators_run=1,
        )
        assert result.success is True

    def test_success_false_with_traces_but_errors(self):
        """A run with errors should not be successful even if traces were evaluated."""
        from datetime import datetime

        result = RunResult(
            run_id="test_errors",
            eval_mode=EvalMode.MONITOR,
            started_at=datetime.now(),
            traces_evaluated=5,
            evaluators_run=1,
            errors=["Something went wrong"],
        )
        assert result.success is False


# ============================================================================
# TESTS: SUMMARY VERBOSITY
# ============================================================================


class TestRunResultSummary:
    """Test RunResult.summary() verbosity levels."""

    @pytest.fixture
    def run_result_with_scores(self):
        from datetime import datetime, timedelta

        started = datetime(2026, 1, 15, 10, 0, 0)
        scores = {
            "latency_performance": EvaluatorSummary(
                evaluator_name="latency_performance",
                count=3,
                skipped_count=0,
                aggregated_scores={"mean": 0.85, "pass_rate": 0.667},
                individual_scores=[
                    EvaluatorScore(trace_id="abc123def456gh", score=0.9, passed=True, explanation="Fast response"),
                    EvaluatorScore(trace_id="xyz789ghi012jk", score=0.8, passed=True, explanation="OK latency"),
                    EvaluatorScore(trace_id="mno345pqr678st", score=0.3, passed=False, explanation="Slow response"),
                ],
                level="trace",
            ),
            "groundedness": EvaluatorSummary(
                evaluator_name="groundedness",
                count=2,
                skipped_count=1,
                aggregated_scores={"mean": 0.75, "pass_rate": 0.5},
                individual_scores=[
                    EvaluatorScore(trace_id="abc123def456gh", score=1.0, passed=True, explanation="No hallucination"),
                    EvaluatorScore(trace_id="xyz789ghi012jk", score=0.5, passed=True),
                    EvaluatorScore(trace_id="mno345pqr678st", skip_reason="Missing data"),
                ],
                level="agent",
            ),
        }

        return RunResult(
            run_id="test-run-001",
            eval_mode=EvalMode.MONITOR,
            started_at=started,
            completed_at=started + timedelta(seconds=5.2),
            traces_evaluated=3,
            evaluators_run=2,
            scores=scores,
            errors=["Error evaluating trace xyz: timeout"],
        )

    def test_default_backward_compatible(self, run_result_with_scores):
        """summary() with no args still works."""
        output = run_result_with_scores.summary()
        assert "test-run-001" in output
        assert "Traces evaluated: 3" in output
        assert "latency_performance" in output
        assert "groundedness" in output

    def test_default_includes_level(self, run_result_with_scores):
        output = run_result_with_scores.summary()
        assert "level: trace" in output
        assert "level: agent" in output

    def test_default_includes_aggregated_scores(self, run_result_with_scores):
        output = run_result_with_scores.summary()
        assert "mean:" in output
        assert "pass_rate:" in output

    def test_compact_no_header(self, run_result_with_scores):
        output = run_result_with_scores.summary(verbosity="compact")
        assert "Evaluation Run:" not in output
        assert "Traces evaluated:" not in output

    def test_compact_one_line_per_evaluator(self, run_result_with_scores):
        output = run_result_with_scores.summary(verbosity="compact")
        lines = [line for line in output.strip().split("\n") if line.strip() and line.strip() != "Scores:"]
        assert len(lines) == 2  # One per evaluator
        assert "count=3" in lines[0]
        assert "mean=" in lines[0]
        assert "pass_rate=" in lines[0]

    def test_compact_omits_errors(self, run_result_with_scores):
        output = run_result_with_scores.summary(verbosity="compact")
        assert "timeout" not in output

    def test_detailed_shows_individual_scores(self, run_result_with_scores):
        output = run_result_with_scores.summary(verbosity="detailed")
        assert "[PASS]" in output
        assert "[FAIL]" in output
        assert "abc123def456" in output
        assert "Fast response" in output

    def test_detailed_shows_skip_reason(self, run_result_with_scores):
        output = run_result_with_scores.summary(verbosity="detailed")
        assert "Missing data" in output
        assert "SKIP" in output

    def test_detailed_shows_explanations(self, run_result_with_scores):
        output = run_result_with_scores.summary(verbosity="detailed")
        assert "No hallucination" in output
        assert "Slow response" in output

    def test_default_shows_errors(self, run_result_with_scores):
        output = run_result_with_scores.summary()
        assert "timeout" in output

    def test_print_summary(self, run_result_with_scores, capsys):
        run_result_with_scores.print_summary(verbosity="compact")
        captured = capsys.readouterr()
        assert "latency_performance" in captured.out
        assert "groundedness" in captured.out


class TestEvaluatorSummarySummary:
    """Test EvaluatorSummary.summary() method."""

    def test_compact_single_line(self):
        summary = EvaluatorSummary(
            evaluator_name="latency_performance",
            count=10,
            skipped_count=2,
            aggregated_scores={"mean": 0.85, "pass_rate": 0.8},
            level="trace",
        )
        output = summary.summary(verbosity="compact")
        assert output.count("\n") == 0
        assert "count=10" in output
        assert "skipped=2" in output
        assert "mean=" in output
        assert "pass_rate=" in output

    def test_compact_no_skipped_when_zero(self):
        summary = EvaluatorSummary(
            evaluator_name="test",
            count=5,
            skipped_count=0,
            aggregated_scores={"mean": 0.9},
            level="trace",
        )
        output = summary.summary(verbosity="compact")
        assert "skipped" not in output

    def test_default_includes_level(self):
        summary = EvaluatorSummary(
            evaluator_name="test_eval",
            count=5,
            aggregated_scores={"mean": 0.9},
            level="agent",
        )
        output = summary.summary(verbosity="default")
        assert "level: agent" in output

    def test_detailed_includes_individual_scores(self):
        summary = EvaluatorSummary(
            evaluator_name="test_eval",
            count=2,
            aggregated_scores={"mean": 0.7},
            individual_scores=[
                EvaluatorScore(trace_id="trace_001abcdef", score=0.9, passed=True, explanation="Good"),
                EvaluatorScore(trace_id="trace_002defghi", score=0.5, passed=True),
            ],
            level="trace",
        )
        output = summary.summary(verbosity="detailed")
        assert "[PASS]" in output
        assert "trace_001abc" in output
        assert "Good" in output


if __name__ == "__main__":
    pytest.main([__file__, "-v"])

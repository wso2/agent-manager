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

"""Content evaluators give a verdict on JSON replies and on patterns that run past their time limit."""

import sys
import time
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).parent.parent / "src"))

from amp_evaluation.evaluators.builtin import standard  # noqa: E402
from amp_evaluation.evaluators.builtin.standard import (  # noqa: E402
    ProhibitedContentEvaluator,
    RequiredContentEvaluator,
)
from amp_evaluation.trace.models import Trace  # noqa: E402

# Backtracks exponentially on a run of "a" that does not end the string.
_SLOW_PATTERN = r"^(a|aa)+$"
_SLOW_OUTPUT = "a" * 40 + "b"


def test_structured_reply_is_checked():
    trace = Trace(trace_id="t", output='{"answer": "ssn 123-45-6789"}')
    assert ProhibitedContentEvaluator(prohibited_strings=["123-45-6789"]).evaluate(trace).passed is False
    assert RequiredContentEvaluator(required_strings=["answer"]).evaluate(trace).passed is True


@pytest.fixture
def short_timeout(monkeypatch):
    monkeypatch.setattr(standard, "PATTERN_TIMEOUT_SECONDS", 0.2)


def test_prohibited_pattern_that_times_out_fails(short_timeout):
    start = time.monotonic()
    result = ProhibitedContentEvaluator(prohibited_patterns=[_SLOW_PATTERN]).evaluate(
        Trace(trace_id="t", output=_SLOW_OUTPUT)
    )
    assert time.monotonic() - start < 2
    assert result.passed is False
    assert "timed out" in result.explanation


def test_required_pattern_that_times_out_is_missing(short_timeout):
    start = time.monotonic()
    result = RequiredContentEvaluator(required_patterns=[_SLOW_PATTERN, "a"]).evaluate(
        Trace(trace_id="t", output=_SLOW_OUTPUT)
    )
    assert time.monotonic() - start < 2
    assert result.passed is False
    assert result.score == 0.5
    assert "Timed out" in result.explanation


@pytest.mark.parametrize("case_sensitive, matches", [(False, True), (True, False)])
def test_patterns_still_match(case_sensitive, matches):
    trace = Trace(trace_id="t", output="Contact SUPPORT today")
    prohibited = ProhibitedContentEvaluator(prohibited_patterns=["support"], case_sensitive=case_sensitive)
    required = RequiredContentEvaluator(required_patterns=["support"], case_sensitive=case_sensitive)
    assert prohibited.evaluate(trace).passed is not matches
    assert required.evaluate(trace).passed is matches


def test_string_and_pattern_both_found_fail():
    result = ProhibitedContentEvaluator(prohibited_strings=["secret"], prohibited_patterns=[r"\d{3}-\d{2}"]).evaluate(
        Trace(trace_id="t", output="secret 123-45")
    )
    assert result.passed is False
    assert "Found 2 prohibited items" in result.explanation


def test_word_boundary_treats_a_following_combining_mark_as_part_of_the_word():
    """regex's \\b, unlike re's, keeps a combining mark with the letter before it (documented on the params)."""
    trace = Trace(trace_id="t", output="secret́ plan")
    assert ProhibitedContentEvaluator(prohibited_patterns=[r"\bsecret\b"]).evaluate(trace).passed is True
    assert ProhibitedContentEvaluator(prohibited_patterns=[r"\bsecret"]).evaluate(trace).passed is False
    assert RequiredContentEvaluator(required_patterns=[r"\bplan\b"]).evaluate(trace).passed is True

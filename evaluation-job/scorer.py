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
Scores one batch. The front starts this file in a process of its own for each request, so the
judge key lives only as long as the batch, and a batch that runs too long can be killed.

stdin is one line of options as JSON, then the request body. The answer is one JSON object
{"status", "body"} on the stdout the process started with. Built-in evaluators and judges run
here; custom code runs in the sandbox. Only the runner's own log lines reach stderr.
"""

import json
import math
import os
import sys
import threading
import time
import unicodedata
from contextlib import contextmanager
from dataclasses import dataclass, field
from typing import Any, Callable, Dict, Iterator, List, Optional, Tuple

import settings as runner_settings
from sandbox import Sandbox

LEVELS = ("trace", "agent", "llm")
KINDS = ("code", "llm_judge")
# The SDKs in the image: a judge connection is an OpenAI- or Anthropic-style address.
JUDGE_PROVIDERS = ("openai", "anthropic")
MAX_EVALUATORS = 50
NAME_LIMIT = 256
SOURCE_LIMIT = 256 * 1024
TEXT_LIMIT = 10_000
HEADER_CHARS = set("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-")
REDIRECTED = "the judge address answered with a redirect, and judge calls follow no redirect"

# Characters dropped from returned text: controls, invisible format marks (zero-width, bidi, tags), line separators.
_HIDDEN_CATEGORIES = frozenset({"Cc", "Cf", "Zl", "Zp"})
# Hangul fillers look like blanks but are letters.
_FILLERS = frozenset("\u115f\u1160\u3164\uffa0")


def _shown(c: str) -> bool:
    """Whether a character stays in text the runner returns: tab, newline and anything visible."""
    if c in "\t\n\r":
        return True
    hidden = unicodedata.category(c) in _HIDDEN_CATEGORIES or c in _FILLERS or "\U000e0000" <= c <= "\U000e007f"
    return not hidden


class BadRequest(ValueError):
    """The request can't be scored as sent."""


class OutOfTime(Exception):
    """The batch has no time left for another judge call."""


class Failed(str):
    """A skip reason that is one item's error."""


@dataclass
class Spec:
    """One evaluator of the request."""

    name: str
    identifier: str
    builtin: bool
    kind: str
    level: str
    source: str
    config: Dict[str, Any]


@dataclass
class Judge:
    """The judge connection of the request."""

    base_url: str
    model: str
    api_key: str
    api_key_header: str


@dataclass
class Batch:
    """What the answer will carry."""

    key: str = ""
    scores: List[dict] = field(default_factory=list)
    errors: List[dict] = field(default_factory=list)

    def text(self, value: Any) -> str:
        """Text as the runner returns it: valid UTF-8, no hidden marks, no judge key, cut to the limit."""
        text = "" if value is None else str(value)
        text = "".join(filter(_shown, text.encode("utf-8", "replace").decode("utf-8")))
        if self.key:
            text = text.replace(self.key, "[judge key]")
        return text[:TEXT_LIMIT]

    def error(self, spec: Spec, message: str) -> None:
        self.errors.append({"evaluator": spec.name, "error": self.text(message)})

    def add(self, spec: Spec, level: str, trace_id: str, span: Any, result: Dict[str, Any]) -> None:
        """One score of spec for a trace, or for a span of it."""
        entry: Dict[str, Any] = {"evaluator": spec.name, "level": level, "traceId": trace_id}
        if span is not None:
            entry["spanId"] = span.span_id
            label = span.agent_name if level == "agent" else span.model
            if label:
                entry["spanLabel"] = self.text(label)
        if "score" in result:
            entry["score"] = result["score"]
            entry["explanation"] = self.text(result.get("explanation"))
        elif "skipReason" in result:
            entry["skipReason"] = self.text(result["skipReason"]) or "skipped"
        else:
            entry["error"] = self.text(result.get("error")) or "failed"
        self.scores.append(entry)


def _string(value: Any, what: str, limit: int, required: bool = True) -> str:
    if value is None and not required:
        return ""
    if not isinstance(value, str) or (required and not value.strip()) or len(value) > limit:
        raise BadRequest(f"{what} must be text of at most {limit} characters")
    return value


def read_request(request: Any, max_traces: int) -> Tuple[List[Spec], Optional[Judge], List[dict]]:
    """Checks the request's shape; anything that only stops one evaluator is left to scoring."""
    if not isinstance(request, dict):
        raise BadRequest("the body must be a JSON object")
    evaluators, traces, judge = request.get("evaluators"), request.get("traces"), request.get("judge")
    if not isinstance(evaluators, list) or not 0 < len(evaluators) <= MAX_EVALUATORS:
        raise BadRequest(f"evaluators must be a list of 1 to {MAX_EVALUATORS}")
    if not isinstance(traces, list) or not 0 < len(traces) <= max_traces:
        raise BadRequest(f"traces must be a list of 1 to {max_traces}")
    specs = []
    for e in evaluators:
        if not isinstance(e, dict):
            raise BadRequest("each evaluator must be an object")
        builtin = e.get("builtin", False)
        config = {} if e.get("config") is None else e["config"]
        if not isinstance(builtin, bool) or not isinstance(config, dict):
            raise BadRequest("an evaluator's builtin must be true or false, and its config an object")
        spec = Spec(
            name=_string(e.get("name"), "an evaluator's name", NAME_LIMIT),
            identifier=_string(e.get("identifier"), "an evaluator's identifier", NAME_LIMIT),
            builtin=builtin,
            kind=_string(e.get("kind"), "an evaluator's kind", NAME_LIMIT, required=False),
            level=_string(e.get("level"), "an evaluator's level", NAME_LIMIT, required=False),
            source=_string(e.get("source"), "an evaluator's source", SOURCE_LIMIT, required=False),
            config=config,
        )
        if not builtin and (spec.kind not in KINDS or spec.level not in LEVELS):
            raise BadRequest(f"a custom evaluator needs a kind ({', '.join(KINDS)}) and a level ({', '.join(LEVELS)})")
        specs.append(spec)
    if len({s.name for s in specs}) != len(specs):
        raise BadRequest("evaluator names must be different")
    for t in traces:
        if not isinstance(t, dict):
            raise BadRequest("each trace must be an object")
        _string(t.get("traceId"), "a trace's traceId", NAME_LIMIT)
    if len({t["traceId"] for t in traces}) != len(traces):
        raise BadRequest("trace IDs must be different")
    connection = None
    if judge is not None:
        if not isinstance(judge, dict):
            raise BadRequest("judge must be an object")
        base_url = _string(judge.get("baseUrl"), "judge.baseUrl", 2048)
        if not base_url.startswith(("http://", "https://")):
            raise BadRequest("judge.baseUrl must be an http or https address")
        header = _string(judge.get("apiKeyHeader"), "judge.apiKeyHeader", 64, required=False) or "api-key"
        if not set(header) <= HEADER_CHARS:
            raise BadRequest("judge.apiKeyHeader must be a header name")
        connection = Judge(
            base_url=base_url,
            model=_string(judge.get("model"), "judge.model", NAME_LIMIT, required=False),
            api_key=_string(judge.get("apiKey"), "judge.apiKey", 8192),
            api_key_header=header,
        )
    return specs, connection, traces


@contextmanager
def judge_connection(judge: Optional[Judge], timeout: float) -> Iterator[None]:
    """Points the library's judges at the request's judge connection, and forgets the key after."""
    from amp_evaluation.config import get_config

    cfg = get_config().llm_judge
    saved = (cfg.api_base, cfg.api_key, cfg.api_key_header, cfg.timeout, cfg.default_model)
    cfg.api_base = judge.base_url if judge else ""
    cfg.api_key = judge.api_key if judge else ""
    cfg.api_key_header = judge.api_key_header if judge else "api-key"
    cfg.timeout = timeout
    if judge and judge.model:
        cfg.default_model = judge.model
    try:
        yield
    finally:
        cfg.api_base, cfg.api_key, cfg.api_key_header, cfg.timeout, cfg.default_model = saved


def _llm_keys() -> frozenset:
    from amp_evaluation.evaluators.base import LLMAsJudgeEvaluator
    from amp_evaluation.evaluators.params import _ParamDescriptor

    return frozenset(name for name, value in vars(LLMAsJudgeEvaluator).items() if isinstance(value, _ParamDescriptor))


def build(spec: Spec, judge: Optional[Judge]) -> Any:
    """The library evaluator for a built-in or a custom judge."""
    from amp_evaluation import builtin
    from amp_evaluation.evaluators.base import FunctionLLMJudge, LLMAsJudgeEvaluator

    import prompts

    if spec.builtin:
        instance = builtin(spec.identifier, **spec.config)
    else:
        llm_keys = _llm_keys()
        fill = prompts.compile_prompt(
            spec.source, spec.level, {k: v for k, v in spec.config.items() if k not in llm_keys}
        )
        llm_config = {k: v for k, v in spec.config.items() if k in llm_keys}
        instance = FunctionLLMJudge(prompts.judge_function(fill, spec.level), name=spec.identifier, **llm_config)
    instance.name = spec.name
    if isinstance(instance, LLMAsJudgeEvaluator):
        if judge is None:
            raise ValueError("this evaluator is an LLM judge, and the request has no judge connection")
        if "/" not in instance.model:
            instance.model = "openai/" + instance.model
        provider = instance.model.replace(":", "/").split("/", 1)[0].lower()
        if provider not in JUDGE_PROVIDERS:
            raise ValueError(f"judge models must start with {' or '.join(JUDGE_PROVIDERS)}/, not {provider}/")
        if provider == "anthropic":
            instance._monitor_omit_temperature = True
    return instance


def _probe(level: str) -> Any:
    """An evaluator at the level that records the items the library would give a custom evaluator, in order."""
    from amp_evaluation import BaseEvaluator, EvalResult
    from amp_evaluation.evaluators.params import EvaluationLevel

    class Probe(BaseEvaluator):
        def __init__(self) -> None:
            self.items: List[Any] = []
            super().__init__()

        def _detect_level(self) -> EvaluationLevel:
            return EvaluationLevel(level)

        def evaluate(self, item, task=None) -> EvalResult:  # type: ignore[override]
            self.items.append(item)
            return EvalResult(score=0.0)

        def plan(self, trace: Any) -> List[Tuple[Any, Optional[int]]]:
            """Each score run() gives for the trace, with its item's index when the code must score it."""
            seen = len(self.items)
            try:
                scores = self.run(trace)
            except Exception:
                del self.items[seen:]
                raise
            # run() skips some items itself; the others were recorded by evaluate(), in the same order.
            pending = iter(range(seen, len(self.items)))
            return [(s, None if s.skip_reason is not None else next(pending)) for s in scores]

    return Probe()


def _result(score: Any) -> Dict[str, Any]:
    if isinstance(score.skip_reason, Failed):
        return {"error": str(score.skip_reason)}
    if score.skip_reason is not None:
        return {"skipReason": score.skip_reason}
    value = score.score
    if isinstance(value, (int, float)) and not isinstance(value, bool) and math.isfinite(value) and 0 <= value <= 1:
        return {"score": float(value), "explanation": score.explanation}
    return {"error": "the evaluator gave no score from 0 to 1"}


class Scorer:
    """Scores the batch's traces with each evaluator in turn."""

    def __init__(self, cfg: runner_settings.Settings, custom_code_off: str, sandbox: Optional[Sandbox], seconds: float):
        self.cfg = cfg
        self.custom_code_off = custom_code_off
        self.sandbox = sandbox
        self.stop_at = time.monotonic() + seconds * 0.8
        self.redirected = False

    def late(self) -> bool:
        return time.monotonic() > self.stop_at

    def http_client(self, model: str) -> Any:
        """An HTTP client for one judge call that follows no redirect and notes when it gets one."""
        import anthropic
        import openai

        async def note(response: Any) -> None:
            if response.is_redirect:
                self.redirected = True

        sdk: Any = anthropic if model.replace(":", "/").split("/", 1)[0].lower() == "anthropic" else openai
        return sdk.DefaultAsyncHttpxClient(follow_redirects=False, event_hooks={"response": [note]})

    def judge_call(self, attempts: int) -> Callable[[str], dict]:
        """The library's settings for one judge call, with no SDK retries and a timeout that ends by the stop mark."""
        from amp_evaluation.evaluators.base import LLMAsJudgeEvaluator

        def kwargs(model: str) -> dict:
            left = self.stop_at - time.monotonic()
            if left < 1:
                raise OutOfTime()
            found = LLMAsJudgeEvaluator._gateway_kwargs(model)
            timeout = min(float(self.cfg.judge_timeout_seconds), left / attempts)
            client = {"max_retries": 0, "timeout": timeout, "http_client": self.http_client(model)}
            return {**found, "client_args": {**found.get("client_args", {}), **client}}

        return kwargs

    def score(self, request: Any) -> Batch:
        from amp_evaluation.trace import parse_trace_for_evaluation
        from amp_evaluation.trace.fetcher import _parse_trace

        specs, judge, raw = read_request(request, self.cfg.max_traces)
        batch = Batch(key=judge.api_key if judge and len(judge.api_key) >= 4 else "")
        traces: List[Tuple[str, Any]] = []
        for t in raw:
            try:
                traces.append((t["traceId"], parse_trace_for_evaluation(_parse_trace(t))))
            except Exception as e:
                traces.append((t["traceId"], f"the trace could not be read: {type(e).__name__}"))
        with judge_connection(judge, float(self.cfg.judge_timeout_seconds)):
            for spec in specs:
                if self.late():
                    batch.error(spec, "the batch ran out of time before this evaluator")
                elif spec.builtin or spec.kind == "llm_judge":
                    self.in_process(spec, judge, traces, batch)
                else:
                    self.custom_code(spec, traces, batch)
        return batch

    def in_process(self, spec: Spec, judge: Optional[Judge], traces: List[Tuple[str, Any]], batch: Batch) -> None:
        from amp_evaluation import EvalResult
        from amp_evaluation.evaluators.base import LLMAsJudgeEvaluator

        try:
            instance = build(spec, judge)
            level = instance.level.value
        except Exception as e:
            batch.error(spec, f"the evaluator could not be set up: {type(e).__name__}: {e}")
            return
        if isinstance(instance, LLMAsJudgeEvaluator):
            instance._gateway_kwargs = self.judge_call(instance.max_retries + 1)  # type: ignore[assignment]
            late = f"the batch ran out of time before this {'trace' if level == 'trace' else 'span'}"
            evaluate = instance.evaluate

            def one_item(*args: Any) -> Any:
                """Judges one item; what stops it is that item's error, so the items scored before it are kept."""
                self.redirected = False
                try:
                    result = evaluate(*args)
                except OutOfTime:
                    result = EvalResult.skip(Failed(late))
                except Exception as e:
                    result = EvalResult.skip(Failed(f"{type(e).__name__}: {e}"))
                return EvalResult.skip(Failed(REDIRECTED)) if self.redirected else result

            instance.evaluate = one_item  # type: ignore[method-assign]
        for trace_id, trace in traces:
            if isinstance(trace, str):
                batch.add(spec, level, trace_id, None, {"error": trace})
            elif self.late():
                batch.add(spec, level, trace_id, None, {"error": "the batch ran out of time before this trace"})
            else:
                try:
                    for s in instance.run(trace):
                        batch.add(spec, level, trace_id, s.span_context, _result(s))
                except Exception as e:
                    batch.add(spec, level, trace_id, None, {"error": f"{type(e).__name__}: {e}"})

    def custom_code(self, spec: Spec, traces: List[Tuple[str, Any]], batch: Batch) -> None:
        off = self.custom_code_off or (self.sandbox.broken if self.sandbox else "the sandbox is missing")
        if off:
            batch.error(spec, f"custom code is off: {off}")
            return
        if not spec.source.strip():
            batch.error(spec, "the evaluator has no source")
            return
        assert self.sandbox is not None
        probe = _probe(spec.level)
        # Each row: a trace, then the error that stops it, or a score of the library with its item's index.
        plan: List[Tuple[str, Any, Optional[int]]] = []
        for trace_id, trace in traces:
            if isinstance(trace, str):
                plan.append((trace_id, trace, None))
                continue
            try:
                plan.extend((trace_id, s, index) for s, index in probe.plan(trace))
            except Exception as e:
                plan.append((trace_id, f"the trace could not be read: {type(e).__name__}", None))
        results: Optional[List[dict]] = []
        if probe.items:
            outcome = self.sandbox.run(spec.identifier, spec.source, spec.config, spec.level, probe.items)
            if outcome.results is None:
                batch.error(spec, outcome.error)
            results = outcome.results
        for trace_id, s, index in plan:
            if isinstance(s, str):
                batch.add(spec, spec.level, trace_id, None, {"error": s})
            elif index is None:
                batch.add(spec, spec.level, trace_id, s.span_context, _result(s))
            elif results is not None:
                batch.add(spec, spec.level, trace_id, s.span_context, results[index])


def answer(options: dict, body: bytes, cfg: runner_settings.Settings) -> Tuple[int, dict, str]:
    """The status and body for one request, and why the sandbox stopped running code during it, if it did."""
    off = str(options.get("customCodeOff") or "")
    sandbox = None if off else Sandbox(cfg.limits)
    scorer = Scorer(cfg, off, sandbox, float(options.get("seconds") or cfg.batch_seconds))
    try:
        request = json.loads(body)
    except (ValueError, RecursionError):
        return 400, {"error": "the body is not valid JSON"}, ""
    try:
        batch = scorer.score(request)
    except BadRequest as e:
        return 400, {"error": str(e)}, ""
    return 200, {"scores": batch.scores, "errors": batch.errors}, sandbox.broken if sandbox else ""


def main() -> None:
    runner_settings.hide_memory()
    results = os.fdopen(os.dup(1), "w", encoding="utf-8")
    logs = os.fdopen(os.dup(2), "w", encoding="utf-8")
    quiet = os.open(os.devnull, os.O_RDWR)
    for fd in (1, 2):
        os.dup2(quiet, fd)
    logger = runner_settings.configure_logging(logs)
    sys.excepthook = lambda kind, value, tb: logger.error("scorer failed", extra={"fields": {"error": kind.__name__}})
    threading.excepthook = lambda args: logger.error(
        "scorer thread failed", extra={"fields": {"error": args.exc_type.__name__}}
    )
    started = time.monotonic()
    options = json.loads(sys.stdin.buffer.readline())
    body = sys.stdin.buffer.read()
    status, payload, off = answer(options, body, runner_settings.load())
    del body
    fields = {"status": status, "seconds": round(time.monotonic() - started, 1)}
    if status == 200:
        fields.update(scores=len(payload["scores"]), errors=len(payload["errors"]))
    logger.info("scored a batch", extra={"fields": fields})
    if off:
        logger.warning("custom code is off for the rest of the batch", extra={"fields": {"reason": off}})
    results.write(json.dumps({"status": status, "body": payload}))
    results.flush()
    os._exit(0)


if __name__ == "__main__":
    main()

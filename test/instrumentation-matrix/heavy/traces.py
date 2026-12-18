"""Reads a heavy-tier agent's spans back from observability-query.

After an agent is invoked, the observability collector writes its spans to the
trace store, and observability-query, the observability module's query
service, reads them. It reads one agent's traces at a time, named by the IDs of
its project and agent, with a signed-in user's token:

  1. list the agent's traces     GET /api/v1/traces?projectId=&agentId=&startTime=&endTime=
  2. list each trace's spans     GET /api/v1/traces/{traceId}/spans?projectId=&agentId=&startTime=&endTime=
  3. read each span              GET /api/v1/traces/{traceId}/spans/{spanId}?projectId=&agentId=

Step 3 returns a span with its `name`, `kind`, `attributes` (raw gen_ai.* map),
`resource` and trace, span and parent IDs: the shape the emission tier's
ContractValidator and classify_span already read, so no separate heavy
contract is needed.
"""
from __future__ import annotations

import time
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone

import requests

from heavy.acp_client import AcpClient

_HTTP_TIMEOUT_S = 30
_POLL_S = 10
# A trace's spans are read in one page: the span list's default page is 10.
_SPAN_PAGE = 1000
# Spans index incrementally: a chat turn's chain/embedding spans land before
# the llm completion span. Don't return on the first non-empty fetch — wait
# until the span count holds steady across this many consecutive polls so
# late-arriving spans aren't missed.
_SETTLE_POLLS = 2


@dataclass
class TraceScope:
    """Where one agent's traces are read: observability-query's URL and the
    IDs of the agent and its project."""
    query_url: str
    project_id: str
    agent_id: str


def _rfc3339(dt: datetime) -> str:
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def poll_traces(client: AcpClient, scope: TraceScope, timeout_s: int = 120) -> list[dict]:
    """Block until observability-query has spans for the agent, then return
    them as a flat list of span dicts. Empty list after the window means
    "no spans captured" — the driver maps that to NO_SPANS_CAPTURED.

    The window is anchored to invocation time (the driver calls this right
    after /chat returns), widened ±5m to absorb clock skew + indexing lag.
    """
    now = datetime.now(timezone.utc)
    window = {
        "startTime": _rfc3339(now - timedelta(minutes=5)),
        "endTime": _rfc3339(now + timedelta(minutes=5)),
    }
    base = scope.query_url.rstrip("/") + "/api/v1"
    ids = {"projectId": scope.project_id, "agentId": scope.agent_id}
    session = requests.Session()

    deadline = time.monotonic() + timeout_s
    got_clean_response = False
    last_error: str | None = None
    best_spans: list[dict] = []
    last_count = -1
    stable_polls = 0
    while True:
        trace_ids, err = _list_trace_ids(session, client, base, ids, window)
        if err is None:
            got_clean_response = True
        else:
            last_error = err

        spans: list[dict] = []
        for trace_id in trace_ids:
            for span_id in _list_span_ids(session, client, base, ids, window, trace_id):
                detail = _get_span_detail(session, client, base, ids, trace_id, span_id)
                if detail is not None:
                    spans.append(_to_validator_span(detail))

        if spans:
            best_spans = spans
            # Settled once the count holds steady across consecutive polls —
            # this lets the late llm span join the early chain/embedding ones.
            if len(spans) == last_count:
                stable_polls += 1
                if stable_polls >= _SETTLE_POLLS:
                    return spans
            else:
                stable_polls = 0
            last_count = len(spans)

        # Stop before a sleep would overrun the deadline.
        if time.monotonic() + _POLL_S >= deadline:
            break
        time.sleep(_POLL_S)

    if best_spans:
        return best_spans
    # Distinguish "answered 200 but no traces" (genuinely empty → the driver
    # maps [] to no-spans-captured) from "every list call errored"
    # (transport/HTTP problem → raise so the driver records a pipeline-error,
    # not a misleading no-spans-captured).
    if not got_clean_response:
        raise RuntimeError(
            f"trace listing never succeeded within {timeout_s}s "
            f"(last error: {last_error})"
        )
    return []


def _auth_get(session, client: AcpClient, url: str, params: dict):
    return session.get(
        url,
        params=params,
        headers={"Authorization": f"Bearer {client.access_token()}"},
        timeout=_HTTP_TIMEOUT_S,
    )


def _list_trace_ids(session, client, base, ids, window):
    """Returns (trace_ids, error). error is None on a clean 200; a short
    string on transport/HTTP failure so the caller can tell "empty" from
    "broken"."""
    try:
        resp = _auth_get(
            session, client, f"{base}/traces",
            params={**ids, **window, "limit": 50, "sortOrder": "desc"},
        )
    except requests.RequestException as e:
        return [], f"request failed: {e}"
    if resp.status_code != 200:
        return [], f"status {resp.status_code}: {resp.text[:200]}"
    return [t["traceId"] for t in resp.json().get("traces", [])], None


def _list_span_ids(session, client, base, ids, window, trace_id) -> list[str]:
    resp = _auth_get(
        session, client, f"{base}/traces/{trace_id}/spans",
        params={**ids, **window, "limit": _SPAN_PAGE},
    )
    if resp.status_code != 200:
        return []
    return [s["spanId"] for s in resp.json().get("spans", [])]


def _get_span_detail(session, client, base, ids, trace_id, span_id) -> dict | None:
    resp = _auth_get(session, client, f"{base}/traces/{trace_id}/spans/{span_id}", params=ids)
    if resp.status_code != 200:
        return None
    return resp.json()


def _to_validator_span(detail: dict) -> dict:
    """Coerce a span from observability-query into the dict shape the
    ContractValidator + classify_span expect."""
    return {
        "name": detail.get("name", ""),
        "kind": detail.get("kind", ""),
        "attributes": detail.get("attributes", {}) or {},
        "traceId": detail.get("traceId", ""),
        "spanId": detail.get("spanId", ""),
        "parentSpanId": detail.get("parentSpanId"),
        "resource": detail.get("resource", {}) or {},
    }

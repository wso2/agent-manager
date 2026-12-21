from __future__ import annotations

from pathlib import Path

_HERE = Path(__file__).parent


class TraceloopProvider:
    name = "traceloop"

    def package_specs(self, version: str) -> list[str]:
        return [
            f"traceloop-sdk=={version}",
            # Mirrors libs/amp-instrumentation/pyproject.toml, which keeps
            # wrapt below 2.0 until the matrix covers wrapt 2.x.
            "wrapt<2.0.0",
            # Mirrors requirements.in: traceloop-sdk imports requests undeclared.
            "requests",
            "opentelemetry-sdk",
            "opentelemetry-api",
        ]

    def bootstrap_module(self) -> Path:
        # Auto-loaded by Python at interpreter startup when this file's parent
        # directory is on PYTHONPATH. Filename must literally be sitecustomize.py.
        return _HERE / "bootstrap" / "traceloop" / "sitecustomize.py"

    def contract_schema_id(self) -> str:
        return "traceloop/v1"

    def normalize_span(self, raw_span):
        return raw_span

from __future__ import annotations

from pathlib import Path

_HERE = Path(__file__).parent


def _before_0_64(version: str) -> bool:
    return tuple(int(part) for part in version.split(".")[:2]) < (0, 64)


class TraceloopProvider:
    name = "traceloop"

    def package_specs(self, version: str) -> list[str]:
        return [
            f"traceloop-sdk=={version}",
            # Mirrors libs/amp-instrumentation/pyproject.toml: wrapt 2.x
            # removed the `module=` kwarg that opentelemetry-instrumentation-*
            # 0.61.0 still calls.
            "wrapt<2.0.0",
            # Mirrors requirements.in: traceloop-sdk imports requests undeclared.
            "requests",
            # 1.46.0 removed LogExporter, which traceloop-sdk imports up to
            # 0.63.x without capping the SDK; 0.64.0 supports the new logs API.
            "opentelemetry-sdk<1.46.0" if _before_0_64(version) else "opentelemetry-sdk",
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

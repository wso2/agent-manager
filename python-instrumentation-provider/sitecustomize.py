import os
import logging

logging.basicConfig(level=logging.INFO)
logger = logging.getLogger(__name__)

try:
    # Use traceloop-sdk for OpenLLMetry instrumentation
    from traceloop.sdk import Traceloop

    # Validate and read required configuration
    otel_endpoint = os.getenv("AMP_OTEL_ENDPOINT")
    api_key = os.getenv("AMP_AGENT_API_KEY")

    if not otel_endpoint or not api_key:
        raise ValueError(
            "Missing required environment variables for Automatic Tracing: AMP_OTEL_ENDPOINT, AMP_AGENT_API_KEY"
        )

    # These are process-global, so keep what the application already set.
    # Either variable can opt out of content capture, and neither re-enables it.
    trace_content = all(
        (os.getenv(var) or "true").lower() == "true"
        for var in ("AMP_TRACE_CONTENT", "TRACELOOP_TRACE_CONTENT")
    )
    os.environ["TRACELOOP_TRACE_CONTENT"] = "true" if trace_content else "false"
    os.environ.setdefault("TRACELOOP_METRICS_ENABLED", "false")

    # Initialize Traceloop with environment variables
    Traceloop.init(
        telemetry_enabled=False,
        api_endpoint=otel_endpoint,
        headers={"x-amp-api-key": api_key},
    )
    logger.info("Automatic Tracing initialized successfully.")
except Exception as e:
    logger.exception(f"Failed to initialize Automatic Tracing: {e}")

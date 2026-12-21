# Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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
Instrumentation initialization logic.
This module contains the core initialization function for instrumentation.
"""

import os
import logging
import sys
import threading

from opentelemetry import trace

from ..conversation import add_conversation_id_processor
from . import constants as env_vars

# Track initialization state with thread safety
_initialized = False
_init_lock = threading.Lock()


def configure_logging() -> None:
    """
    Configure logging for the amp_instrumentation package based on AMP_DEBUG environment variable.

    If AMP_DEBUG=1, enables debug logging to stderr for the entire package.
    Otherwise, uses NullHandler to remain silent.
    """
    if os.getenv(env_vars.AMP_DEBUG) == "1":
        # Enable debug logging for package developers
        handler = logging.StreamHandler(sys.stderr)
        handler.setFormatter(
            logging.Formatter("%(asctime)s - %(name)s - %(levelname)s - %(message)s")
        )

        # Configure the package root logger so all child loggers inherit
        amp_logger = logging.getLogger("amp_instrumentation")
        if len(amp_logger.handlers) == 0:
            amp_logger.addHandler(handler)
            amp_logger.setLevel(logging.DEBUG)
        # Prevent propagation to root logger (always set, even if handlers exist)
        amp_logger.propagate = False
    else:
        # Use NullHandler by default
        amp_logger = logging.getLogger("amp_instrumentation")
        if len(amp_logger.handlers) == 0:
            amp_logger.addHandler(logging.NullHandler())
        # Prevent propagation to root logger (always set, even if handlers exist)
        amp_logger.propagate = False


class ConfigurationError(Exception):
    """Raised when required configuration is missing or invalid."""

    pass


def agent_key_headers(api_key: str) -> dict[str, str]:
    """Return the headers that carry the agent key: as a bearer token and as x-amp-api-key."""
    return {"authorization": f"Bearer {api_key}", "x-amp-api-key": api_key}


def _get_required_env_var(var_name: str) -> str:
    """
    Get a required environment variable or raise ConfigurationError.

    Raises:
        ConfigurationError: If the variable is missing or empty.
    """
    value = os.getenv(var_name)
    if not value or not value.strip():
        raise ConfigurationError(
            f"Environment variable '{var_name}' is required but not set."
        )
    return value.strip()


def _trace_content_enabled() -> bool:
    """
    Whether to capture prompt/completion content (default: true). Either
    AMP_TRACE_CONTENT or TRACELOOP_TRACE_CONTENT can opt out. As in Traceloop,
    any value but "true" is off.
    """
    return all(
        (os.getenv(var) or "true").lower() == "true"
        for var in (env_vars.AMP_TRACE_CONTENT, env_vars.TRACELOOP_TRACE_CONTENT)
    )


def initialize_instrumentation() -> None:
    """
    Initialize instrumentation from environment variables.
    """
    global _initialized

    # Get logger for this module
    logger = logging.getLogger(__name__)

    with _init_lock:
        if _initialized:
            logger.debug("Instrumentation already initialized, skipping.")
            return

        try:
            # Validate and read required configuration
            otel_endpoint = _get_required_env_var(env_vars.AMP_OTEL_ENDPOINT)
            api_key = _get_required_env_var(env_vars.AMP_AGENT_API_KEY)

            # Get optional agent version
            agent_version = os.getenv(env_vars.AMP_AGENT_VERSION)

            # These are process-global, so keep what the application already set.
            os.environ[env_vars.TRACELOOP_TRACE_CONTENT] = (
                "true" if _trace_content_enabled() else "false"
            )
            os.environ.setdefault(env_vars.TRACELOOP_METRICS_ENABLED, "false")

            # Import and initialize Traceloop
            from traceloop.sdk import Traceloop

            # Build resource attributes
            resource_attributes = {}
            if agent_version:
                resource_attributes["agent-manager/agent-version"] = agent_version

            # Initialize Traceloop with configuration
            Traceloop.init(
                telemetry_enabled=False,
                api_endpoint=otel_endpoint,
                headers=agent_key_headers(api_key),
                resource_attributes=resource_attributes,
            )

            # Traceloop installs its provider globally; add to it, keeping Traceloop's processor.
            add_conversation_id_processor(trace.get_tracer_provider())

            _initialized = True
            logger.info("Instrumentation initialized successfully.")

        except ConfigurationError as e:
            logger.error(f"Configuration error: {e}")
            raise

        except ImportError as e:
            logger.error(f"Failed to import traceloop-sdk: {e}.")
            raise

        except Exception as e:
            logger.exception(
                f"Unexpected error during instrumentation initialization: {e}"
            )
            raise

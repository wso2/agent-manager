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
Choreo Labs Agent Management Platform - Automatic Instrumentation Package

This package provides automatic tracing instrumentation for Python applications
using the Traceloop SDK and OpenTelemetry. For agents that instrument themselves
against the AMP manual-instrumentation contract, :func:`init_otel` configures the
OTLP exporter without doing any instrumentation.
"""

from importlib.metadata import PackageNotFoundError, version

from .otel import init_otel

try:
    # Single source of truth: the version baked into the installed distribution
    # (set from pyproject.toml's `version`, which the release pipeline updates).
    __version__ = version("amp-instrumentation")
except PackageNotFoundError:  # running from a source checkout, not installed
    __version__ = "0.0.0"

__all__ = ["init_otel"]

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
Monitor production traces using the TraceFetcher API.

This sample demonstrates fetching traces from a real trace service API
and evaluating them with the Monitor runner. This is the recommended
approach for continuous monitoring of production agent behavior.

Prerequisites:
    1. Set environment variables (see .env.example)
    2. Ensure the trace service is accessible

Usage:
    python run.py
    python run.py --start 2025-01-01T00:00:00Z --end 2025-01-02T00:00:00Z
"""

import os
import sys
import argparse
from pathlib import Path
from datetime import datetime, timedelta, timezone

# Add sample dir to path for evaluator imports
sys.path.insert(0, str(Path(__file__).parent))

from amp_evaluation import Monitor, discover_evaluators, builtin
from amp_evaluation.trace import TraceFetcher

import evaluators  # noqa: E402 -- local evaluators module


def main():
    # Parse CLI arguments
    parser = argparse.ArgumentParser(description="Monitor production traces")
    parser.add_argument("--start", help="Start time (ISO 8601)")
    parser.add_argument("--end", help="End time (ISO 8601)")
    args = parser.parse_args()

    # Configure from environment variables
    TRACE_SERVICE_URL = os.environ.get("TRACE_SERVICE_URL", "http://localhost:8001")
    ORGANIZATION = os.environ.get("AMP_ORGANIZATION", "my-org")
    PROJECT = os.environ.get("AMP_PROJECT", "my-project")
    AGENT = os.environ.get("AMP_AGENT", "my-agent")
    ENVIRONMENT = os.environ.get("AMP_ENVIRONMENT", "production")

    print(f"Trace service: {TRACE_SERVICE_URL}")
    print(f"Organization:  {ORGANIZATION}")
    print(f"Project:       {PROJECT}")
    print(f"Agent:         {AGENT}")
    print(f"Environment:   {ENVIRONMENT}")

    # Default time range: last 24 hours
    now = datetime.now(timezone.utc)
    start_time = args.start or (now - timedelta(hours=24)).isoformat()
    end_time = args.end or now.isoformat()

    # Create trace fetcher
    fetcher = TraceFetcher(
        base_url=TRACE_SERVICE_URL,
        organization=ORGANIZATION,
        project=PROJECT,
        agent=AGENT,
        environment=ENVIRONMENT,
    )

    # Health check
    if not fetcher.health_check():
        print(f"\nTrace service at {TRACE_SERVICE_URL} is not accessible.")
        print("Set TRACE_SERVICE_URL environment variable to your trace service URL.")
        print("See .env.example for configuration options.")
        sys.exit(1)

    print(f"\nFetching traces from {start_time} to {end_time}...")

    # Discover custom evaluators + add built-in evaluators
    evals = discover_evaluators(evaluators)
    evals.append(builtin("latency_performance", max_latency_ms=5000))
    evals.append(builtin("groundedness"))

    print(f"Evaluators: {[e.name for e in evals]}")

    # Run monitor evaluation — traces are fetched and parsed internally
    monitor = Monitor(evaluators=evals, trace_fetcher=fetcher)
    result = monitor.run(
        start_time=start_time,
        end_time=end_time,
    )

    # Print summary (default verbosity includes pass_rate and mean)
    print()
    result.print_summary()


if __name__ == "__main__":
    main()

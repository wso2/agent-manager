# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs licenses this file to you under the Apache License,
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

"""Command-line entry point for ``amp-shadow-runner``."""

import argparse
import json
import sys
from collections.abc import Callable, Sequence

from amp_shadow_runner._version import __version__
from amp_shadow_runner.config import (
    AI_CHECKS_ENV,
    DEFAULT_AI_CHECKS,
    DEFAULT_GITHUB_API_URL,
    MAX_AI_CHECKS,
    ConfigError,
    build_scan_config,
)
from amp_shadow_runner.engine import ENGINE_VERSION, RULE_PACK_ID
from amp_shadow_runner.exitcodes import ExitCode
from amp_shadow_runner.keyboard import exit_on_signals
from amp_shadow_runner.pipeline import YES_ENV, CancelledAfterSaving, assume_yes, run_scan
from amp_shadow_runner.report import ReportError
from amp_shadow_runner.results import CONSOLE_PLACE

PROG = "amp-shadow-runner"

Handler = Callable[[argparse.Namespace], int]


def version_info() -> dict[str, str]:
    """Return the versions the runner reports to Agent Manager and to ``version``."""
    return {
        "runner_version": __version__,
        "engine_version": ENGINE_VERSION,
        "rule_pack_id": RULE_PACK_ID,
    }


def _cmd_version(args: argparse.Namespace) -> int:
    info = version_info()
    if args.json:
        print(json.dumps(info, sort_keys=True))
    else:
        print(f"runner:    {info['runner_version']}")
        print(f"engine:    {info['engine_version']}")
        print(f"rule pack: {info['rule_pack_id']}")
    return ExitCode.OK


def _cmd_scan(args: argparse.Namespace) -> int:
    try:
        config = build_scan_config(args)
        # SIGTERM (docker stop) and SIGHUP exit 128 + the signal through the finally blocks, which delete the
        # downloaded code: as PID 1 in a container the runner would otherwise ignore SIGTERM until SIGKILL.
        with exit_on_signals():
            return run_scan(config, yes=assume_yes(args.yes))
    except (ConfigError, ReportError) as exc:  # Their messages never contain a token.
        print(f"{PROG}: {exc}", file=sys.stderr)
        return exc.exit_code
    except CancelledAfterSaving as exc:
        message = f"Cancelled. Upload {exc.results_file} in Agent Manager when you are ready ({CONSOLE_PLACE})."
        print(f"\n{PROG}: {message}", file=sys.stderr)
        return ExitCode.RUNTIME_ERROR
    except KeyboardInterrupt:  # The workspace is already deleted.
        print(f"\n{PROG}: Cancelled. Nothing was saved.", file=sys.stderr)
        return ExitCode.RUNTIME_ERROR


def _add_scan_arguments(sub: argparse.ArgumentParser) -> None:
    sub.epilog = (
        "The scan saves report.json and results-<scan id>.json in /out. Upload the results file in Agent "
        f"Manager ({CONSOLE_PLACE}). Agent Manager builds the whole command; copy it from there."
    )
    sub.add_argument("--scan-id", required=True, help="The scan ID that Agent Manager issued.")
    sub.add_argument(
        "--github-org", metavar="ORG", required=True, help="Scan this GitHub organization or user account."
    )

    github = sub.add_argument_group("GitHub")
    repos = github.add_mutually_exclusive_group()
    repos.add_argument("--all-repos", action="store_true", help="Scan every repository.")
    repos.add_argument("--repos", metavar="NAMES", help="Scan these repositories (comma-separated names).")
    github.add_argument("--include-private", action="store_true", help="Also scan private repositories.")
    github.add_argument(
        "--github-api-url",
        metavar="URL",
        help=f"The GitHub API address, for GitHub Enterprise (default {DEFAULT_GITHUB_API_URL}).",
    )

    sub.add_argument("--read-ci", action="store_true", help="Also read CI pipeline definitions.")
    sub.add_argument(
        "--ai-review",
        action="store_true",
        help="Use AI-enhanced detection: an LLM checks the agents the rules are not sure of.",
    )
    sub.add_argument(
        "--max-ai-checks",
        metavar="N",
        help=(
            f"The most AI checks (LLM requests) in the scan, from 1 to {MAX_AI_CHECKS:,} "
            f"(default {DEFAULT_AI_CHECKS:,}; also {AI_CHECKS_ENV}). Needs --ai-review."
        ),
    )
    sub.add_argument(
        "--yes",
        action="store_true",
        help=(f"Scan the listed repositories without asking (also {YES_ENV}=1). Needed without a terminal."),
    )


# (name, help, handler).
_COMMANDS: tuple[tuple[str, str, Handler], ...] = (
    ("scan", "Scan repositories and save the confirmed agents for Agent Manager.", _cmd_scan),
    ("version", "Print the runner version, engine version and rule-pack id.", _cmd_version),
)


def build_parser() -> argparse.ArgumentParser:
    """Build the argument parser. argparse exits with 2 on usage errors, which is ExitCode.CONFIG_ERROR."""
    parser = argparse.ArgumentParser(
        prog=PROG,
        description="Find AI agents in source code repositories and save them for WSO2 Agent Manager.",
    )
    parser.add_argument("--version", action="version", version=f"{PROG} {__version__}")
    subparsers = parser.add_subparsers(dest="command", metavar="COMMAND")
    for name, help_text, handler in _COMMANDS:
        sub = subparsers.add_parser(name, help=help_text, description=help_text, allow_abbrev=False)
        sub.set_defaults(handler=handler)
        if name == "scan":
            _add_scan_arguments(sub)
        elif name == "version":
            sub.add_argument("--json", action="store_true", help="Print the versions as a JSON object.")
    return parser


def _status_from_system_exit(code: str | int | None) -> int:
    if code is None:
        return ExitCode.OK
    if isinstance(code, int):
        return code
    return ExitCode.CONFIG_ERROR


def main(argv: Sequence[str] | None = None) -> int:
    """Run the CLI and return its exit code (see ``ExitCode``)."""
    parser = build_parser()
    try:
        args = parser.parse_args(argv)
    except SystemExit as exc:  # --help and --version exit 0; usage errors exit 2.
        return _status_from_system_exit(exc.code)
    if args.command is None:
        parser.print_usage(sys.stderr)
        print(f"{PROG}: error: a command is required", file=sys.stderr)
        return ExitCode.CONFIG_ERROR
    handler: Handler = args.handler
    return int(handler(args))

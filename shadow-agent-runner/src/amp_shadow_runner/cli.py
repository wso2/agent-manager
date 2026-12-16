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
from pathlib import Path
from typing import cast

from amp_shadow_runner._version import __version__
from amp_shadow_runner.config import (
    AI_CHECKS_ENV,
    DEFAULT_AI_CHECKS,
    DEFAULT_GITHUB_API_URL,
    MAX_AI_CHECKS,
    ConfigError,
    agent_manager_env,
    build_scan_config,
    check_scan_id,
)
from amp_shadow_runner.engine import ENGINE_VERSION, RULE_PACK_ID
from amp_shadow_runner.exitcodes import ExitCode
from amp_shadow_runner.keyboard import exit_on_signals
from amp_shadow_runner.pipeline import YES_ENV, PublishInterrupted, UploadCancelled, assume_yes, run_scan
from amp_shadow_runner.prompts import ask_scan_token, plain_http_warning
from amp_shadow_runner.publish import Publisher, PublishError, body_exit_code, build_parts, is_part, published_line
from amp_shadow_runner.report import DEFAULT_REPORT_PATH, Report, ReportError, read_json
from amp_shadow_runner.results import CONSOLE_PLACE, files_label, is_results, parse_results
from amp_shadow_runner.scantoken import ScanTokenError

PROG = "amp-shadow-runner"
UPLOAD_MIN_SECONDS = 60
"""``upload`` sends the results at once, so a minute of token lifetime is enough."""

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
    except (ConfigError, ScanTokenError, ReportError) as exc:  # Their messages never contain a token.
        print(f"{PROG}: {exc}", file=sys.stderr)
        return exc.exit_code
    except PublishInterrupted as exc:
        message = "Cancelled while uploading. The results may already be in Agent Manager; check the scan there."
        if exc.results_file:
            message += f" If they are not, upload {exc.results_file} in Agent Manager ({CONSOLE_PLACE})."
        print(f"\n{PROG}: {message}", file=sys.stderr)
        return ExitCode.RUNTIME_ERROR
    except UploadCancelled as exc:
        message = "Cancelled. Nothing was uploaded."
        if exc.results_file:
            message += f" Upload {exc.results_file} in Agent Manager when you are ready ({CONSOLE_PLACE})."
        print(f"\n{PROG}: {message}", file=sys.stderr)
        return ExitCode.RUNTIME_ERROR
    except KeyboardInterrupt:  # The workspace is already deleted.
        print(f"\n{PROG}: Cancelled. Nothing was saved or uploaded.", file=sys.stderr)
        return ExitCode.RUNTIME_ERROR


def _saved_bodies(path: Path) -> tuple[str, str, list[dict[str, object]]]:
    """Read a results file or a report: ``(what it is, its scan ID, the bodies to send)``. A report gives the
    bodies ``build_parts`` builds, a results file its one body (or part). Raises ReportError."""
    data = read_json(path)
    if is_results(data):
        saved = parse_results(data, path)
        return ("part file" if is_part(saved.body) else "results file"), saved.scan_id, [saved.body]
    report = Report.from_json(data)
    return "report", report.scan_id, list(build_parts(report))


def _read_upload(paths: list[Path], scan_id: str) -> tuple[list[Path], list[dict[str, object]]]:
    """The files to upload for scan ``scan_id`` and their bodies, parts in part order. One report or one results
    file goes alone; part files of one set may go together. Raises ConfigError or ReportError."""
    read: list[tuple[Path, dict[str, object]]] = []
    for path in paths:
        what, saved_id, bodies = _saved_bodies(path)
        if saved_id.lower() != scan_id:
            raise ConfigError(
                f"{path} is the {what} of scan {saved_id}, not of scan {scan_id}. "
                f"Upload a {what} with the scan ID it was made for."
            )
        if len(paths) > 1 and what != "part file":
            raise ConfigError(f"{path} is a {what}: upload it on its own, not with other files.")
        read += [(path, body) for body in bodies]
    if len(paths) > 1:
        first = read[0][1]
        for path, body in read:
            if (body["resultsId"], body["parts"]) != (first["resultsId"], first["parts"]):
                raise ConfigError(f"{path} is a part of other results than {read[0][0]}: upload one set of parts.")
        numbers = [body["part"] for _, body in read]
        if len(set(numbers)) != len(numbers):
            raise ConfigError("Two of the files are the same part: give each part file once.")
        read.sort(key=lambda item: cast(int, item[1]["part"]))
    return [path for path, _ in read], [body for _, body in read]


def _cmd_upload(args: argparse.Namespace) -> int:
    paths = [Path(name) for name in args.files] or [DEFAULT_REPORT_PATH]
    try:
        scan_id = check_scan_id(args.scan_id)
        # The files are checked before the scan token is asked for.
        files, bodies = _read_upload(paths, scan_id)
        asked = False

        def ask(amp_url: str) -> str:
            nonlocal asked
            asked = True  # The question warns about plain http itself.
            return ask_scan_token(amp_url)[0]

        amp_url, token, expires_at = agent_manager_env(min_seconds=UPLOAD_MIN_SECONDS, ask_token=ask)
        warning = None if asked else plain_http_warning(amp_url, "scan token")
        if warning is not None:
            print(f"{PROG}: {warning}", file=sys.stderr)
        result = Publisher(amp_url, token, expires_at=expires_at).publish_parts(scan_id, bodies)
    except (ConfigError, ScanTokenError, ReportError, PublishError) as exc:  # Their messages never hold a token.
        print(f"{PROG}: {exc}", file=sys.stderr)
        if isinstance(exc, PublishError) and exc.console_can_upload:
            print(f"{PROG}: {_console_hint(files, bodies, exc.sent)}", file=sys.stderr)
        return exc.exit_code
    print(published_line(result), file=sys.stderr)
    return body_exit_code(bodies[0])


def _console_hint(files: list[Path], bodies: list[dict[str, object]], sent: int) -> str:
    """What to upload in the console instead: the part files given that were not uploaded, if any."""
    if is_part(bodies[0]) and len(set(files)) == len(files):  # Part files, not parts built from a report.
        rest = [str(path) for path in files[sent:]]
        at_once = "; select them all at once" if len(rest) > 1 else ""
        return f"Upload {files_label(rest, '...')} in Agent Manager instead ({CONSOLE_PLACE}{at_once})."
    if is_part(bodies[0]):
        return f"Upload the part files in Agent Manager instead ({CONSOLE_PLACE}; select them all at once)."
    return f"Upload the results file in Agent Manager instead ({CONSOLE_PLACE})."


def _add_upload_arguments(sub: argparse.ArgumentParser) -> None:
    sub.epilog = (
        "AMP_URL must be set in the environment. The command uses the scan token in AMP_SCAN_TOKEN, or else asks "
        "for it with hidden input. Without a scan token, upload the results file in Agent Manager instead "
        f"({CONSOLE_PLACE})."
    )
    sub.add_argument("--scan-id", required=True, help="The scan ID the file was made for.")
    sub.add_argument(
        "files",
        nargs="*",
        metavar="FILE",
        help=(
            f"A saved results-<scan id>.json, the part files results-<scan id>-part-<n>-of-<N>.json (one or more, "
            f"sent in part order), or a scan report (default {DEFAULT_REPORT_PATH})."
        ),
    )


def _add_scan_arguments(sub: argparse.ArgumentParser) -> None:
    sub.epilog = (
        "The scan saves report.json and results-<scan id>.json in /out (results larger than one upload are "
        "saved as part files, results-<scan id>-part-<n>-of-<N>.json). When Agent Manager's command sets "
        "AMP_URL, the scan uses the scan token the command passes in AMP_SCAN_TOKEN (it asks for it, with hidden "
        "input, only when that is empty), and then asks to upload the results. Without AMP_URL, "
        f"upload the results file in Agent Manager ({CONSOLE_PLACE}). Agent Manager builds the whole command; "
        "copy it from there."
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
        help=f"The GitHub API address; https only (default {DEFAULT_GITHUB_API_URL}).",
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
        help=(
            f"Scan the listed repositories, and upload the results with a scan token, without asking "
            f"(also {YES_ENV}=1). Needed without a terminal."
        ),
    )


# (name, help, handler).
_COMMANDS: tuple[tuple[str, str, Handler], ...] = (
    ("scan", "Scan repositories and save the confirmed agents for Agent Manager.", _cmd_scan),
    ("upload", "Upload saved results files or a scan report to Agent Manager with a scan token.", _cmd_upload),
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
        elif name == "upload":
            _add_upload_arguments(sub)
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

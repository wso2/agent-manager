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
evaluation-runner: scores one batch of traces at a time and holds nothing.

  POST /v1/score   a batch: evaluators, judge connection and traces in; scores and errors out
  GET  /healthz    alive, and whether custom code can run

Each batch is scored by scorer.py in a process of its own, killed if it runs past its time.
A second batch while one is scored gets 503 "busy". If the sandbox can't be cleaned after a batch,
the runner answers that batch, then exits with status 1 so the container restarts clean.
"""

import json
import os
import socketserver
import subprocess
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Dict, Optional, Tuple

import settings as runner_settings
from sandbox import Sandbox

SCORER = str(Path(__file__).with_name("scorer.py"))
SCORE_PATH = "/v1/score"
HEALTH_PATH = "/healthz"


def scorer_env() -> Dict[str, str]:
    """The scorer's environment: PATH, the log level and the runner's settings, so no other key reaches a judge."""
    return {k: v for k, v in os.environ.items() if k in ("PATH", "LOG_LEVEL") or k.startswith(runner_settings.PREFIX)}


class Runner:
    """The service's state: its settings, the batch lock and whether custom code can run."""

    def __init__(self, cfg: runner_settings.Settings, logger: Any):
        self.cfg = cfg
        self.logger = logger
        self.lock = threading.Lock()
        self.custom_code_off = ""
        self.sandbox = Sandbox(cfg.limits)
        # Why the sandbox couldn't be cleaned; once set, the runner stops.
        self.broken = ""

    def start_up(self) -> None:
        """Turns custom code off, and says why, when the sandbox can't be locked down here (rule R3)."""
        if not runner_settings.hide_memory():
            self.custom_code_off = "the harness can't make its memory unreadable (PR_SET_DUMPABLE)"
        elif not self.cfg.custom_code:
            self.custom_code_off = "turned off by EVALUATION_RUNNER_CUSTOM_CODE"
        else:
            self.custom_code_off = self.sandbox.check()
        if self.custom_code_off:
            self.logger.warning("custom code is off", extra={"fields": {"reason": self.custom_code_off}})
        else:
            self.logger.info("custom code is on", extra={"fields": {"limits": self.cfg.limits.__dict__}})

    def health(self) -> Tuple[int, dict]:
        if self.broken:
            return 503, {"status": "broken", "reason": self.broken}
        if self.custom_code_off:
            return 200, {"status": "ok", "customCode": "off", "reason": self.custom_code_off}
        return 200, {"status": "ok", "customCode": "on"}

    def score(self, body: bytes) -> Tuple[int, dict]:
        """Scores one batch in a scorer process, then makes sure the sandbox is empty. The caller holds the lock."""
        options = json.dumps({"customCodeOff": self.custom_code_off, "seconds": self.cfg.batch_seconds}).encode()
        status, payload = 500, {"error": "the batch could not be scored"}
        try:
            scorer = subprocess.Popen(
                [sys.executable, "-E", "-s", SCORER],
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                env=scorer_env(),
                cwd="/",
                close_fds=True,
                start_new_session=True,
            )
        except OSError as e:
            self.logger.error("the scorer could not start", extra={"fields": {"error": type(e).__name__}})
            return status, payload
        try:
            out, _ = scorer.communicate(options + b"\n" + body, timeout=self.cfg.batch_seconds)
            answer = json.loads(out)
            status, payload = int(answer["status"]), answer["body"]
        except subprocess.TimeoutExpired:
            scorer.kill()
            scorer.communicate()
            status, payload = 504, {"error": f"the batch took longer than {self.cfg.batch_seconds} s"}
        except (ValueError, KeyError, TypeError):
            self.logger.error("the scorer gave no answer", extra={"fields": {"exit": scorer.returncode}})
        if not self.custom_code_off:
            self.broken = self.sandbox.clean()
            if self.broken:
                self.logger.error(
                    "the sandbox can't be cleaned; the runner stops", extra={"fields": {"reason": self.broken}}
                )
        return status, payload


class Server(ThreadingHTTPServer):
    """A thread for each connection; binds without a DNS lookup, which would hang on a closed network."""

    daemon_threads = True

    def server_bind(self) -> None:
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = "evaluation-runner", self.server_address[1]


class Handler(BaseHTTPRequestHandler):
    """The two routes."""

    runner: Runner
    timeout = 60
    server_version = "evaluation-runner"
    sys_version = ""

    def log_message(self, format: str, *args: Any) -> None:
        self.runner.logger.debug("request", extra={"fields": {"line": format % args}})

    def reply(self, status: int, payload: dict) -> None:
        data = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        if status == 503:
            self.send_header("Retry-After", "5")
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self) -> None:
        if self.path == HEALTH_PATH:
            self.reply(*self.runner.health())
        else:
            self.reply(404, {"error": "not found"})

    def do_POST(self) -> None:
        if self.path != SCORE_PATH:
            self.reply(404, {"error": "not found"})
            return
        body = self.read_body()
        if body is None:
            return
        if self.runner.broken or not self.runner.lock.acquire(blocking=False):
            self.reply(503, {"error": "the runner is stopping" if self.runner.broken else "busy"})
            return
        try:
            status, payload = self.runner.score(body)
        finally:
            self.runner.lock.release()
        del body
        self.reply(status, payload)
        if self.runner.broken:
            threading.Thread(target=self.server.shutdown, daemon=True).start()

    def read_body(self) -> Optional[bytes]:
        limit = self.runner.cfg.max_body_mb << 20
        try:
            length = int(self.headers.get("Content-Length", ""))
        except ValueError:
            self.close_connection = True
            self.reply(411, {"error": "Content-Length is required"})
            return None
        if not 0 < length <= limit:
            self.close_connection = True
            self.reply(413, {"error": f"the body must be 1 byte to {self.runner.cfg.max_body_mb} MiB"})
            return None
        body = self.rfile.read(length)
        if len(body) != length:
            self.close_connection = True
            return None
        return body


def main() -> None:
    logger = runner_settings.configure_logging()
    try:
        cfg = runner_settings.load()
    except ValueError as e:
        logger.error("bad setting", extra={"fields": {"error": str(e)}})
        sys.exit(1)
    runner = Runner(cfg, logger)
    runner.start_up()
    Handler.runner = runner
    server = Server(("", cfg.port), Handler)
    logger.info("listening", extra={"fields": {"port": cfg.port}})
    server.serve_forever()
    logger.error("stopped", extra={"fields": {"reason": runner.broken}})
    sys.exit(1)


if __name__ == "__main__":
    main()

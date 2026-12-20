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
evaluation-runner: asks observability-controller for work, scores one batch at a time and holds nothing.

  POST {EVALUATION_CONTROLLER_URL}/runner/v1/jobs/request           asks for a batch, and waits for one
  POST {EVALUATION_CONTROLLER_URL}/runner/v1/jobs/{job_id}/renew    keeps the batch while it is scored
  POST {EVALUATION_CONTROLLER_URL}/runner/v1/jobs/{job_id}/result   sends the answer, or the error
  GET  /healthz    alive, and whether custom code can run

PROTOCOL.md states the three calls. Each batch is scored by scorer.py in a process of its own,
killed if it runs past its time or the server gives the batch to another runner. If the sandbox
can't be cleaned after a batch, the runner sends that batch's result, then exits with status 1 so
the container restarts clean.
"""

import http.client
import json
import os
import re
import signal
import socket
import socketserver
import ssl
import subprocess
import sys
import threading
import time
from dataclasses import dataclass, field
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Dict, List, Optional, Tuple
from urllib.parse import urlsplit

import settings as runner_settings
from sandbox import Sandbox

SCORER = str(Path(__file__).with_name("scorer.py"))
HEALTH_PATH = "/healthz"
JOBS_PATH = "/runner/v1/jobs"
PYTHON = f"{sys.version_info.major}.{sys.version_info.minor}"
JOB_ID = re.compile(r"[A-Za-z0-9_-]{1,128}")
MAX_LEASE_SECONDS = 3600
# The most the runner reads of a job besides its batch.
SMALL_ANSWER = 64 << 10
# /healthz answers 503 once the work loop has shown no sign of life for this long.
STALE_SECONDS = 180
# After a stop, the time a given-up batch has to end and leave the sandbox clean.
CLEAN_SECONDS = 30
# What the loop catches from a call to the server.
CALL_ERRORS = (OSError, http.client.HTTPException)


@dataclass(frozen=True)
class Pace:
    """How long the work loop waits, in seconds. The tests shorten it."""

    connect: float = 5
    # For the answer to a job request, which the server may hold for 50 s.
    request: float = 65
    # For the answer to a renewal or a result.
    call: float = 15
    # Between renewals, or half the lease when that is shorter; a failed renewal is tried again sooner.
    renew: float = 30
    renew_retry: float = 5
    # The first and the longest wait after "no work".
    no_work: Tuple[float, float] = (1, 5)
    # The same when the server is away or its answer is not a job, and between tries to send a result.
    away: Tuple[float, float] = (1, 30)
    # Between tries while the server refuses the runner token.
    refused: float = 30


class Wait:
    """A wait that doubles each time it is used, up to its limit, until reset."""

    def __init__(self, first: float, limit: float):
        self.first, self.limit, self.current = first, limit, first

    def next(self) -> float:
        now = self.current
        self.current = min(self.current * 2, self.limit)
        return now

    def reset(self) -> None:
        self.current = self.first


@dataclass
class Job:
    """One batch the server handed out."""

    id: str
    lease_seconds: float
    body: bytes
    # Set when the runner gives the batch up; why says the reason.
    lost: threading.Event = field(default_factory=threading.Event)
    why: str = ""
    # Set when the batch needs no more renewals.
    done: threading.Event = field(default_factory=threading.Event)


class TooLarge(Exception):
    """The server's answer was larger than the runner reads."""


def read_job(data: bytes) -> Job:
    """The job in the server's answer to a job request; raises ValueError when it holds none."""
    try:
        answer = json.loads(data)
        if not isinstance(answer, dict):
            raise ValueError("not an object")
        body = json.dumps(answer.get("batch")).encode()
    except RecursionError as e:
        raise ValueError("nested too deep") from e
    job_id, lease = answer.get("job_id"), answer.get("lease_seconds")
    if not isinstance(job_id, str) or not JOB_ID.fullmatch(job_id):
        raise ValueError("job_id")
    if isinstance(lease, bool) or not isinstance(lease, (int, float)) or not 0 < lease <= MAX_LEASE_SECONDS:
        raise ValueError("lease_seconds")
    return Job(id=job_id, lease_seconds=float(lease), body=body)


def renew_every(pace: Pace, lease_seconds: float) -> float:
    """Seconds between a job's renewals: the pace's, or half the lease when that is shorter."""
    return max(min(pace.renew, lease_seconds / 2), 0.1)


def scorer_env() -> Dict[str, str]:
    """PATH, the log level and the runner's settings: no other key, no proxy, no runner token and not its file."""
    keep = ("PATH", "LOG_LEVEL")
    prefix, token = runner_settings.PREFIX, (runner_settings.TOKEN, runner_settings.TOKEN_FILE)
    return {k: v for k, v in os.environ.items() if k in keep or (k.startswith(prefix) and k not in token)}


class Jobs:
    """The calls to the server. Each sends the runner token; none uses a proxy or follows a redirect."""

    def __init__(self, conn: runner_settings.Connection, pace: Pace):
        parts = urlsplit(conn.url)
        self.tls = ssl.create_default_context() if parts.scheme == "https" else None
        self.host = parts.hostname or ""
        self.port = parts.port or (443 if self.tls else 80)
        self.base = parts.path.rstrip("/") + JOBS_PATH
        self.headers = {
            "Authorization": "Bearer " + conn.token,
            "Content-Type": "application/json",
            "Accept": "application/json",
            "Connection": "close",
            "User-Agent": "evaluation-runner",
        }
        self.pace = pace
        self.lock = threading.Lock()
        # The job request that waits for the server, so close() can end it.
        self.waiting: Optional[http.client.HTTPConnection] = None
        self.closed = False

    def post(self, path: str, body: bytes, timeout: float, limit: int = 0, waiting: bool = False) -> Tuple[int, bytes]:
        """One POST: the status, and at most limit bytes of a 200 answer. Raises CALL_ERRORS or TooLarge."""
        conn: http.client.HTTPConnection
        if self.tls:
            conn = http.client.HTTPSConnection(self.host, self.port, timeout=self.pace.connect, context=self.tls)
        else:
            conn = http.client.HTTPConnection(self.host, self.port, timeout=self.pace.connect)
        try:
            conn.connect()
            conn.sock.settimeout(timeout)
            if waiting:
                with self.lock:
                    if self.closed:
                        raise ConnectionAbortedError("the runner is stopping")
                    self.waiting = conn
            conn.request("POST", self.base + path, body=body, headers=self.headers)
            res = conn.getresponse()
            if res.status != 200 or not limit:
                return res.status, b""
            return res.status, self._read(res, limit, time.monotonic() + timeout)
        finally:
            if waiting:
                with self.lock:
                    self.waiting = None
            conn.close()

    @staticmethod
    def _read(res: http.client.HTTPResponse, limit: int, deadline: float) -> bytes:
        length = res.getheader("Content-Length", "")
        if length.isdigit() and int(length) > limit:
            raise TooLarge()
        data = bytearray()
        while chunk := res.read1(65536):
            data += chunk
            if len(data) > limit:
                raise TooLarge()
            if time.monotonic() > deadline:
                raise TimeoutError("the answer took too long")
        return bytes(data)

    def close(self) -> None:
        """Ends the job request that waits for the server, and lets no new one start."""
        with self.lock:
            self.closed = True
            # The request's own thread drops the socket once the answer's headers are in.
            sock = self.waiting.sock if self.waiting is not None else None
            if sock is not None:
                try:
                    sock.shutdown(socket.SHUT_RDWR)
                except OSError:
                    pass


class Runner:
    """The runner's state: its settings, whether custom code can run, and the scorer of the batch being scored."""

    def __init__(self, cfg: runner_settings.Settings, logger: Any):
        self.cfg = cfg
        self.logger = logger
        self.lock = threading.Lock()
        self.scorer: Optional[subprocess.Popen] = None
        self.custom_code_off = ""
        self.sandbox = Sandbox(cfg.limits)
        # Why the sandbox couldn't be cleaned; once set, the runner stops.
        self.broken = ""
        # When the work loop last showed it is alive.
        self.beat_at = time.monotonic()

    def start_up(self) -> None:
        """Turns custom code off, and says why, when the sandbox can't be locked down here."""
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

    def beat(self) -> None:
        self.beat_at = time.monotonic()

    def health(self) -> Tuple[int, dict]:
        if self.broken:
            return 503, {"status": "broken", "reason": self.broken}
        if time.monotonic() - self.beat_at > STALE_SECONDS:
            return 503, {"status": "stalled", "reason": "the work loop shows no sign of life"}
        if self.custom_code_off:
            return 200, {"status": "ok", "customCode": "off", "reason": self.custom_code_off}
        return 200, {"status": "ok", "customCode": "on"}

    def score(self, body: bytes, lost: threading.Event) -> Tuple[int, dict]:
        """Scores one batch in a scorer process, then makes sure the sandbox is empty. give_up(lost) ends it early."""
        options = json.dumps({"customCodeOff": self.custom_code_off, "seconds": self.cfg.batch_seconds}).encode()
        status, payload = 500, {"error": "the batch could not be scored"}
        with self.lock:
            if lost.is_set():
                return status, payload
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
            self.scorer = scorer
        try:
            out, _ = scorer.communicate(options + b"\n" + body, timeout=self.cfg.batch_seconds)
            answer = json.loads(out)
            if not isinstance(answer["body"], dict):
                raise TypeError("the answer's body is not an object")
            status, payload = int(answer["status"]), answer["body"]
        except subprocess.TimeoutExpired:
            scorer.kill()
            scorer.communicate()
            status, payload = 504, {"error": f"the batch took longer than {self.cfg.batch_seconds} s"}
        except (ValueError, KeyError, TypeError):
            if not lost.is_set():
                self.logger.error("the scorer gave no answer", extra={"fields": {"exit": scorer.returncode}})
        finally:
            with self.lock:
                self.scorer = None
        if not self.custom_code_off:
            self.broken = self.sandbox.clean()
            if self.broken:
                self.logger.error(
                    "the sandbox can't be cleaned; the runner stops", extra={"fields": {"reason": self.broken}}
                )
        return status, payload

    def give_up(self, lost: threading.Event) -> None:
        """Marks a batch as lost and kills its scorer, if it runs."""
        with self.lock:
            lost.set()
            if self.scorer is not None:
                self.scorer.kill()


class Loop:
    """Asks the server for work, scores each batch it gets and sends the result, until stop()."""

    def __init__(self, runner: Runner, jobs: Jobs, runner_id: str, pace: Pace):
        self.runner = runner
        self.jobs = jobs
        self.runner_id = runner_id
        self.pace = pace
        self.logger = runner.logger
        # A batch may fill max_body_mb; the rest of the job's JSON gets room of its own.
        self.limit = (runner.cfg.max_body_mb << 20) + SMALL_ANSWER
        self.stopping = threading.Event()
        # Set when the loop ended on an error of its own.
        self.failed = False
        # What the last job request met; a change is logged once.
        self.state = "ok"
        self.no_work = Wait(*pace.no_work)
        self.away = Wait(*pace.away)
        self.lock = threading.Lock()
        self.job: Optional[Job] = None

    def run(self) -> None:
        try:
            while not self.stopping.is_set() and not self.runner.broken:
                self.runner.beat()
                job, pause = self.ask()
                if job is None:
                    self.stopping.wait(pause)
                else:
                    self.work(job)
        except Exception as e:
            self.failed = True
            self.logger.error("the work loop failed", extra={"fields": {"error": type(e).__name__}})

    def note(self, state: str, message: str, level: str = "warning", **fields: Any) -> None:
        """Logs what a job request met when that changes, not on every try."""
        if state != self.state:
            self.state = state
            getattr(self.logger, level)(message, extra={"fields": fields})

    def trouble(self, message: str, **fields: Any) -> float:
        """Notes why no job came, and gives the wait before the next try."""
        self.note(message, message, **fields)
        return self.away.next()

    def ask(self) -> Tuple[Optional[Job], float]:
        """Asks for a job once: the job, or the seconds to wait before asking again."""
        asked = {"runner_id": self.runner_id, "python": PYTHON, "custom_code": not self.runner.custom_code_off}
        try:
            status, data = self.jobs.post("/request", json.dumps(asked).encode(), self.pace.request, self.limit, True)
        except TooLarge:
            return None, self.trouble("the server's answer to a job request was larger than a batch can be")
        except CALL_ERRORS as e:
            if self.stopping.is_set():
                return None, 0
            return None, self.trouble("the server can't be reached", error=type(e).__name__)
        if status == 401:
            self.note("refused", "the server refused the runner token; check EVALUATION_RUNNER_TOKEN", "error")
            return None, self.pace.refused
        if status == 204:
            self.note("ok", "the server answers again", "info")
            self.away.reset()
            return None, self.no_work.next()
        if status != 200:
            return None, self.trouble("the server answered a job request with an unexpected status", status=status)
        try:
            job = read_job(data)
        except ValueError:
            return None, self.trouble("the server's answer to a job request was not a job")
        self.note("ok", "the server answers again", "info")
        self.away.reset()
        self.no_work.reset()
        return job, 0

    def work(self, job: Job) -> None:
        """Scores one job while renewing it, and sends the result unless the job was given up."""
        self.logger.info("got a job", extra={"fields": {"job": job.id}})
        with self.lock:
            self.job = job
        renewing = threading.Thread(target=self.renew, args=(job,), daemon=True)
        renewing.start()
        sent = False
        try:
            status, payload = self.runner.score(job.body, job.lost)
            job.body = b""
            if self.runner.broken:
                self.give_up_later()
            sent = self.send(job, status, payload)
        finally:
            job.done.set()
            renewing.join()
            with self.lock:
                self.job = None
        if not sent:
            self.logger.warning("gave up a job", extra={"fields": {"job": job.id, "reason": job.why}})

    def renew(self, job: Job) -> None:
        """Renews the job until it is done; gives it up when it is another runner's or its lease ran out."""
        every = renew_every(self.pace, job.lease_seconds)
        lease_end = time.monotonic() + job.lease_seconds
        pause, warned = every, False
        while not job.done.wait(pause):
            self.runner.beat()
            if job.lost.is_set():
                return
            try:
                status, _ = self.jobs.post(f"/{job.id}/renew", b"", self.pace.call)
            except CALL_ERRORS:
                status = 0
            if 200 <= status < 300:
                lease_end, pause = time.monotonic() + job.lease_seconds, every
            elif status == 409:
                self.give_up(job, "the server gave the job to another runner")
                return
            elif time.monotonic() >= lease_end:
                self.give_up(job, "the job could not be renewed before its lease ran out")
                return
            else:
                pause = min(every, self.pace.renew_retry)
                if not warned:
                    self.logger.warning("a renewal failed", extra={"fields": {"job": job.id, "status": status}})
                    warned = True

    def send(self, job: Job, status: int, payload: dict) -> bool:
        """Sends the job's answer, or its error, again and again until the server takes it or the job is lost."""
        result: Dict[str, Any] = {"answer": payload}
        if status != 200:
            result = {"error": str(payload.get("error") or "the batch could not be scored")}
        body = json.dumps(result).encode()
        wait = Wait(*self.pace.away)
        while not job.lost.is_set():
            try:
                code, _ = self.jobs.post(f"/{job.id}/result", body, self.pace.call)
            except CALL_ERRORS:
                code = 0
            if 200 <= code < 300:
                self.logger.info("sent a result", extra={"fields": {"job": job.id, "scored": status == 200}})
                return True
            if code == 409:
                self.give_up(job, "the server gave the job to another runner")
            elif 400 <= code < 500 and code not in (408, 429):
                self.give_up(job, f"the server refused the result with status {code}")
            else:
                job.lost.wait(wait.next())
        return False

    def give_up(self, job: Job, why: str) -> None:
        job.why = job.why or why
        self.runner.give_up(job.lost)

    def give_up_current(self) -> None:
        with self.lock:
            job = self.job
        if job is not None:
            self.give_up(job, "the runner is stopping")

    def give_up_later(self) -> None:
        """Gives the current batch up once stop_seconds have passed."""
        timer = threading.Timer(self.runner.cfg.stop_seconds, self.give_up_current)
        timer.daemon = True
        timer.start()

    def stop(self) -> None:
        """Stops asking for work. A batch being scored has stop_seconds to finish; then it is given up."""
        self.stopping.set()
        self.jobs.close()
        self.give_up_later()


class HealthServer(ThreadingHTTPServer):
    """A thread for each connection; binds without a DNS lookup, which would hang on a closed network."""

    daemon_threads = True

    def server_bind(self) -> None:
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = "evaluation-runner", self.server_address[1]


class Handler(BaseHTTPRequestHandler):
    """The alive route."""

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
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self) -> None:
        if self.path == HEALTH_PATH:
            self.reply(*self.runner.health())
        else:
            self.reply(404, {"error": "not found"})


def main() -> None:
    logger = runner_settings.configure_logging()
    try:
        cfg = runner_settings.load()
        conn = runner_settings.load_connection()
    except ValueError as e:
        logger.error("bad setting", extra={"fields": {"error": str(e)}})
        sys.exit(1)
    # Nothing the runner starts may inherit the token or learn where its file is.
    os.environ.pop(runner_settings.TOKEN, None)
    os.environ.pop(runner_settings.TOKEN_FILE, None)
    runner = Runner(cfg, logger)
    runner.start_up()
    Handler.runner = runner
    server = HealthServer(("", cfg.port), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    pace = Pace()
    loop = Loop(runner, Jobs(conn, pace), conn.runner_id, pace)
    signals: List[int] = []
    for sig in (signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, lambda number, frame: signals.append(number))
    runner.beat()
    worker = threading.Thread(target=loop.run, daemon=True)
    worker.start()
    logger.info("asking for work", extra={"fields": {"server": conn.url, "runner": conn.runner_id, "port": cfg.port}})
    while worker.is_alive() and not signals:
        worker.join(0.5)
    if signals:
        logger.info("stopping", extra={"fields": {"signal": signal.Signals(signals[0]).name}})
        loop.stop()
        worker.join(cfg.stop_seconds + CLEAN_SECONDS)
    if runner.broken or loop.failed or worker.is_alive():
        logger.error("stopped", extra={"fields": {"reason": runner.broken or "the work loop did not end cleanly"}})
        sys.exit(1)
    logger.info("stopped")


if __name__ == "__main__":
    main()

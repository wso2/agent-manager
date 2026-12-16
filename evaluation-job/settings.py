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

"""The runner's settings, read from EVALUATION_RUNNER_* variables and EVALUATION_CONTROLLER_URL, and its logging."""

import ctypes
import json
import logging
import os
import socket
import sys
from dataclasses import dataclass, field
from typing import Dict, Mapping, Optional, TextIO
from urllib.parse import urlsplit

LOGGER_NAME = "evaluation_runner"
PREFIX = "EVALUATION_RUNNER_"
CONTROLLER_URL = "EVALUATION_CONTROLLER_URL"
TOKEN = PREFIX + "TOKEN"
TOKEN_FILE = TOKEN + "_FILE"
RUNNER_ID = PREFIX + "ID"
TOKEN_LIMIT = 4096
RUNNER_ID_LIMIT = 128
LOG_LEVELS = ("DEBUG", "INFO", "WARN", "WARNING", "ERROR")


@dataclass(frozen=True)
class Limits:
    """What one sandbox call may use."""

    memory_mb: int = 512
    processes: int = 32
    cpu_seconds: int = 20
    file_mb: int = 16
    wall_seconds: int = 30
    open_files: int = 64


@dataclass(frozen=True)
class Settings:
    """Everything the runner reads from its environment."""

    port: int = 8080
    custom_code: bool = True
    max_traces: int = 20
    max_body_mb: int = 8
    batch_seconds: int = 600
    judge_timeout_seconds: int = 60
    stop_seconds: int = 8
    limits: Limits = field(default_factory=Limits)


@dataclass(frozen=True)
class Connection:
    """Where the runner asks for work, the token it sends and the name it gives. The token stays out of repr."""

    url: str
    token: str = field(repr=False)
    runner_id: str


_LIMIT_NAMES: Dict[str, str] = {
    "memory_mb": "SANDBOX_MEMORY_MB",
    "processes": "SANDBOX_PROCESSES",
    "cpu_seconds": "SANDBOX_CPU_SECONDS",
    "file_mb": "SANDBOX_FILE_MB",
    "wall_seconds": "SANDBOX_WALL_SECONDS",
    "open_files": "SANDBOX_OPEN_FILES",
}

_RUNNER_NAMES: Dict[str, str] = {
    "port": "PORT",
    "max_traces": "MAX_TRACES",
    "max_body_mb": "MAX_BODY_MB",
    "batch_seconds": "BATCH_SECONDS",
    "judge_timeout_seconds": "JUDGE_TIMEOUT_SECONDS",
    "stop_seconds": "STOP_SECONDS",
}


def _positive(env: Mapping[str, str], name: str, default: int) -> int:
    raw = env.get(PREFIX + name, "").strip()
    if not raw:
        return default
    if not raw.isdigit() or int(raw) <= 0:
        raise ValueError(f"{PREFIX}{name} must be a whole number above 0, not {raw[:40]!r}")
    return int(raw)


def load(env: Optional[Mapping[str, str]] = None) -> Settings:
    """Reads the settings; raises ValueError for any bad one, which stops the runner."""
    env = os.environ if env is None else env
    defaults = Settings()
    runner = {key: _positive(env, name, getattr(defaults, key)) for key, name in _RUNNER_NAMES.items()}
    limits = {key: _positive(env, name, getattr(defaults.limits, key)) for key, name in _LIMIT_NAMES.items()}
    if runner["port"] > 65535:
        raise ValueError(f"{PREFIX}PORT must be at most 65535")
    level = env.get("LOG_LEVEL", "").strip().upper()
    if level and level not in LOG_LEVELS:
        raise ValueError(f"LOG_LEVEL must be one of {', '.join(LOG_LEVELS)}, not {level[:40]!r}")
    switch = env.get(PREFIX + "CUSTOM_CODE", "on").strip().lower()
    if switch not in ("on", "off"):
        raise ValueError(f"{PREFIX}CUSTOM_CODE must be on or off, not {switch[:40]!r}")
    return Settings(custom_code=switch == "on", limits=Limits(**limits), **runner)


def _token(env: Mapping[str, str]) -> str:
    """The runner token from EVALUATION_RUNNER_TOKEN, or from the file EVALUATION_RUNNER_TOKEN_FILE names."""
    token, path = env.get(TOKEN, "").strip(), env.get(TOKEN_FILE, "").strip()
    if not path:
        return token
    if token:
        raise ValueError(f"set {TOKEN} or {TOKEN_FILE}, not both")
    try:
        # Only its owner may read the file, so custom code, which runs as another user, can't.
        if os.stat(path).st_mode & 0o077:
            raise ValueError(f"the file {TOKEN_FILE} names must be readable by its owner only (mode 0600)")
        with open(path, encoding="utf-8") as f:
            token = f.read(TOKEN_LIMIT + 2).strip()
    except (OSError, UnicodeDecodeError) as e:
        raise ValueError(f"the file {TOKEN_FILE} names can't be read: {type(e).__name__}") from None
    if not token:
        raise ValueError(f"the file {TOKEN_FILE} names is blank")
    return token


def load_connection(env: Optional[Mapping[str, str]] = None) -> Connection:
    """Reads where to ask for work and the runner token; a bad setting raises ValueError without its value."""
    env = os.environ if env is None else env
    url = env.get(CONTROLLER_URL, "").strip().rstrip("/")
    try:
        parts = urlsplit(url)
        bad = parts.scheme not in ("http", "https") or not parts.hostname or parts.port == 0
        # A host name with an empty or too long label can't be looked up.
        (parts.hostname or "").encode("idna")
    except ValueError:
        bad = True
    # http.client refuses a space or a control character in the address, and sends the path as ASCII.
    bad = bad or any(c <= " " or c == "\x7f" for c in url) or not parts.path.isascii()
    if bad or "@" in parts.netloc or parts.query or parts.fragment:
        raise ValueError(f"{CONTROLLER_URL} must be an http or https address with no space, user, query or fragment")
    token = _token(env)
    if not token or len(token) > TOKEN_LIMIT or not all("!" <= c <= "~" for c in token):
        raise ValueError(f"{TOKEN} must be set, with no spaces and at most {TOKEN_LIMIT} characters")
    runner_id = env.get(RUNNER_ID, "").strip() or socket.gethostname()
    if not runner_id or len(runner_id) > RUNNER_ID_LIMIT or not runner_id.isprintable():
        raise ValueError(f"{RUNNER_ID} must be printable text of at most {RUNNER_ID_LIMIT} characters")
    return Connection(url=url, token=token, runner_id=runner_id)


def hide_memory() -> bool:
    """Makes this process undumpable, so no other user can read its /proc files or memory."""
    try:
        libc = ctypes.CDLL(None, use_errno=True)
        return libc.prctl(4, 0, 0, 0, 0) == 0  # PR_SET_DUMPABLE
    except (OSError, AttributeError):
        return False


class JsonFormatter(logging.Formatter):
    """One JSON line per record, in Go slog's shape."""

    def format(self, record: logging.LogRecord) -> str:
        entry = {
            "time": self.formatTime(record, "%Y-%m-%dT%H:%M:%S"),
            "level": {"WARNING": "WARN"}.get(record.levelname, record.levelname),
            "msg": record.getMessage(),
        }
        entry.update(getattr(record, "fields", {}))
        return json.dumps(entry)


def configure_logging(stream: Optional[TextIO] = None) -> logging.Logger:
    """Logs only the runner's own records: libraries could log a key, a prompt or trace content."""
    handler = logging.StreamHandler(stream or sys.stderr)
    handler.setFormatter(JsonFormatter())
    handler.addFilter(lambda record: record.name == LOGGER_NAME)
    root = logging.getLogger()
    root.handlers = [handler]
    root.setLevel(logging.WARNING)
    logging.captureWarnings(True)
    logger = logging.getLogger(LOGGER_NAME)
    # A bad level logs at INFO here; load() then stops the runner for it.
    level = os.environ.get("LOG_LEVEL", "").strip().upper()
    logger.setLevel(level if level in LOG_LEVELS else "INFO")
    return logger
